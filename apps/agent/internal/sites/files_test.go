package sites

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func newSite(t *testing.T, domain string) *record {
	t.Helper()
	r := &record{Domain: domain, Kind: "static", Root: filepath.Join(os.Getenv("NYRA_WWW_ROOT"), domain)}
	r.applyDefaults()
	if err := errors.Join(os.MkdirAll(r.Root, 0o755), os.MkdirAll(siteDir(domain), 0o755), r.saveSettings()); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestArchiveAndRestore(t *testing.T) {
	dir := t.TempDir()
	t.Cleanup(func() { // senza essere root, "chiusa" impedirebbe di togliere la cartella
		filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
			if err == nil && entry.IsDir() {
				os.Chmod(path, 0o755)
			}
			return nil
		})
	})
	t.Setenv("NYRA_HOME", dir)
	t.Setenv("NYRA_WWW_ROOT", filepath.Join(dir, "www"))
	t.Setenv("NYRA_SITES_ROOT", filepath.Join(dir, "sites"))
	r := newSite(t, "a.test")
	write := func(root, name, content string, mode fs.FileMode) {
		t.Helper()
		path := filepath.Join(root, name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, []byte(content), mode), os.Chmod(path, mode)); err != nil {
			t.Fatal(err)
		}
	}
	long := strings.Repeat("cartella-lunga/", 12) + "città.txt"
	write(r.Root, "index.html", "prima", 0o640)
	write(r.Root, ".env", "segreto", 0o600)
	write(r.Root, long, "lungo", 0o644)
	write(r.Root, "chiusa/dentro.txt", "x", 0o644)
	if err := os.Mkdir(filepath.Join(r.Root, "vuota"), 0o755); err != nil {
		t.Fatal(err)
	}
	unix := runtime.GOOS != "windows"
	outside := filepath.Join(dir, "segreto.txt")
	write(dir, "segreto.txt", "FUORI", 0o600)
	if unix {
		if err := errors.Join(os.Symlink(outside, filepath.Join(r.Root, "fuga")), os.Symlink("index.html", filepath.Join(r.Root, "interno")),
			os.Chmod(filepath.Join(r.Root, "chiusa"), 0o555), os.Chmod(filepath.Join(r.Root, "vuota"), fs.ModeSetgid|0o770), makePipe(filepath.Join(r.Root, "pipe"))); err != nil {
			t.Fatal(err)
		}
		write(r.Root, "nome-\xe8.txt", "latin1", 0o644) // non UTF-8
	}
	old := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := os.Chtimes(filepath.Join(r.Root, "index.html"), old, old); err != nil {
		t.Fatal(err)
	}

	var archive bytes.Buffer
	if err := Archive("a.test", &archive); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(archive.Bytes(), []byte("FUORI")) {
		t.Error("il contenuto di un collegamento non deve finire nella copia")
	}

	write(r.Root, "index.html", "dopo", 0o640)
	write(r.Root, "aggiunto.txt", "nuovo", 0o644)
	lines := []string{}
	if err := RestoreFiles("a.test", bytes.NewReader(archive.Bytes()), func(line string) { lines = append(lines, line) }); err != nil {
		t.Fatal(err)
	}
	read := func(name string) string {
		content, err := os.ReadFile(filepath.Join(r.Root, name))
		if err != nil {
			return err.Error()
		}
		return string(content)
	}
	if read("index.html") != "prima" || read(".env") != "segreto" || read(long) != "lungo" || read("chiusa/dentro.txt") != "x" {
		t.Errorf("contenuto inatteso: %q %q %q", read("index.html"), read(".env"), read(long))
	}
	if exists(filepath.Join(r.Root, "aggiunto.txt")) || !exists(filepath.Join(r.Root, "vuota")) {
		t.Error("la cartella deve tornare esattamente com'era")
	}
	if info, err := os.Stat(filepath.Join(r.Root, "index.html")); err != nil || !info.ModTime().Equal(old) {
		t.Errorf("data del file: %v %v", info, err)
	}
	if unix {
		for name, want := range map[string]fs.FileMode{"index.html": 0o640, ".env": 0o600, "chiusa": fs.ModeDir | 0o555, "vuota": fs.ModeDir | 0o770} {
			if info, err := os.Lstat(filepath.Join(r.Root, name)); err != nil || info.Mode() != want {
				t.Errorf("%s: %v %v", name, info.Mode(), err)
			}
		}
		if target, _ := os.Readlink(filepath.Join(r.Root, "fuga")); target != outside || read("nome-\xe8.txt") != "latin1" {
			t.Errorf("collegamento %q, nome %q", target, read("nome-\xe8.txt"))
		}
		if exists(filepath.Join(r.Root, "pipe")) {
			t.Error("le pipe non si salvano")
		}
	}

	// un archivio interrotto non tocca il sito, e non lascia resti
	write(r.Root, "index.html", "attuale", 0o640)
	if err := RestoreFiles("a.test", bytes.NewReader(archive.Bytes()[:archive.Len()/2+100]), func(string) {}); err == nil {
		t.Error("un archivio a metà va rifiutato")
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "www", restoring+"*")); read("index.html") != "attuale" || len(left) != 0 {
		t.Errorf("il sito doveva restare com'era: %q %v", read("index.html"), left)
	}

	newSite(t, "b.test") // si può portare in un altro sito
	if err := RestoreFiles("b.test", bytes.NewReader(archive.Bytes()), func(string) {}); err != nil || !exists(filepath.Join(dir, "www", "b.test", ".env")) {
		t.Errorf("altro sito: %v", err)
	}
}

func TestReservedPool(t *testing.T) {
	for text, refused := range map[string]bool{
		"pm.max_children = 20\nphp_value[memory_limit] = 512M\n": false,
		"; user = root\n":               false,
		"php_admin_value[user_dir] = x": false,
		"[altro]\n":                     true,
		"  USER = root":                 true,
		"a = b\nlisten.mode = 0666":     true,
		"include=/etc/passwd":           true,
	} {
		if got := reservedPool.MatchString(text); got != refused {
			t.Errorf("%q: %v", text, got)
		}
	}
}
