package files

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"nyra/agent/internal/protocol"
)

func Copy(request *protocol.Request) (any, error) {
	return nil, transfer(request, "copy", copyTree)
}

func Move(request *protocol.Request) (any, error) {
	return nil, transfer(request, "move", func(t tree, from, to string) error {
		err := t.Rename(from, to)
		if !isCrossDevice(err) {
			return err
		}
		// rename non attraversa i filesystem: copia e poi rimuove
		if err := copyTree(t, from, to); err != nil {
			return err
		}
		return t.RemoveAll(from)
	})
}

func transfer(request *protocol.Request, mode string, run func(t tree, from, to string) error) error {
	source, directory := request.Operation.Payload.String("source"), request.Operation.Payload.String("destinationDir")
	fromVolume, sourceIsVolume := parseVolumePath(source)
	toVolume, targetIsVolume := parseVolumePath(directory)
	if sourceIsVolume || targetIsVolume {
		if !sourceIsVolume || !targetIsVolume {
			return errVolumeBoundary
		}
		return fromVolume.transfer(request, toVolume, mode)
	}

	a, err := open(request)
	if err != nil {
		return describe(err)
	}
	defer a.Close()
	from, err := a.resolveEntry(source)
	if err != nil {
		return err
	}
	if directory == source || strings.HasPrefix(directory, source+"/") {
		return errIntoItself
	}
	to, err := a.resolveChild(directory, path.Base(source))
	if err != nil {
		return err
	}
	if err := a.ensureFree(to); err != nil {
		return describe(err)
	}
	if err := run(a, from, to); err != nil {
		return describe(err)
	}
	return describe(a.adopt(to))
}

// copyTree copia file, cartelle e symlink (come tali). Se fallisce rimuove la
// copia parziale, che è sempre stata creata da questa chiamata.
func copyTree(t tree, from, to string) error {
	info, err := t.Lstat(from)
	if err != nil {
		return err
	}
	c := copier{tree: t}
	err = c.copy(from, to, info)
	if err != nil && c.created {
		if cleanupErr := t.RemoveAll(to); cleanupErr != nil {
			return errors.New(describe(err).Error() + " (a partial copy was left behind)")
		}
	}
	return err
}

type copier struct {
	tree
	created bool
	target  fs.FileInfo // la cartella di destinazione, per riconoscerla nella sorgente
}

func (c *copier) copy(from, to string, info fs.FileInfo) error {
	switch mode := info.Mode(); {
	case mode.IsDir():
		return c.copyDirectory(from, to, info)
	case mode.IsRegular():
		return c.copyFile(from, to)
	case mode&fs.ModeSymlink != 0:
		link, err := c.Readlink(from)
		if err != nil {
			return err
		}
		if err := c.Symlink(link, to); err != nil {
			return err
		}
		c.created = true
		return nil
	}
	return errors.New("cannot copy special files (sockets, pipes, devices)")
}

func (c *copier) copyDirectory(from, to string, info fs.FileInfo) error {
	// passando da un symlink la destinazione può trovarsi dentro la sorgente
	// anche se i percorsi non lo mostrano: senza controllo non finirebbe mai
	if c.target != nil && os.SameFile(info, c.target) {
		return errIntoItself
	}
	if err := c.Mkdir(to, 0o700); err != nil {
		return err
	}
	c.created = true
	if c.target == nil {
		target, err := c.Lstat(to)
		if err != nil {
			return err
		}
		c.target = target
	}
	names, err := readNames(c, from)
	if err != nil {
		return err
	}
	for _, name := range names {
		source := filepath.Join(from, name)
		child, err := c.Lstat(source)
		if err != nil {
			return err
		}
		if err := c.copy(source, filepath.Join(to, name), child); err != nil {
			return err
		}
	}
	return c.Chmod(to, info.Mode().Perm())
}

// copyFile conserva solo i permessi rwx. La copia appartiene all'agent (root):
// conservare setuid/setgid trasformerebbe il file di un utente qualsiasi in un
// programma eseguito come root.
func (c *copier) copyFile(from, to string) error {
	source, info, err := openRegular(c, from)
	if err != nil {
		return err
	}
	defer source.Close()
	target, err := c.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	c.created = true
	_, err = io.Copy(target, source)
	if err == nil {
		err = target.Chmod(info.Mode().Perm())
	}
	if closeErr := target.Close(); err == nil {
		err = closeErr
	}
	return err
}
