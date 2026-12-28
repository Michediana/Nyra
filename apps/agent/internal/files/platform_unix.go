//go:build !windows

package files

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
)

// nonBlocking evita che l'apertura di una FIFO blocchi l'operazione.
const nonBlocking = syscall.O_NONBLOCK

func isNotEmpty(err error) bool     { return errors.Is(err, syscall.ENOTEMPTY) }
func isBusy(err error) bool         { return errors.Is(err, syscall.EBUSY) }
func isNotDirectory(err error) bool { return errors.Is(err, syscall.ENOTDIR) }
func isDirectory(err error) bool    { return errors.Is(err, syscall.EISDIR) }
func isCrossDevice(err error) bool  { return errors.Is(err, syscall.EXDEV) }

// device identifica il disco su cui si trova un file.
func device(info fs.FileInfo) uint64 {
	if stat, ok := info.Sys().(*syscall.Stat_t); ok {
		return uint64(stat.Dev)
	}
	return 0
}

// fileSize non conta i file che dichiarano una dimensione ma non occupano nulla.
func fileSize(info fs.FileInfo) int64 {
	if stat, ok := info.Sys().(*syscall.Stat_t); ok && stat.Blocks == 0 && info.Size() > 64<<10 {
		return 0
	}
	return info.Size()
}

// renameBetween sposta da una cartella aperta a un'altra; dei percorsi conta
// solo il nome finale.
func renameBetween(from *os.File, source string, to *os.File, target string) error {
	return unix.Renameat(int(from.Fd()), filepath.Base(source), int(to.Fd()), filepath.Base(target))
}
