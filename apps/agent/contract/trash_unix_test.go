//go:build !windows

package contract

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// Il proprietario resta quello di prima; se nel frattempo il sito è stato
// ricreato con un altro utente, i file passano a quello.
func TestTrashOwnership(t *testing.T) {
	t.Parallel()
	if os.Geteuid() != 0 {
		t.Skip("requires root")
	}
	f := startFiles(t)
	site, file := filepath.Join(f.root, "var/www/site"), filepath.Join(f.root, "var/www/site/sub/a.txt")
	owner := func(want uint32) {
		t.Helper()
		info, err := os.Lstat(file)
		must(t, err)
		if got := info.Sys().(*syscall.Stat_t).Uid; got != want {
			t.Errorf("owner %d instead of %d", got, want)
		}
	}
	const first, other, second = 1, 2, 3 // daemon, bin, sys: esistono su ogni Linux
	must(t, os.Chown(site, first, first))
	must(t, os.Chown(file, other, other))
	payload := object{"path": "/var/www/site/sub"}
	f.ok(t, "operator", "fs.trash", payload)
	f.restore(t, "operator", "/var/www/site/sub", "ask")
	owner(other)
	f.ok(t, "operator", "fs.trash", payload)
	must(t, os.Chown(site, second, second))
	f.restore(t, "operator", "/var/www/site/sub", "ask")
	owner(second)
}
