//go:build !windows

package sites

import (
	"os"
	"syscall"
)

// openNoWait: aprire una pipe in lettura aspetterebbe chi ci scrive.
const openNoWait = os.O_RDONLY | syscall.O_NONBLOCK
