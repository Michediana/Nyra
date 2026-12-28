// Package files implementa le operazioni fs.* del file manager.
//
// Gli admin vedono tutto il filesystem sotto NYRA_FS_ROOT. Gli altri ruoli
// possono usare solo la cartella dei siti (NYRA_WWW_ROOT) e non i volumi Docker.
package files

import (
	"errors"
	"io/fs"
	"os"
	"os/user"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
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

// adopt assegna al proprietario del sito ciò che l'agent, che è root, vi ha
// appena creato: altrimenti il sito potrebbe leggerlo ma non modificarlo.
// Fuori dai siti non fa nulla.
func (a *access) adopt(name string) error {
	owner, err := siteOwner(filepath.Join(a.real, name))
	if err != nil || owner == nil {
		return err
	}
	root, err := os.OpenRoot(owner.folder)
	if err != nil {
		return err
	}
	defer root.Close()
	return system.ChownTree(root, owner.inside, owner.uid, owner.gid)
}

type ownership struct {
	folder   string // la cartella del sito
	inside   string // il percorso al suo interno
	uid, gid int
}

// siteOwner dice a chi deve appartenere un percorso reale, la cui cartella
// esiste già; nil se non è dentro un sito.
func siteOwner(target string) (*ownership, error) {
	if os.Geteuid() != 0 {
		return nil, nil
	}
	www, err := filepath.EvalSymlinks(system.WWWRoot())
	if err != nil {
		return nil, nil
	}
	// un admin può arrivarci, o uscirne, passando da un symlink
	parent, err := filepath.EvalSymlinks(filepath.Dir(target))
	if err != nil {
		return nil, err
	}
	relative, err := filepath.Rel(www, filepath.Join(parent, filepath.Base(target)))
	if err != nil || !filepath.IsLocal(relative) {
		return nil, nil
	}
	site, inside, ok := strings.Cut(relative, string(filepath.Separator))
	if !ok {
		return nil, nil
	}
	folder := filepath.Join(www, site)
	info, err := os.Lstat(folder)
	if err != nil || !info.IsDir() {
		return nil, err
	}
	uid, _, ok := system.Owner(info)
	if !ok || uid == 0 {
		return nil, nil
	}
	// il gruppo della cartella è quello dei web server, non quello del sito
	account, err := user.LookupId(strconv.Itoa(uid))
	if err != nil {
		return nil, nil
	}
	gid, err := strconv.Atoi(account.Gid)
	if err != nil {
		return nil, err
	}
	return &ownership{folder, inside, uid, gid}, nil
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
	real string // percorso reale della cartella consentita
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
	www, err := filepath.Abs(system.WWWRoot())
	if err != nil {
		return "", "", err
	}
	name := VirtualPath(www)
	if name == nil {
		return "", "", errors.New("the sites folder is outside the file manager root")
	}
	return www, *name, nil
}

// VirtualPath traduce un percorso reale in quello usato dal file manager, nil
// se è fuori dalla sua radice.
func VirtualPath(real string) *string {
	root, err := filepath.Abs(fsRoot())
	if err != nil {
		return nil
	}
	relative, err := filepath.Rel(root, real)
	if err != nil || !filepath.IsLocal(relative) {
		return nil
	}
	name := path.Join("/", filepath.ToSlash(relative))
	return &name
}

func open(request *protocol.Request) (*access, error) {
	if isAdmin(request) {
		root, err := filepath.Abs(fsRoot())
		if err != nil {
			return nil, err
		}
		return &access{tree: hostTree(root), base: "/", real: root}, nil
	}
	real, virtual, err := restrictedBase()
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(real)
	if err != nil {
		return nil, err
	}
	return &access{tree: root, base: virtual, real: real}, nil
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
