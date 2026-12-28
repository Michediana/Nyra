package contract

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

type zipped struct {
	name, content string
	mode          fs.FileMode
	raw           bool // il nome non è UTF-8
}

func (f filesystem) zip(t *testing.T, name string, entries ...zipped) []byte {
	t.Helper()
	var out bytes.Buffer
	archive := zip.NewWriter(&out)
	for _, e := range entries {
		header := &zip.FileHeader{Name: e.name, Method: zip.Deflate, NonUTF8: e.raw}
		if e.mode != 0 {
			header.SetMode(e.mode)
		}
		w, err := archive.CreateHeader(header)
		must(t, err)
		if e.content != "" {
			_, err = w.Write([]byte(e.content))
			must(t, err)
		}
	}
	must(t, archive.Close())
	must(t, os.WriteFile(filepath.Join(f.root, name), out.Bytes(), 0o644))
	return out.Bytes()
}

// job avvia un'operazione in background e ne attende la fine.
func (f filesystem) job(t *testing.T, role, opType string, payload object) object {
	t.Helper()
	return f.finish(t, f.ok(t, role, opType, payload).(object)["jobId"])
}

func (f filesystem) finish(t *testing.T, id any) object {
	t.Helper()
	for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if job := f.ok(t, "operator", "fs.job", object{"jobId": id}).(object); job["state"] != "running" {
			return job
		}
	}
	t.Fatal("the job never finished")
	return nil
}

func (f filesystem) succeeds(t *testing.T, role, opType string, payload object) object {
	t.Helper()
	job := f.job(t, role, opType, payload)
	if job["state"] != "success" {
		t.Fatalf("%s %v: %v", opType, payload, job["error"])
	}
	return job
}

func (f filesystem) jobFails(t *testing.T, role, opType string, payload object, want string) {
	t.Helper()
	job := f.job(t, role, opType, payload)
	message, _ := job["error"].(string)
	if job["state"] != "error" || !strings.Contains(message, want) {
		t.Errorf("%s %v: want error %q, got %v", opType, payload, want, job)
	}
	if strings.Contains(message, f.root) {
		t.Errorf("error reveals the real path: %s", message)
	}
}

func (f filesystem) missing(t *testing.T, name string) {
	t.Helper()
	if _, err := os.Lstat(filepath.Join(f.root, name)); !os.IsNotExist(err) {
		t.Errorf("%s should not exist (%v)", name, err)
	}
}

func (f filesystem) leftovers(t *testing.T) {
	t.Helper()
	must(t, filepath.WalkDir(f.root, func(name string, _ fs.DirEntry, err error) error {
		if strings.Contains(name, ".nyra-") {
			t.Errorf("left behind: %s", name)
		}
		return err
	}))
}

func TestExtract(t *testing.T) {
	t.Parallel()
	f := startFiles(t)
	f.zip(t, "var/www/site/app.zip",
		zipped{name: "app/"}, zipped{name: "app/empty/"},
		zipped{name: "app/a.txt", content: "alfa"},
		zipped{name: "no/header/b.txt", content: "beta"}, // le cartelle non sono elencate
		zipped{name: `win\dir\c.txt`, content: "gamma"},
		zipped{name: "caff\x8a.txt", content: "dos", raw: true},
		zipped{name: "vuoto.txt"},
		zipped{name: "__MACOSX/._a.txt", content: "x"},
		zipped{name: "link", content: "/etc", mode: fs.ModeSymlink | 0o777},
	)
	job := f.succeeds(t, "operator", "fs.extract", object{"path": "/var/www/site/app.zip"})
	if log := job["log"].(string); !strings.Contains(log, "saltati: 1") || !strings.Contains(log, "estratti: 5") {
		t.Fatalf("unexpected job: %v", job)
	}
	for name, want := range map[string]string{"app/a.txt": "alfa", "no/header/b.txt": "beta", "win/dir/c.txt": "gamma", "caffè.txt": "dos", "vuoto.txt": ""} {
		f.content(t, "var/www/site/"+name, want)
	}
	if got := names(f.ok(t, "viewer", "fs.list", object{"path": "/var/www/site"})); got != "app,no,sub,win,app.zip,caffè.txt,index.html,vuoto.txt" {
		t.Errorf("unexpected entries: %s", got)
	}
	if info, err := os.Stat(filepath.Join(f.root, "var/www/site/app/empty")); err != nil || !info.IsDir() {
		t.Errorf("empty folder missing: %v", err)
	}
	f.leftovers(t)
}

func TestExtractAsksBeforeReplacing(t *testing.T) {
	t.Parallel()
	f := startFiles(t)
	f.zip(t, "var/www/site/app.zip", zipped{name: "new.txt", content: "n"},
		zipped{name: "sub/a.txt", content: "nuovo"}, zipped{name: "index.html", content: "nuovo"})
	result := f.succeeds(t, "operator", "fs.extract", object{"path": "/var/www/site/app.zip"})
	if result["conflictCount"] != 2.0 || toJSON(result["conflicts"]) != `["sub/a.txt","index.html"]` {
		t.Fatalf("unexpected result: %v", result)
	}
	f.content(t, "var/www/site/index.html", "<h1>ciao</h1>")
	f.missing(t, "var/www/site/new.txt")
	f.succeeds(t, "operator", "fs.extract", object{"path": "/var/www/site/app.zip", "overwrite": true})
	f.content(t, "var/www/site/index.html", "nuovo")
	f.content(t, "var/www/site/sub/a.txt", "nuovo")
	f.leftovers(t)

	// file al posto di una cartella e viceversa
	f.zip(t, "var/www/site/bad.zip", zipped{name: "sub", content: "x"})
	f.jobFails(t, "admin", "fs.extract", object{"path": "/var/www/site/bad.zip", "overwrite": true}, "è già una cartella")
	f.zip(t, "var/www/site/bad.zip", zipped{name: "index.html/"})
	f.jobFails(t, "admin", "fs.extract", object{"path": "/var/www/site/bad.zip", "overwrite": true}, "è già un file")
}

func TestExtractRejectsBadArchives(t *testing.T) {
	t.Parallel()
	f := startFiles(t)
	const archive = "/var/www/site/bad.zip"
	for _, name := range []string{"../evil.txt", "a/../../evil.txt", "/etc/evil.txt", `..\evil.txt`} {
		f.zip(t, "var/www/site/bad.zip", zipped{name: "ok.txt", content: "ok"}, zipped{name: name, content: "x"})
		f.jobFails(t, "admin", "fs.extract", object{"path": archive}, "percorso non valido")
	}
	f.missing(t, "var/www/site/ok.txt")
	bad := filepath.Join(f.root, "var/www/site/bad.zip")
	must(t, os.WriteFile(bad, []byte("not a zip"), 0o644))
	f.jobFails(t, "admin", "fs.extract", object{"path": archive}, "non è un archivio riconosciuto")

	// il bit 0 dei flag nell'indice (6 byte dopo PK\1\2 e le due versioni) indica una password
	content := f.zip(t, "var/www/site/bad.zip", zipped{name: "a.txt", content: "x"})
	index := bytes.Index(content, []byte("PK\x01\x02"))
	locked := bytes.Clone(content)
	locked[index+8] |= 1
	must(t, os.WriteFile(bad, locked, 0o644))
	f.jobFails(t, "admin", "fs.extract", object{"path": archive}, "password")

	// dimensione dichiarata (24 byte dopo) falsa: gli zip bomb la nascondono così
	content = f.zip(t, "var/www/site/bad.zip", zipped{name: "a.txt", content: strings.Repeat("x", 100_000)})
	index = bytes.Index(content, []byte("PK\x01\x02"))
	copy(content[index+24:], []byte{10, 0, 0, 0})
	must(t, os.WriteFile(bad, content, 0o644))
	f.jobFails(t, "admin", "fs.extract", object{"path": archive}, "danneggiato")
	f.missing(t, "var/www/site/a.txt")
	f.leftovers(t)
}

func TestExtractPermissions(t *testing.T) {
	t.Parallel()
	f := startFiles(t)
	f.zip(t, "var/www/site/app.zip", zipped{name: "run.sh", content: "x", mode: 0o700 | fs.ModeSetuid}, zipped{name: "secret.txt", content: "x", mode: 0o600})
	f.zip(t, "etc/app.zip", zipped{name: "x", content: "x"})
	f.fails(t, "viewer", "fs.extract", object{"path": "/var/www/site/app.zip"}, "requires the operator role")
	f.fails(t, "operator", "fs.extract", object{"path": "/etc/app.zip"}, "outside the folder")
	f.fails(t, "admin", "fs.extract", object{"path": "/@volumes/data/app.zip"}, "volumi Docker")
	f.succeeds(t, "admin", "fs.extract", object{"path": "/var/www/site/app.zip"})
	if runtime.GOOS != "windows" {
		for name, want := range map[string]fs.FileMode{"run.sh": 0o755, "secret.txt": 0o644} {
			info, err := os.Stat(filepath.Join(f.root, "var/www/site", name))
			must(t, err)
			if info.Mode() != want {
				t.Errorf("%s: want %v, got %v", name, want, info.Mode())
			}
		}
	}
}

// Un sito può mettere un link nella sua cartella e aspettare che un admin vi
// estragga uno zip: neanche così si esce.
func TestExtractDoesNotFollowSymlinksOutside(t *testing.T) {
	t.Parallel()
	f := startFiles(t)
	f.symlink(t, filepath.Join(f.root, "etc"), "var/www/site/conf")
	f.symlink(t, filepath.Join(f.root, "etc/secret"), "var/www/site/file")
	f.zip(t, "var/www/site/a.zip", zipped{name: "conf/secret", content: "evil"})
	f.zip(t, "var/www/site/b.zip", zipped{name: "file", content: "nuovo"})
	for _, role := range []string{"admin", "operator"} {
		f.jobFails(t, role, "fs.extract", object{"path": "/var/www/site/a.zip", "overwrite": true}, "outside the folder")
	}
	// il link viene sostituito, non seguito
	f.succeeds(t, "admin", "fs.extract", object{"path": "/var/www/site/b.zip", "overwrite": true})
	f.content(t, "var/www/site/file", "nuovo")
	f.content(t, "etc/secret", "top secret")
}

func TestExtractFormats(t *testing.T) {
	t.Parallel()
	samples, err := filepath.Glob("testdata/sample.*")
	must(t, err)
	if len(samples) < 7 {
		t.Fatalf("missing samples: %v", samples)
	}
	for _, sample := range samples {
		t.Run(filepath.Base(sample), func(t *testing.T) {
			t.Parallel()
			f := startFiles(t)
			content, err := os.ReadFile(sample)
			must(t, err)
			archive := filepath.Join(f.root, "var/www/site", filepath.Base(sample))
			must(t, os.WriteFile(archive, content, 0o644))
			payload := object{"path": "/var/www/site/" + filepath.Base(sample)}
			f.succeeds(t, "operator", "fs.extract", payload)
			f.content(t, "var/www/site/dir/ciao.txt", strings.Repeat("ciao mondo\n", 200))
			f.content(t, "var/www/site/vuoto.txt", "")
			f.content(t, "var/www/site/run.sh", "x")
			if job := f.succeeds(t, "operator", "fs.extract", payload); job["conflictCount"] != 3.0 {
				t.Errorf("conflicts not found: %v", job)
			}

			// un file tronco non deve far cadere l'agent né lasciare resti
			must(t, os.WriteFile(archive, content[:len(content)/2], 0o644))
			f.job(t, "operator", "fs.extract", object{"path": payload["path"], "overwrite": true})
			f.leftovers(t)
		})
	}
}

func TestExtractSingleFile(t *testing.T) {
	t.Parallel()
	f := startFiles(t)
	var out bytes.Buffer
	w := gzip.NewWriter(&out)
	_, err := w.Write([]byte("SELECT 1;"))
	must(t, err)
	must(t, w.Close())
	must(t, os.WriteFile(filepath.Join(f.root, "var/www/site/dump.sql.gz"), out.Bytes(), 0o644))
	f.succeeds(t, "operator", "fs.extract", object{"path": "/var/www/site/dump.sql.gz"})
	f.content(t, "var/www/site/dump.sql", "SELECT 1;")
}

func TestCompress(t *testing.T) {
	t.Parallel()
	f := startFiles(t)
	must(t, os.MkdirAll(filepath.Join(f.root, "var/www/copy"), 0o755))
	big := strings.Repeat("0123456789", 100_000)
	must(t, os.WriteFile(filepath.Join(f.root, "var/www/site/sub/caffè.txt"), []byte(big), 0o644))
	must(t, os.Mkdir(filepath.Join(f.root, "var/www/site/vuota"), 0o755))
	for _, format := range []string{"zip", "tar.gz"} {
		name := "backup." + format
		payload := object{"path": "/var/www/site", "names": []any{"index.html", "sub", "vuota"}, "name": name, "format": format}
		f.succeeds(t, "operator", "fs.compress", payload)
		f.fails(t, "operator", "fs.compress", payload, "already exists")
		must(t, os.Rename(filepath.Join(f.root, "var/www/site", name), filepath.Join(f.root, "var/www/copy", name)))
		f.succeeds(t, "operator", "fs.extract", object{"path": "/var/www/copy/" + name, "overwrite": true})
		f.content(t, "var/www/copy/index.html", "<h1>ciao</h1>")
		f.content(t, "var/www/copy/sub/a.txt", "a")
		f.content(t, "var/www/copy/sub/caffè.txt", big)
		if got := names(f.ok(t, "viewer", "fs.list", object{"path": "/var/www/copy"})); got != "sub,vuota,"+name+",index.html" {
			t.Errorf("unexpected entries: %s", got)
		}
		f.succeeds(t, "operator", "fs.delete", object{"path": "/var/www/copy/sub", "recursive": true})
		f.missing(t, "var/www/copy/sub")
		must(t, os.Remove(filepath.Join(f.root, "var/www/copy", name)))
	}
	payload := func(directory string, entries ...any) object {
		return object{"path": directory, "names": entries, "name": "x.zip", "format": "zip"}
	}
	f.fails(t, "viewer", "fs.compress", payload("/var/www/site", "sub"), "requires the operator role")
	f.fails(t, "operator", "fs.compress", payload("/etc", "secret"), "outside the folder")
	f.fails(t, "operator", "fs.compress", payload("/var/www/site", "manca"), "not found")
	f.fails(t, "admin", "fs.compress", payload("/var/www/site", "../../../etc"), "invalid entry name")
	f.leftovers(t)
}

// Di un symlink nell'archivio finisce il link, mai il file a cui punta.
func TestCompressKeepsSymlinks(t *testing.T) {
	t.Parallel()
	f := startFiles(t)
	f.symlink(t, filepath.Join(f.root, "etc/secret"), "var/www/site/file")
	f.symlink(t, filepath.Join(f.root, "etc"), "var/www/site/conf")
	f.succeeds(t, "operator", "fs.compress", object{"path": "/var/www/site", "names": []any{"file", "conf"}, "name": "x.zip", "format": "zip"})
	archive, err := zip.OpenReader(filepath.Join(f.root, "var/www/site/x.zip"))
	must(t, err)
	defer archive.Close()
	if len(archive.File) != 2 {
		t.Errorf("unexpected entries: %d", len(archive.File))
	}
	for _, entry := range archive.File {
		if entry.Mode()&fs.ModeSymlink == 0 {
			t.Errorf("%s: unexpected mode %v", entry.Name, entry.Mode())
		}
	}
}

func TestDeleteTree(t *testing.T) {
	t.Parallel()
	sites := t.TempDir()
	must(t, os.Mkdir(filepath.Join(sites, "site"), 0o755))
	home := t.TempDir()
	f := startFiles(t, "NYRA_SITES_ROOT="+sites, "NYRA_HOME="+home)
	const admin = "admin"
	f.fails(t, admin, "fs.delete", object{"path": "/var/www/site/sub"}, "not empty")
	if result := f.ok(t, admin, "fs.delete", object{"path": "/var/www/site/index.html"}).(object); result["jobId"] != nil {
		t.Errorf("unexpected job: %v", result)
	}
	f.fails(t, "viewer", "fs.delete", object{"path": "/var/www/site/sub", "recursive": true}, "requires the operator role")
	f.fails(t, "operator", "fs.delete", object{"path": "/etc", "recursive": true}, "outside the folder")
	for _, protected := range []string{"/etc", "/var", "/var/www"} {
		f.fails(t, admin, "fs.delete", object{"path": protected, "recursive": true}, "cartella di sistema")
	}
	f.fails(t, admin, "fs.delete", object{"path": "/", "recursive": true}, "root")
	f.fails(t, admin, "fs.delete", object{"path": "/manca", "recursive": true}, "not found")
	for _, role := range []string{admin, "operator"} {
		f.fails(t, role, "fs.delete", object{"path": "/var/www/site", "recursive": true}, "cartella di un sito")
	}
	f.succeeds(t, "operator", "fs.delete", object{"path": "/var/www/site/sub", "recursive": true})
	f.missing(t, "var/www/site/sub")
	f.succeeds(t, admin, "fs.delete", object{"path": "/var/log", "recursive": true})
	f.missing(t, "var/log")
	f.content(t, "etc/secret", "top secret")
}

// Eliminare una cartella non tocca ciò a cui puntano i suoi symlink.
func TestDeleteTreeKeepsSymlinkTargets(t *testing.T) {
	t.Parallel()
	f := startFiles(t)
	f.symlink(t, filepath.Join(f.root, "etc"), "var/www/site/sub/conf")
	f.symlink(t, filepath.Join(f.root, "etc"), "var/www/site/link")
	for _, name := range []string{"sub", "link"} {
		f.succeeds(t, "admin", "fs.delete", object{"path": "/var/www/site/" + name, "recursive": true})
		f.missing(t, "var/www/site/"+name)
	}
	f.content(t, "etc/secret", "top secret")
}
