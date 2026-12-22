// Package files implementa le operazioni fs.* del file manager.
//
// Gli admin vedono tutto il filesystem sotto NYRA_FS_ROOT. Gli altri ruoli
// possono usare solo la cartella dei siti (NYRA_WWW_ROOT) e non i volumi Docker.
package files

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"nyra/agent/internal/protocol"
	"nyra/agent/internal/system"
)

var (
	errOutside  = errors.New("path is outside the folder allowed for your role")
	errRootOnly = errors.New("cannot rename, move, copy or delete the root folder")
	errExists   = errors.New("an entry with that name already exists")
)

// tree è l'insieme di operazioni usate sul filesystem. *os.Root la soddisfa
// già: risolve ogni percorso a partire da un handle e rifiuta i symlink che
// escono dalla cartella, anche se vengono scambiati durante l'operazione.
type tree interface {
	Lstat(name string) (fs.FileInfo, error)
	OpenFile(name string, flag int, perm fs.FileMode) (*os.File, error)
	Mkdir(name string, perm fs.FileMode) error
	Chmod(name string, mode fs.FileMode) error
	Rename(oldname, newname string) error
	Remove(name string) error
	RemoveAll(name string) error
	Readlink(name string) (string, error)
	Symlink(oldname, newname string) error
	Close() error
}

// hostTree è l'accesso degli admin: segue i symlink come farebbe una shell.
type hostTree string

func (h hostTree) at(name string) string                     { return filepath.Join(string(h), name) }
func (h hostTree) Lstat(name string) (fs.FileInfo, error)    { return os.Lstat(h.at(name)) }
func (h hostTree) Mkdir(name string, perm fs.FileMode) error { return os.Mkdir(h.at(name), perm) }
func (h hostTree) Chmod(name string, mode fs.FileMode) error { return os.Chmod(h.at(name), mode) }
func (h hostTree) Rename(oldname, newname string) error {
	return os.Rename(h.at(oldname), h.at(newname))
}
func (h hostTree) Remove(name string) error              { return os.Remove(h.at(name)) }
func (h hostTree) RemoveAll(name string) error           { return os.RemoveAll(h.at(name)) }
func (h hostTree) Readlink(name string) (string, error)  { return os.Readlink(h.at(name)) }
func (h hostTree) Symlink(oldname, newname string) error { return os.Symlink(oldname, h.at(newname)) }
func (h hostTree) Close() error                          { return nil }
func (h hostTree) OpenFile(name string, flag int, perm fs.FileMode) (*os.File, error) {
	return os.OpenFile(h.at(name), flag, perm)
}

// access è ciò che un ruolo può toccare: tree è la cartella consentita, base
// il suo percorso virtuale ("/" per gli admin).
type access struct {
	tree
	base string
}

func fsRoot() string {
	root := os.Getenv("NYRA_FS_ROOT")
	if root == "" {
		root = "/"
		if runtime.GOOS == "windows" {
			root = `C:\`
		}
	}
	return root
}

func isAdmin(request *protocol.Request) bool { return request.Identity.Role == "admin" }

// restrictedBase è il percorso virtuale della cartella dei siti.
func restrictedBase() (real, virtual string, err error) {
	root, err := filepath.Abs(fsRoot())
	if err != nil {
		return "", "", err
	}
	www, err := filepath.Abs(system.DataDir("NYRA_WWW_ROOT", "/var/www", "www"))
	if err != nil {
		return "", "", err
	}
	relative, err := filepath.Rel(root, www)
	if err != nil || !filepath.IsLocal(relative) {
		return "", "", errors.New("the sites folder is outside the file manager root")
	}
	return www, path.Join("/", filepath.ToSlash(relative)), nil
}

func open(request *protocol.Request) (*access, error) {
	if isAdmin(request) {
		root, err := filepath.Abs(fsRoot())
		if err != nil {
			return nil, err
		}
		return &access{tree: hostTree(root), base: "/"}, nil
	}
	real, virtual, err := restrictedBase()
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(real)
	if err != nil {
		return nil, err
	}
	return &access{tree: root, base: virtual}, nil
}

// resolve traduce un percorso virtuale in uno relativo alla cartella
// consentita; "." è la cartella stessa.
func (a *access) resolve(virtual string) (string, error) {
	if virtual == a.base {
		return ".", nil
	}
	relative, ok := strings.CutPrefix(virtual, strings.TrimSuffix(a.base, "/")+"/")
	if !ok {
		return "", errOutside
	}
	local, err := filepath.Localize(relative)
	if err != nil {
		return "", errors.New("invalid filesystem path")
	}
	return local, nil
}

// resolveEntry è come resolve, ma rifiuta la cartella radice.
func (a *access) resolveEntry(virtual string) (string, error) {
	name, err := a.resolve(virtual)
	if err == nil && name == "." {
		err = errRootOnly
	}
	return name, err
}

// resolveChild risolve una voce dentro una cartella.
func (a *access) resolveChild(directory, name string) (string, error) {
	return a.resolve(path.Join(directory, name))
}

// ensureFree verifica che la destinazione non esista: rename la
// sovrascriverebbe senza avvisare.
func (a *access) ensureFree(name string) error {
	_, err := a.Lstat(name)
	if err == nil {
		return errExists
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// describe rende gli errori leggibili, senza percorsi reali.
func describe(err error) error {
	if err == nil {
		return nil
	}
	var pathError *fs.PathError
	var linkError *os.LinkError
	cause := err
	if errors.As(err, &pathError) {
		cause = pathError.Err
	} else if errors.As(err, &linkError) {
		cause = linkError.Err
	}
	switch {
	case cause.Error() == "path escapes from parent": // errore non esportato di os.Root
		return errOutside
	case isNotEmpty(cause): // prima di ErrExist, che lo comprende
		return errors.New("directory is not empty")
	case isBusy(cause):
		return errors.New("file is in use")
	case isNotDirectory(cause):
		return errNotDirectory
	case isDirectory(cause):
		return errors.New("target is a directory")
	case errors.Is(cause, fs.ErrNotExist):
		return errors.New("file or directory not found")
	case errors.Is(cause, fs.ErrPermission):
		return errors.New("permission denied")
	case errors.Is(cause, fs.ErrExist):
		return errExists
	}
	return cause
}

func isoTime(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }
