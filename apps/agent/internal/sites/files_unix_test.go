//go:build !windows

package sites

import "syscall"

func makePipe(path string) error { return syscall.Mkfifo(path, 0o600) }
