//go:build !windows

package contract

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func (f filesystem) stat(t *testing.T, name, want string) {
	t.Helper()
	info, err := os.Lstat(filepath.Join(f.root, name))
	must(t, err)
	stat := info.Sys().(*syscall.Stat_t)
	if got := fmt.Sprintf("%o %d %d", stat.Mode&0o7777, stat.Uid, stat.Gid); got != want {
		t.Errorf("%s: %s instead of %s", name, got, want)
	}
}

func TestPermissions(t *testing.T) {
	t.Parallel()
	if os.Geteuid() != 0 {
		t.Skip("requires root")
	}
	sites := t.TempDir()
	must(t, os.Mkdir(filepath.Join(sites, "site"), 0o755))
	f := startFiles(t, "NYRA_SITES_ROOT="+sites)
	real := func(name string) string { return filepath.Join(f.root, name) }
	must(t, os.Mkdir(real("var/www/site/sub/deep"), 0o700))
	must(t, os.Chmod(real("var/www/site/sub/deep"), 0o700|os.ModeSetgid))
	must(t, os.WriteFile(real("var/www/site/sub/deep/run.sh"), []byte("x"), 0o700))
	must(t, os.Chmod(real("var/www/site/sub/deep/run.sh"), 0o755|os.ModeSetuid))
	f.symlink(t, real("etc/secret"), "var/www/site/sub/link")
	f.symlink(t, real("etc"), "var/www/site/sub/folder")
	payload := func(path, name string, extra object) object {
		out := object{"path": path, "names": []any{name}}
		for key, value := range extra {
			out[key] = value
		}
		return out
	}

	// senza ricorsione cambia solo la voce scelta
	f.succeeds(t, "operator", "fs.permissions", payload("/var/www/site", "sub", object{"folderMode": "750"}))
	f.stat(t, "var/www/site/sub", "750 0 0")
	f.stat(t, "var/www/site/sub/a.txt", "644 0 0")
	f.stat(t, "var/www/site/sub/deep", "2700 0 0")

	// cartelle e file separati, bit speciali conservati, symlink non seguiti
	f.succeeds(t, "operator", "fs.permissions", payload("/var/www/site", "sub", object{"folderMode": "755", "fileMode": "600", "recursive": true}))
	f.stat(t, "var/www/site/sub/deep", "2755 0 0")
	f.stat(t, "var/www/site/sub/a.txt", "600 0 0")
	f.stat(t, "var/www/site/sub/deep/run.sh", "4600 0 0")
	f.stat(t, "etc/secret", "644 0 0")
	f.stat(t, "etc", "755 0 0")

	// proprietario: un programma setuid non deve passare a un altro utente
	f.succeeds(t, "admin", "fs.permissions", payload("/var/www/site", "sub", object{"owner": "daemon", "group": "2", "fileMode": "755", "recursive": true}))
	f.stat(t, "var/www/site/sub", "755 1 2")
	f.stat(t, "var/www/site/sub/deep/run.sh", "755 1 2")
	f.stat(t, "var/www/site/sub/link", "777 1 2")
	f.stat(t, "etc/secret", "644 0 0")
	f.stat(t, "etc", "755 0 0")

	// di un sito cambia il contenuto, non la cartella
	f.succeeds(t, "operator", "fs.permissions", payload("/var/www", "site", object{"folderMode": "711", "recursive": true}))
	f.stat(t, "var/www/site", "755 0 0")
	f.stat(t, "var/www/site/sub", "711 1 2")
	entry := f.ok(t, "operator", "fs.list", object{"path": "/var/www/site"}).(object)["entries"].([]any)[0].(object)
	if entry["owner"] != "daemon" || entry["group"] != "bin" {
		t.Errorf("unexpected owner: %v", entry)
	}

	mode := object{"folderMode": "700", "fileMode": "600", "recursive": true}
	f.fails(t, "viewer", "fs.permissions", payload("/var/www/site", "sub", mode), "requires the operator role")
	f.fails(t, "operator", "fs.permissions", payload("/var/www/site", "sub", object{"owner": "root"}), "solo un amministratore")
	f.fails(t, "operator", "fs.permissions", payload("/", "etc", mode), "outside the folder")
	f.fails(t, "operator", "fs.permissions", payload("/var/www", "site", object{"folderMode": "700"}), "cartella principale")
	f.fails(t, "admin", "fs.permissions", payload("/", "etc", mode), "cartella di sistema")
	f.fails(t, "admin", "fs.permissions", payload("/var", "www", mode), "cartella di sistema")
	f.fails(t, "admin", "fs.permissions", payload("/var/www/site/sub", "link", mode), "collegamenti")
	f.fails(t, "admin", "fs.permissions", payload("/var/www/site", "sub", nil), "nulla da cambiare")
	f.fails(t, "admin", "fs.permissions", payload("/var/www/site", "sub", object{"owner": "nessuno-così"}), "owner")
	f.fails(t, "admin", "fs.permissions", payload("/var/www/site", "sub", object{"owner": "inesistente"}), "non esiste")
	f.fails(t, "admin", "fs.permissions", payload("/var/www/site", "sub", object{"fileMode": "888"}), "fileMode")
	f.fails(t, "admin", "fs.permissions", payload("/@volumes/x", "y", mode), "volumi Docker")
}

func TestAccounts(t *testing.T) {
	t.Parallel()
	if os.Geteuid() != 0 {
		t.Skip("requires root")
	}
	f := startFiles(t)
	must(t, os.Chown(filepath.Join(f.root, "var/www/site"), 1, 0))
	f.fails(t, "operator", "fs.accounts", object{"path": "/var/www/site"}, "requires the admin role")
	got := f.ok(t, "admin", "fs.accounts", object{"path": "/var/www/site"}).(object)
	if site, _ := got["site"].(object); site["owner"] != "daemon" || site["group"] != "daemon" || len(got["users"].([]any)) < 3 {
		t.Errorf("unexpected accounts: %v", got)
	}
	if got := f.ok(t, "admin", "fs.accounts", object{"path": "/etc"}).(object); got["site"] != nil {
		t.Errorf("unexpected site: %v", got)
	}
}
