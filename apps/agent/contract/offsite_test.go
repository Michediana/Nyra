package contract

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeS3 è un servizio S3 ridotto all'osso.
type fakeS3 struct {
	mu     sync.Mutex
	files  map[string][]byte
	broken bool
	url    string
}

func startS3(t *testing.T) *fakeS3 {
	s := &fakeS3{files: map[string][]byte{}}
	server := httptest.NewServer(s)
	t.Cleanup(server.Close)
	s.url = server.URL
	return s
}

func (s *fakeS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	body, _ := io.ReadAll(r.Body)
	key := strings.TrimPrefix(r.URL.Path, "/secchio/")
	switch {
	case s.broken || !strings.Contains(r.Header.Get("Authorization"), "Credential=chiave/"):
		w.WriteHeader(403)
		io.WriteString(w, "<Error><Code>AccessDenied</Code><Message>vietato</Message></Error>")
	case r.URL.Query().Has("uploads"):
		io.WriteString(w, "<ListMultipartUploadsResult></ListMultipartUploadsResult>")
	case r.URL.Query().Has("list-type"):
		io.WriteString(w, "<ListBucketResult>")
		for name, content := range s.files {
			if strings.HasPrefix(name, r.URL.Query().Get("prefix")) {
				fmt.Fprintf(w, "<Contents><Key>%s</Key><Size>%d</Size></Contents>", name, len(content))
			}
		}
		io.WriteString(w, "</ListBucketResult>")
	case r.Method == "PUT":
		s.files[key] = body
	case r.Method == "DELETE":
		delete(s.files, key)
		w.WriteHeader(204)
	case s.files[key] == nil:
		w.WriteHeader(404)
	default:
		w.Write(s.files[key])
	}
}

func (s *fakeS3) names() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []string{}
	for name := range s.files {
		out = append(out, name)
	}
	slices.Sort(out)
	return strings.Join(out, " ")
}

func (s *fakeS3) set(change func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	change()
}

func (f filesystem) remote(t *testing.T, role string) object {
	t.Helper()
	out, _ := f.ok(t, role, "db.backup.list", object{}).(object)["remote"].(object)
	return out
}

// copyJob attende un job delle copie e restituisce il suo stato finale.
func (f filesystem) copyJob(t *testing.T, started any) object {
	t.Helper()
	id := started.(object)["jobId"]
	if id == nil {
		t.Fatalf("no job started: %v", started)
	}
	return f.waitJob(t, "db.backup.job", id)
}

func (f filesystem) copied(t *testing.T, started any) {
	t.Helper()
	if job := f.copyJob(t, started); job["state"] != "success" {
		t.Fatalf("the copy failed: %v", job)
	}
}

func TestOffsiteSimulated(t *testing.T) {
	t.Parallel()
	home, s3 := t.TempDir(), startS3(t)
	f := filesystem{start(t, "NYRA_PKG_SIMULATE=1", "NYRA_HOME="+home), "\x00"}
	const id = "mariadb@10.11"
	with := func(changes ...any) object {
		out := object{"kind": "s3", "folder": "server1", "keep": 2, "endpoint": s3.url, "region": "eu-1", "bucket": "secchio",
			"accessKey": "chiave", "secretKey": "segreto-s3"}
		for i := 0; i < len(changes); i += 2 {
			if changes[i+1] == nil {
				delete(out, changes[i].(string))
			} else {
				out[changes[i].(string)] = changes[i+1]
			}
		}
		return out
	}

	f.fails(t, "operator", "db.backup.remote.set", with(), "requires the admin role")
	for _, bad := range []object{
		with("folder", "../x"), with("folder", "a/../b"), with("folder", "."), with("folder", "a//b"), with("folder", ""), with("folder", "a\n"),
		with("endpoint", "ftp://x"), with("endpoint", "http://x/percorso"), with("endpoint", "http://u:p@x"), with("bucket", "a/b"),
		with("keep", -1), with("kind", "ftp"), with("secretKey", "segreto\nx"),
		{"kind": "sftp", "folder": "a", "keep": 1, "host": "-oProxyCommand=x", "port": 22, "username": "u", "auth": "key"},
	} {
		f.fails(t, "admin", "db.backup.remote.set", bad, "invalid request")
	}
	if got := f.call(t, "admin", "db.backup.remote.set", with("secretKey", "segreto\nx")); strings.Contains(toJSON(got), "segreto") {
		t.Errorf("the secret is in the error: %v", got)
	}
	f.fails(t, "admin", "db.backup.remote.set", with("secretKey", nil), "chiave segreta")
	f.fails(t, "admin", "db.backup.remote.set", with("accessKey", "altra"), "vietato")
	f.fails(t, "operator", "db.backup.remote.sync", object{}, "non c'è una destinazione")
	if f.remote(t, "admin") != nil {
		t.Error("a destination that does not work should not be saved")
	}

	// all'attivazione si copia ciò che c'è già
	f.succeed(t, "db.backup.create", object{"instanceId": id, "database": "negozio"})
	saved := f.ok(t, "admin", "db.backup.remote.set", with())
	f.copied(t, saved)
	backup := f.backups(t)[0].(object)
	file := filepath.Base(backup["id"].(string))
	if got := s3.names(); backup["remote"] != true || backup["local"] != true || got != "server1/mariadb/10.11/"+file {
		t.Fatalf("unexpected copies: %s %v", got, backup)
	}
	if got := f.remote(t, "viewer"); got["accessKey"] != "" || got["bucket"] != "secchio" || got["lastSuccess"] == nil || got["lastError"] != nil {
		t.Errorf("unexpected settings: %v", got)
	}
	if got := toJSON(f.ok(t, "admin", "db.backup.list", object{})); strings.Contains(got, "segreto") {
		t.Errorf("the secret is visible: %s", got)
	}
	// il segreto resta quello di prima, ma non per un altro indirizzo
	f.copied(t, f.ok(t, "admin", "db.backup.remote.set", with("secretKey", nil, "keep", 1)))
	f.fails(t, "admin", "db.backup.remote.set", with("secretKey", nil, "endpoint", startS3(t).url), "chiave segreta")

	// i pianificati più vecchi si eliminano fuori, i file di altri no
	s3.set(func() {
		for _, name := range []string{"server1/mariadb/10.11/20200101T030000Z_scheduled_negozio.sql.gz", "server1/mariadb/10.11/20200102T030000Z_scheduled_negozio.sql.gz",
			"server1/altro.txt", "server2/mariadb/10.11/20200101T030000Z_scheduled_negozio.sql.gz"} {
			s3.files[name] = []byte("x")
		}
	})
	f.copied(t, f.ok(t, "operator", "db.backup.remote.sync", object{}))
	if got := s3.names(); strings.Contains(got, "server1/mariadb/10.11/20200101") || strings.Count(got, " ") != 3 {
		t.Errorf("unexpected files: %s", got)
	}

	// eliminato qui, resta fuori: si riporta o si ripristina direttamente
	path := filepath.Join(home, "backups", "mariadb", "10.11", file)
	reference := object{"id": backup["id"]}
	f.fails(t, "admin", "db.backup.fetch", reference, "già sul server")
	f.ok(t, "admin", "db.backup.delete", reference)
	f.fails(t, "admin", "db.backup.read", reference, "riportalo")
	f.fails(t, "admin", "db.backup.delete", reference, "solo fuori")
	f.fails(t, "operator", "db.backup.fetch", reference, "requires the admin role")
	f.copied(t, f.ok(t, "admin", "db.backup.fetch", reference))
	f.ok(t, "admin", "db.backup.read", reference)
	f.ok(t, "admin", "db.backup.delete", reference)
	f.succeed(t, "db.backup.restore", object{"id": backup["id"], "instanceId": id})
	if _, err := os.Stat(path); err != nil {
		t.Error(err)
	}
	// una copia rovinata non arriva sul server
	f.ok(t, "admin", "db.backup.delete", reference)
	s3.set(func() {
		content := s3.files["server1/mariadb/10.11/"+file]
		s3.files["server1/mariadb/10.11/"+file] = append([]byte{}, content[:len(content)-6]...)
	})
	if job := f.copyJob(t, f.ok(t, "admin", "db.backup.fetch", reference)); job["state"] != "error" || !strings.Contains(job["error"].(string), "danneggiato") {
		t.Errorf("a damaged copy should be refused: %v", job)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), file+"*")); len(left) != 0 {
		t.Errorf("files left behind: %v", left)
	}
	f.ok(t, "admin", "db.backup.delete", object{"id": backup["id"], "remote": true})
	if strings.Contains(s3.names(), file) || find(object{"b": f.backups(t)}, "b", "id", backup["id"].(string)) != nil {
		t.Error("the backup should be gone")
	}

	// un errore si vede, e la destinazione si può dimenticare
	s3.set(func() { s3.broken = true })
	if job := f.copyJob(t, f.ok(t, "admin", "db.backup.remote.sync", object{})); job["state"] != "error" {
		t.Errorf("unexpected job: %v", job)
	}
	if got := f.remote(t, "viewer"); got["lastError"] == nil || got["lastSuccess"] == nil {
		t.Errorf("the error should be reported: %v", got)
	}
	before := s3.names()
	f.fails(t, "operator", "db.backup.remote.remove", object{}, "requires the admin role")
	f.ok(t, "admin", "db.backup.remote.remove", object{})
	if f.remote(t, "admin") != nil || s3.names() != before {
		t.Error("the copies should stay where they are")
	}
	for _, item := range f.backups(t) {
		if item.(object)["local"] != true || item.(object)["remote"] != false {
			t.Errorf("unexpected backup: %v", item)
		}
	}
	if left, _ := filepath.Glob(filepath.Join(home, "panel", "backup-*")); len(left) != 0 {
		t.Errorf("credentials left behind: %v", left)
	}

	f.fails(t, "operator", "db.backup.remote.key", object{}, "requires the admin role")
	first, second := f.ok(t, "admin", "db.backup.remote.key", object{}), f.ok(t, "admin", "db.backup.remote.key", object{})
	if key := first.(object)["publicKey"].(string); !strings.HasPrefix(key, "ssh-ed25519 ") || key != second.(object)["publicKey"] {
		t.Errorf("unexpected key: %s", key)
	}
}

// Un nuovo server con la stessa destinazione ritrova i backup, e un backup nuovo
// si copia senza che nessuno lo chieda.
func TestOffsiteAutomatic(t *testing.T) {
	t.Parallel()
	s3 := startS3(t)
	const old = "server1/mariadb/10.11/20200101T030000Z_manual_perduto.sql.gz"
	s3.files[old] = []byte("x")
	home := t.TempDir()
	must(t, os.MkdirAll(filepath.Join(home, "panel"), 0o755))
	must(t, os.WriteFile(filepath.Join(home, "panel", "backup-remote.json"), []byte(toJSON(object{"kind": "s3", "folder": "server1", "keep": 0,
		"endpoint": s3.url, "region": "r", "bucket": "secchio", "accessKey": "chiave", "secretKey": "s"})), 0o600))
	f := filesystem{start(t, "NYRA_PKG_SIMULATE=1", "NYRA_HOME="+home), "\x00"}
	for range 200 {
		if len(f.backups(t)) == 1 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if list := f.backups(t); len(list) != 1 || list[0].(object)["database"] != "perduto" || list[0].(object)["local"] != false {
		t.Fatalf("the copy should be listed: %v", list)
	}
	f.succeed(t, "db.backup.create", object{"instanceId": "mariadb@10.11", "database": "negozio"})
	for range 100 {
		if strings.Contains(s3.names(), "_manual_negozio.sql.gz") {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Errorf("the new backup was not copied: %s", s3.names())
}
