package contract

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func (f filesystem) trashed(t *testing.T, role string) []object {
	t.Helper()
	out := []object{}
	for _, item := range f.ok(t, role, "fs.trash.list", object{}).(object)["items"].([]any) {
		out = append(out, item.(object))
	}
	return out
}

func (f filesystem) trashID(t *testing.T, path string) string {
	t.Helper()
	for _, item := range f.trashed(t, "admin") {
		if item["path"] == path {
			return item["id"].(string)
		}
	}
	t.Fatalf("%s is not in the trash", path)
	return ""
}

func (f filesystem) restore(t *testing.T, role, path, onConflict string) any {
	t.Helper()
	return f.ok(t, role, "fs.trash.restore", object{"id": f.trashID(t, path), "onConflict": onConflict}).(object)["path"]
}

func TestTrashRestore(t *testing.T) {
	t.Parallel()
	f := startFiles(t)
	must(t, os.WriteFile(filepath.Join(f.root, "var/www/site/sub/b.txt"), []byte("12345"), 0o640))
	if f.ok(t, "operator", "fs.list", object{"path": "/var/www/site"}).(object)["trash"] != true {
		t.Error("the trash should be available")
	}
	f.ok(t, "operator", "fs.trash", object{"path": "/var/www/site/index.html"})
	time.Sleep(5 * time.Millisecond) // l'ordine dipende dall'ora, al millesimo
	f.ok(t, "operator", "fs.trash", object{"path": "/var/www/site/sub"})
	f.missing(t, "var/www/site/index.html")
	f.missing(t, "var/www/site/sub")
	items := f.trashed(t, "operator")
	if len(items) != 2 || items[0]["path"] != "/var/www/site/sub" || items[0]["type"] != "directory" ||
		items[0]["size"] != 6.0 || items[1]["type"] != "file" || items[1]["deletedBy"] == "" {
		t.Errorf("unexpected trash: %v", items)
	}
	if got := f.restore(t, "operator", "/var/www/site/sub", "ask"); got != "/var/www/site/sub" {
		t.Errorf("restored in %v", got)
	}
	f.content(t, "var/www/site/sub/b.txt", "12345")
	if info, err := os.Stat(filepath.Join(f.root, "var/www/site/sub/b.txt")); err != nil ||
		runtime.GOOS != "windows" && info.Mode() != 0o640 {
		t.Errorf("unexpected mode: %v %v", info.Mode(), err)
	}

	// il nome nel frattempo è stato riusato
	const index = "/var/www/site/index.html"
	must(t, os.WriteFile(filepath.Join(f.root, index), []byte("nuovo"), 0o644))
	if got := f.restore(t, "operator", index, "ask"); got != nil {
		t.Errorf("restored over an existing file: %v", got)
	}
	f.content(t, "var/www/site/index.html", "nuovo")
	if got := f.restore(t, "operator", index, "rename"); got != "/var/www/site/index (ripristinato).html" {
		t.Errorf("restored in %v", got)
	}
	f.content(t, "var/www/site/index (ripristinato).html", "<h1>ciao</h1>")
	f.ok(t, "operator", "fs.trash", object{"path": index})
	must(t, os.WriteFile(filepath.Join(f.root, index), []byte("terzo"), 0o644))
	f.restore(t, "operator", index, "replace")
	f.content(t, "var/www/site/index.html", "nuovo")
	if items := f.trashed(t, "operator"); len(items) != 1 || items[0]["size"] != 5.0 {
		t.Errorf("the replaced file should be in the trash: %v", items)
	}

	// la cartella di origine non c'è più
	f.ok(t, "operator", "fs.trash", object{"path": "/var/www/site/sub/a.txt"})
	f.ok(t, "operator", "fs.trash", object{"path": "/var/www/site/sub"})
	f.restore(t, "operator", "/var/www/site/sub/a.txt", "ask")
	f.content(t, "var/www/site/sub/a.txt", "a")
}

func TestTrashPermissions(t *testing.T) {
	t.Parallel()
	home, sites := t.TempDir(), t.TempDir()
	must(t, os.Mkdir(filepath.Join(sites, "site"), 0o755))
	f := startFiles(t, "NYRA_HOME="+home, "NYRA_SITES_ROOT="+sites)
	f.fails(t, "viewer", "fs.trash", object{"path": "/var/www/site/index.html"}, "requires the operator role")
	f.fails(t, "viewer", "fs.trash.list", object{}, "requires the operator role")
	f.fails(t, "operator", "fs.trash.settings", object{"days": 1}, "requires the admin role")
	f.fails(t, "operator", "fs.trash", object{"path": "/etc/secret"}, "outside the folder")
	f.fails(t, "admin", "fs.trash", object{"path": "/etc"}, "cartella di sistema")
	f.fails(t, "admin", "fs.trash", object{"path": "/var/www/site"}, "cartella di un sito")
	f.fails(t, "admin", "fs.trash", object{"path": "/manca"}, "not found")
	f.fails(t, "admin", "fs.trash", object{"path": "/"}, "root")
	f.fails(t, "admin", "fs.trash", object{"path": "/@volumes/x/y"}, "cestino non è disponibile")
	f.fails(t, "admin", "fs.trash.restore", object{"id": "../../../etc", "onConflict": "ask"}, "id")

	f.ok(t, "admin", "fs.trash", object{"path": "/etc/secret"})
	id := f.trashID(t, "/etc/secret")
	if items := f.trashed(t, "operator"); len(items) != 0 {
		t.Errorf("an operator sees files outside the sites: %v", items)
	}
	f.fails(t, "operator", "fs.trash.restore", object{"id": id, "onConflict": "ask"}, "non è più nel cestino")
	f.succeeds(t, "operator", "fs.trash.delete", object{"ids": []any{id}})
	f.realContent(t, filepath.Join(home, "panel/trash", id, "item"), "top secret")
	if runtime.GOOS != "windows" {
		if info, err := os.Stat(filepath.Join(home, "panel/trash")); err != nil || info.Mode().Perm() != 0o700 {
			t.Errorf("the trash is readable by others: %v %v", info, err)
		}
	}
	f.succeeds(t, "admin", "fs.trash.delete", object{"ids": []any{id}})
	left, err := os.ReadDir(filepath.Join(home, "panel/trash"))
	if err != nil || len(left) != 0 {
		t.Errorf("leftovers: %v %v", left, err)
	}
}

func (f filesystem) realContent(t *testing.T, name, want string) {
	t.Helper()
	if got, err := os.ReadFile(name); err != nil || string(got) != want {
		t.Errorf("%s: %q %v", name, got, err)
	}
}

// Nel cestino finisce il symlink, non ciò a cui punta; e da un symlink che esce
// dai siti un operatore non può eliminare nulla.
func TestTrashSymlinks(t *testing.T) {
	t.Parallel()
	f := startFiles(t)
	f.symlink(t, filepath.Join(f.root, "etc"), "var/www/site/conf")
	f.fails(t, "operator", "fs.trash", object{"path": "/var/www/site/conf/secret"}, "outside the folder")
	// un admin ci passa, ma il file non era nei siti: gli operatori non lo vedono
	f.ok(t, "admin", "fs.trash", object{"path": "/var/www/site/conf/secret"})
	if items := f.trashed(t, "operator"); len(items) != 0 {
		t.Errorf("an operator sees files outside the sites: %v", items)
	}
	f.restore(t, "admin", "/var/www/site/conf/secret", "ask")
	f.ok(t, "operator", "fs.trash", object{"path": "/var/www/site/conf"})
	f.content(t, "etc/secret", "top secret")
	f.restore(t, "operator", "/var/www/site/conf", "ask")
	if info, err := os.Lstat(filepath.Join(f.root, "var/www/site/conf")); err != nil || info.Mode()&fs.ModeSymlink == 0 {
		t.Errorf("not a symlink any more: %v %v", info, err)
	}
}

func TestTrashExpires(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	trash := filepath.Join(home, "panel/trash")
	old, recent := strings.Repeat("A", 26), strings.Repeat("B", 26)
	for id, age := range map[string]int{old: 31, recent: 29} {
		must(t, os.MkdirAll(filepath.Join(trash, id), 0o700))
		must(t, os.WriteFile(filepath.Join(trash, id, "item"), []byte("x"), 0o600))
		info, err := json.Marshal(object{"id": id, "path": "/var/www/site/" + id, "type": "file", "size": 1,
			"deletedAt": time.Now().UTC().AddDate(0, 0, -age).Format("2006-01-02T15:04:05.000Z"), "deletedBy": "io", "inSites": true})
		must(t, err)
		must(t, os.WriteFile(filepath.Join(trash, id, "info.json"), info, 0o600))
	}
	// resti di operazioni interrotte
	must(t, os.MkdirAll(filepath.Join(trash, ".purge-X", "item"), 0o700))
	must(t, os.MkdirAll(filepath.Join(trash, strings.Repeat("C", 26)), 0o700))
	f := startFiles(t, "NYRA_HOME="+home)
	var left []os.DirEntry
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if left, _ = os.ReadDir(trash); len(left) == 1 {
			break
		}
	}
	if len(left) != 1 || left[0].Name() != recent {
		t.Errorf("unexpected trash: %v", left)
	}
	f.ok(t, "admin", "fs.trash.settings", object{"days": 0})
	if days := f.ok(t, "admin", "fs.trash.list", object{}).(object)["days"]; days != 0.0 {
		t.Errorf("unexpected days: %v", days)
	}
}

func TestFolderSize(t *testing.T) {
	t.Parallel()
	f := startFiles(t)
	f.symlink(t, filepath.Join(f.root, "etc"), "var/www/site/conf") // non si conta
	got := f.ok(t, "viewer", "fs.size", object{"path": "/var/www/site"}).(object)
	if got["sizeBytes"] != 14.0 || got["complete"] != true {
		t.Errorf("unexpected size: %v", got)
	}
	f.fails(t, "viewer", "fs.size", object{"path": "/etc"}, "outside the folder")
	f.fails(t, "viewer", "fs.size", object{"path": "/var/www/site/index.html"}, "not a directory")
	f.fails(t, "viewer", "fs.size", object{"path": "/var/www/site/conf"}, "not a directory")
}
