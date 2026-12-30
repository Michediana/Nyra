//go:build !linux

package sites

import (
	"errors"
	"os"
)

func openPTY() (control, tty *os.File, err error) { return nil, nil, errors.ErrUnsupported }

func resizePTY(*os.File, int, int) error { return errors.ErrUnsupported }
