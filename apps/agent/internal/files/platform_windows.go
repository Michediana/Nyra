package files

import (
	"errors"
	"io/fs"
	"os"
	"syscall"

	"golang.org/x/sys/windows"
)

const nonBlocking = 0

func isNotEmpty(err error) bool { return errors.Is(err, windows.ERROR_DIR_NOT_EMPTY) }
func isBusy(err error) bool     { return errors.Is(err, windows.ERROR_SHARING_VIOLATION) }
func isNotDirectory(err error) bool {
	return errors.Is(err, windows.ERROR_DIRECTORY) || errors.Is(err, syscall.ENOTDIR)
}
func isDirectory(err error) bool   { return errors.Is(err, syscall.EISDIR) }
func isCrossDevice(err error) bool { return errors.Is(err, windows.ERROR_NOT_SAME_DEVICE) }

func device(fs.FileInfo) uint64       { return 0 }
func fileSize(info fs.FileInfo) int64 { return info.Size() }

func renameBetween(_ *os.File, source string, _ *os.File, target string) error {
	return os.Rename(source, target)
}
