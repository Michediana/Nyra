//go:build !windows

package files

import (
	"errors"
	"syscall"
)

// nonBlocking evita che l'apertura di una FIFO blocchi l'operazione.
const nonBlocking = syscall.O_NONBLOCK

func isNotEmpty(err error) bool     { return errors.Is(err, syscall.ENOTEMPTY) }
func isBusy(err error) bool         { return errors.Is(err, syscall.EBUSY) }
func isNotDirectory(err error) bool { return errors.Is(err, syscall.ENOTDIR) }
func isDirectory(err error) bool    { return errors.Is(err, syscall.EISDIR) }
func isCrossDevice(err error) bool  { return errors.Is(err, syscall.EXDEV) }
