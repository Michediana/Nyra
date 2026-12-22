//go:build !windows

package system

import (
	"io/fs"
	"syscall"
)

// Owner è il proprietario di un file.
func Owner(info fs.FileInfo) (uid, gid int, ok bool) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, false
	}
	return int(stat.Uid), int(stat.Gid), true
}
