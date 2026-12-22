package system

import (
	"io/fs"
	"os"
	"path/filepath"
)

// ChownTree cambia proprietario a name e a tutto il suo contenuto. Passa da
// os.Root e non segue i symlink: chi possiede la cartella potrebbe scambiarli
// durante l'operazione per farsi assegnare un file del sistema.
func ChownTree(root *os.Root, name string, uid, gid int) error {
	// WalkDir seguirebbe name, se fosse un symlink
	info, err := root.Lstat(name)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return root.Lchown(name, uid, gid)
	}
	return fs.WalkDir(root.FS(), filepath.ToSlash(name), func(path string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return root.Lchown(filepath.FromSlash(path), uid, gid)
	})
}
