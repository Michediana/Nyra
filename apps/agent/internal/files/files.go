package files

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"nyra/agent/internal/protocol"
)

// maxFileBytes è ciò che entra in un messaggio: il massimo per Write, un blocco
// per Read. Deve restare allineato a MAX_FS_FILE_BYTES in operations.ts.
const maxFileBytes = 5 * 1024 * 1024

var (
	errNotDirectory = errors.New("target is not a directory")
	errNotRegular   = errors.New("target is not a regular file")
	errIntoItself   = errors.New("cannot copy or move a directory into itself")
)

type entry struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	Size        *int64 `json:"size"`
	ModifiedAt  string `json:"modifiedAt"`
	Permissions string `json:"permissions"`
}

type listResult struct {
	Entries []entry `json:"entries"`
}

type readResult struct {
	Name          string `json:"name"`
	SizeBytes     int64  `json:"sizeBytes"`
	ContentBase64 string `json:"contentBase64"`
}

func List(request *protocol.Request) (any, error) {
	directory := request.Operation.Payload.String("path")
	if volume, ok := parseVolumePath(directory); ok {
		return volume.list(request)
	}
	if !isAdmin(request) {
		if result, ok, err := listAncestor(directory); ok || err != nil {
			return result, err
		}
	}
	a, err := open(request)
	if err != nil {
		return nil, describe(err)
	}
	defer a.Close()
	name, err := a.resolve(directory)
	if err != nil {
		return nil, err
	}
	names, err := readNames(a, name)
	if err != nil {
		return nil, describe(err)
	}
	entries := make([]entry, 0, len(names))
	for _, child := range names {
		item := entry{Name: child, Type: "other"}
		// se lstat fallisce (voce sparita, permessi) la voce resta visibile senza metadati
		if info, err := a.Lstat(filepath.Join(name, child)); err == nil {
			item = describeEntry(child, info)
		}
		entries = append(entries, item)
	}
	sortEntries(entries)
	return listResult{entries}, nil
}

// listAncestor permette ai ruoli limitati di arrivare alla cartella dei siti
// partendo da "/": ogni cartella superiore mostra solo il passo successivo.
func listAncestor(directory string) (any, bool, error) {
	_, base, err := restrictedBase()
	if err != nil {
		return nil, false, err
	}
	rest, ok := strings.CutPrefix(base, strings.TrimSuffix(directory, "/")+"/")
	if !ok || rest == "" {
		return nil, false, nil
	}
	next, _, _ := strings.Cut(rest, "/")
	return listResult{[]entry{{Name: next, Type: "directory"}}}, true, nil
}

func readNames(t tree, name string) ([]string, error) {
	directory, err := t.OpenFile(name, os.O_RDONLY|nonBlocking, 0)
	if err != nil {
		return nil, err
	}
	defer directory.Close()
	info, err := directory.Stat()
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errNotDirectory
	}
	return directory.Readdirnames(-1)
}

func Mkdir(request *protocol.Request) (any, error) {
	directory, name := request.Operation.Payload.String("path"), request.Operation.Payload.String("name")
	if volume, ok := parseVolumePath(directory); ok {
		return nil, volume.mkdir(request, name)
	}
	a, err := open(request)
	if err != nil {
		return nil, describe(err)
	}
	defer a.Close()
	target, err := a.resolveChild(directory, name)
	if err != nil {
		return nil, err
	}
	if err := a.Mkdir(target, 0o777); err != nil {
		return nil, describe(err)
	}
	return nil, describe(a.adopt(target))
}

func Rename(request *protocol.Request) (any, error) {
	source, newName := request.Operation.Payload.String("path"), request.Operation.Payload.String("newName")
	if volume, ok := parseVolumePath(source); ok {
		return nil, volume.rename(request, newName)
	}
	a, err := open(request)
	if err != nil {
		return nil, describe(err)
	}
	defer a.Close()
	from, err := a.resolveEntry(source)
	if err != nil {
		return nil, err
	}
	to, err := a.resolveChild(path.Dir(source), newName)
	if err != nil {
		return nil, err
	}
	if err := a.ensureFree(to); err != nil {
		return nil, describe(err)
	}
	return nil, describe(a.Rename(from, to))
}

// Delete non è ricorsiva: cancellare un albero intero merita una conferma dedicata.
func Delete(request *protocol.Request) (any, error) {
	target := request.Operation.Payload.String("path")
	if volume, ok := parseVolumePath(target); ok {
		return nil, volume.delete(request)
	}
	a, err := open(request)
	if err != nil {
		return nil, describe(err)
	}
	defer a.Close()
	name, err := a.resolveEntry(target)
	if err != nil {
		return nil, err
	}
	return nil, describe(a.Remove(name))
}

// Read legge un blocco del file, da offset in poi.
func Read(request *protocol.Request) (any, error) {
	target := request.Operation.Payload.String("path")
	var offset int64
	if value := request.Operation.Payload.OptionalInt("offset"); value != nil {
		offset = int64(*value)
	}
	if volume, ok := parseVolumePath(target); ok {
		return volume.read(request, offset)
	}
	a, err := open(request)
	if err != nil {
		return nil, describe(err)
	}
	defer a.Close()
	name, err := a.resolve(target)
	if err != nil {
		return nil, err
	}
	file, info, err := openRegular(a, name)
	if err != nil {
		return nil, describe(err)
	}
	defer file.Close()
	content, err := io.ReadAll(io.NewSectionReader(file, offset, maxFileBytes))
	if err != nil {
		return nil, describe(err)
	}
	return readResult{path.Base(target), info.Size(), base64.StdEncoding.EncodeToString(content)}, nil
}

// openRegular apre in lettura solo file normali, senza seguire un symlink
// finale. Il confronto dopo l'apertura intercetta uno scambio nel frattempo.
func openRegular(t tree, name string) (*os.File, fs.FileInfo, error) {
	before, err := t.Lstat(name)
	if err != nil {
		return nil, nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, nil, errNotRegular
	}
	file, err := t.OpenFile(name, os.O_RDONLY|nonBlocking, 0)
	if err != nil {
		return nil, nil, err
	}
	after, err := file.Stat()
	if err == nil && !os.SameFile(before, after) {
		err = errNotRegular
	}
	if err != nil {
		file.Close()
		return nil, nil, err
	}
	return file, after, nil
}

// Write crea o sovrascrive un file: è il salvataggio dell'editor.
func Write(request *protocol.Request) (any, error) {
	directory, name := request.Operation.Payload.String("path"), request.Operation.Payload.String("name")
	content, err := base64.StdEncoding.DecodeString(request.Operation.Payload.String("contentBase64"))
	if err != nil {
		return nil, errors.New("file content is not valid base64")
	}
	if len(content) > maxFileBytes {
		return nil, fmt.Errorf("file is larger than %d bytes", maxFileBytes)
	}
	if volume, ok := parseVolumePath(directory); ok {
		return nil, volume.write(request, name, content)
	}
	a, err := open(request)
	if err != nil {
		return nil, describe(err)
	}
	defer a.Close()
	target, err := a.resolveChild(directory, name)
	if err != nil {
		return nil, err
	}
	if info, err := a.Lstat(target); err == nil && info.IsDir() {
		return nil, errors.New("a directory with that name already exists")
	}
	file, err := a.OpenFile(target, os.O_WRONLY|os.O_CREATE|nonBlocking, 0o666)
	if err != nil {
		return nil, describe(err)
	}
	err = overwrite(file, content)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = a.adopt(target)
	}
	return nil, describe(err)
}

func overwrite(file *os.File, content []byte) error {
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errNotRegular
	}
	if err := file.Truncate(0); err != nil {
		return err
	}
	_, err = file.Write(content)
	return err
}

func describeEntry(name string, info fs.FileInfo) entry {
	mode := info.Mode()
	item := entry{Name: name, Type: "other", ModifiedAt: isoTime(info.ModTime())}
	switch {
	case mode.IsDir():
		item.Type = "directory"
	case mode.IsRegular():
		size := info.Size()
		item.Type, item.Size = "file", &size
	case mode&fs.ModeSymlink != 0:
		item.Type = "symlink"
	}
	item.Permissions = formatPermissions(item.Type, mode)
	return item
}

// formatPermissions scrive i permessi come `ls -l`.
func formatPermissions(entryType string, mode fs.FileMode) string {
	prefix := "-"
	switch entryType {
	case "directory":
		prefix = "d"
	case "symlink":
		prefix = "l"
	}
	return prefix + mode.Perm().String()[1:]
}

// sortEntries: prima le cartelle, poi in ordine alfabetico.
func sortEntries(entries []entry) {
	sort.Slice(entries, func(i, j int) bool {
		a, b := entries[i], entries[j]
		if (a.Type == "directory") != (b.Type == "directory") {
			return a.Type == "directory"
		}
		if x, y := strings.ToLower(a.Name), strings.ToLower(b.Name); x != y {
			return x < y
		}
		return a.Name < b.Name
	})
}
