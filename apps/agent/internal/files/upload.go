package files

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"nyra/agent/internal/protocol"
	"nyra/agent/internal/system"
)

const (
	// uploadPrefix: i file che iniziano con un punto non si aprono dal web
	uploadPrefix = ".nyra-upload-"
	// staleUpload: dopo questo tempo un caricamento interrotto viene buttato
	staleUpload = 24 * time.Hour
	// blockBytes è l'unità di dd nei volumi
	blockBytes = 1 << 20
)

var errUploadLost = errors.New("the partial upload is gone, start again")

type upload struct {
	directory string
	folder    []string // sottocartelle da creare se mancano
	name      string   // vuoto: solo le cartelle
	partial   string
	offset    int64
	size      int64
	content   []byte
}

// Upload riceve un file un blocco alla volta, quindi di qualsiasi dimensione.
// Il file prende il suo nome solo quando è completo: prima quello vecchio resta
// intatto. Rimandare un blocco già arrivato non fa danni.
func Upload(request *protocol.Request) (any, error) {
	payload := request.Operation.Payload
	u := upload{directory: payload.String("path"), folder: payload.Strings("folder"),
		partial: uploadPrefix + payload.String("uploadId"), content: request.Content,
		offset: int64(*payload.OptionalInt("offset")), size: int64(*payload.OptionalInt("sizeBytes"))}
	if name := payload.OptionalString("name"); name != nil {
		u.name = *name
	}
	if u.offset+int64(len(u.content)) > u.size {
		return nil, errors.New("the file is larger than declared")
	}
	if volume, ok := parseVolumePath(u.directory); ok {
		return nil, volume.upload(request, u)
	}

	a, err := open(request)
	if err != nil {
		return nil, describe(err)
	}
	defer a.Close()
	directory := u.directory
	for _, segment := range u.folder {
		directory = path.Join(directory, segment)
		if err := a.ensureDirectory(directory); err != nil {
			return nil, describe(err)
		}
	}
	if u.name == "" {
		return nil, nil
	}
	partial, err := a.resolveChild(directory, u.partial)
	if err != nil {
		return nil, err
	}
	target, err := a.resolveChild(directory, u.name)
	if err != nil {
		return nil, err
	}
	return nil, describe(a.receive(u, partial, target))
}

func (a *access) ensureDirectory(virtual string) error {
	name, err := a.resolve(virtual)
	if err != nil {
		return err
	}
	switch err := a.Mkdir(name, 0o777); {
	case err == nil:
		return a.adopt(name)
	case !errors.Is(err, fs.ErrExist):
		return err
	}
	return nil // se non è una cartella lo dirà il passo successivo
}

func (a *access) receive(u upload, partial, target string) error {
	existing, err := a.Lstat(target)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		existing = nil
	case err != nil:
		return err
	case existing.IsDir():
		return errors.New("a directory with that name already exists")
	case !existing.Mode().IsRegular():
		return errNotRegular
	}

	last := u.offset+int64(len(u.content)) == u.size
	flags := os.O_WRONLY | nonBlocking
	var before fs.FileInfo
	if u.offset == 0 {
		if !last {
			a.sweepUploads(filepath.Dir(target))
		}
		if err := a.Remove(partial); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		flags |= os.O_CREATE | os.O_EXCL
	} else if before, err = a.Lstat(partial); errors.Is(err, fs.ErrNotExist) {
		// se si è persa solo la risposta all'ultimo blocco il file è già al suo posto
		if last && existing != nil && a.endsWith(target, u) {
			return nil
		}
		return errUploadLost
	} else if err != nil {
		return err
	}

	file, err := a.OpenFile(partial, flags, 0o666)
	if err != nil {
		return err
	}
	err = writeBlock(file, before, u)
	if err == nil && last && existing != nil {
		err = inherit(file, existing)
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err == nil && last {
		err = a.Rename(partial, target)
	}
	if err != nil {
		a.Remove(partial) // es. disco pieno: meglio liberarlo subito
		return err
	}
	if last {
		return a.adopt(target)
	}
	return nil
}

// writeBlock non tronca mai: un blocco rimandato può arrivare mentre l'agent
// sta ancora scrivendo il primo invio.
func writeBlock(file *os.File, before fs.FileInfo, u upload) error {
	info, err := file.Stat()
	if err != nil {
		return err
	}
	// chi possiede la cartella potrebbe averlo scambiato con un symlink
	if !info.Mode().IsRegular() || before != nil && !os.SameFile(before, info) {
		return errNotRegular
	}
	if info.Size() < u.offset {
		return errUploadLost
	}
	if _, err = file.WriteAt(u.content, u.offset); err != nil {
		return err
	}
	if end := u.offset + int64(len(u.content)); end == u.size && info.Size() > end {
		return errUploadLost
	}
	return nil
}

// inherit mantiene permessi e proprietario del file sostituito.
func inherit(file *os.File, existing fs.FileInfo) error {
	if uid, gid, ok := system.Owner(existing); ok && os.Geteuid() == 0 {
		if err := file.Chown(uid, gid); err != nil {
			return err
		}
	}
	return file.Chmod(existing.Mode().Perm())
}

func (a *access) endsWith(target string, u upload) bool {
	file, info, err := openRegular(a, target)
	if err != nil {
		return false
	}
	defer file.Close()
	if info.Size() != u.size {
		return false
	}
	tail := make([]byte, len(u.content))
	_, err = file.ReadAt(tail, u.offset)
	return err == nil && bytes.Equal(tail, u.content)
}

// sweepUploads toglie i resti dei caricamenti abbandonati, ad esempio
// chiudendo il browser.
func (a *access) sweepUploads(directory string) {
	names, err := readNames(a, directory)
	if err != nil {
		return
	}
	for _, name := range names {
		if !strings.HasPrefix(name, uploadPrefix) {
			continue
		}
		name = filepath.Join(directory, name)
		if info, err := a.Lstat(name); err == nil && info.Mode().IsRegular() && time.Since(info.ModTime()) > staleUpload {
			a.Remove(name)
		}
	}
}

// CancelUpload elimina la parte già ricevuta.
func CancelUpload(request *protocol.Request) (any, error) {
	payload := request.Operation.Payload
	directory := path.Join(append([]string{payload.String("path")}, payload.Strings("folder")...)...)
	partial := uploadPrefix + payload.String("uploadId")
	if volume, ok := parseVolumePath(directory); ok {
		_, err := volume.run(request, false, nil, `rm -f "$1"`, path.Join(volume.inContainer(), partial))
		return nil, err
	}
	a, err := open(request)
	if err != nil {
		return nil, describe(err)
	}
	defer a.Close()
	name, err := a.resolveChild(directory, partial)
	if err != nil {
		return nil, err
	}
	if err := a.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, describe(err)
	}
	return nil, nil
}

func (v volumePath) upload(request *protocol.Request, u upload) error {
	if u.offset%blockBytes != 0 {
		return fmt.Errorf("the offset must be a multiple of %d", blockBytes)
	}
	directory := path.Join(append([]string{v.inContainer()}, u.folder...)...)
	if u.name == "" {
		_, err := v.run(request, false, nil, `mkdir -p "$1"`, directory)
		return err
	}
	last := "no"
	if u.offset+int64(len(u.content)) == u.size {
		last = "yes"
	}
	_, err := v.run(request, false, u.content, `set -e
[ -d "$1" ] || mkdir -p "$1"
[ ! -d "$3" ] || { echo "is a directory" >&2; exit 4; }
if [ "$4" = 0 ]; then rm -f "$2"; : > "$2"; fi
[ -f "$2" ] && [ ! -L "$2" ] && [ "$(stat -c %s "$2")" -ge "$(($4 * `+strconv.Itoa(blockBytes)+`))" ] || { echo "`+errUploadLost.Error()+`" >&2; exit 4; }
dd of="$2" bs=`+strconv.Itoa(blockBytes)+` seek="$4" conv=notrunc 2>/dev/null || { rm -f "$2"; echo "write failed, the disk may be full" >&2; exit 4; }
[ "$5" = yes ] || exit 0
[ "$(stat -c %s "$2")" = "$6" ] || { rm -f "$2"; echo "`+errUploadLost.Error()+`" >&2; exit 4; }
if [ -f "$3" ]; then chown "$(stat -c %u:%g "$3")" "$2"; chmod "$(stat -c %a "$3")" "$2"; fi
mv -f "$2" "$3"`,
		directory, path.Join(directory, u.partial), path.Join(directory, u.name),
		strconv.FormatInt(u.offset/blockBytes, 10), last, strconv.FormatInt(u.size, 10))
	return err
}
