package contract

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// filesystem avvia un agent che vede solo una cartella temporanea:
//
//	/etc/secret                  fuori dalla cartella dei siti
//	/var/www/site/index.html     dentro
type filesystem struct {
	harness
	root string
}

func startFiles(t *testing.T, extraEnv ...string) filesystem {
	t.Helper()
	root := t.TempDir()
	for name, content := range map[string]string{
		"etc/secret":              "top secret",
		"var/www/site/index.html": "<h1>ciao</h1>",
		"var/www/site/sub/a.txt":  "a",
		"var/log/syslog":          "log",
	} {
		file := filepath.Join(root, name)
		must(t, os.MkdirAll(filepath.Dir(file), 0o755))
		must(t, os.WriteFile(file, []byte(content), 0o644))
	}
	env := append([]string{"NYRA_FS_ROOT=" + root, "NYRA_WWW_ROOT=" + filepath.Join(root, "var", "www"),
		"NYRA_HOME=" + t.TempDir()}, extraEnv...)
	return filesystem{start(t, env...), root}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func (f filesystem) call(t *testing.T, role, opType string, payload object) object {
	t.Helper()
	conn := f.connect(t)
	message := request("1", opType, payload)
	message["identity"].(object)["role"] = role
	content, binary := "", opType == "fs.upload"
	if binary {
		content = payload["content"].(string)
		delete(payload, "content")
	}
	send(t, conn, message)
	if binary {
		if _, err := conn.Write(frame([]byte(content))); err != nil {
			t.Fatal(err)
		}
	}
	return receive(t, conn)
}

func (f filesystem) ok(t *testing.T, role, opType string, payload object) any {
	t.Helper()
	got := f.call(t, role, opType, payload)
	if got["ok"] != true {
		t.Fatalf("%s %v as %s: %v", opType, payload, role, got["error"])
	}
	result, present := got["result"]
	if !present {
		t.Fatalf("%s: result is missing", opType)
	}
	return result
}

func (f filesystem) fails(t *testing.T, role, opType string, payload object, want string) {
	t.Helper()
	got := f.call(t, role, opType, payload)
	message, _ := got["error"].(string)
	if got["ok"] != false || !strings.Contains(message, want) {
		t.Errorf("%s %v as %s: want error %q, got %v", opType, payload, role, want, got)
	}
	if strings.Contains(message, f.root) {
		t.Errorf("error reveals the real path: %s", message)
	}
}

func (f filesystem) content(t *testing.T, name, want string) {
	t.Helper()
	got, err := os.ReadFile(filepath.Join(f.root, name))
	must(t, err)
	if string(got) != want {
		t.Errorf("%s: want %q, got %q", name, want, got)
	}
}

func (f filesystem) symlink(t *testing.T, target, name string) {
	t.Helper()
	if err := os.Symlink(target, filepath.Join(f.root, name)); err != nil {
		t.Skipf("cannot create symlinks here: %v", err)
	}
}

// waitJob attende la fine di un job, controllandolo come fa il pannello.
func (f filesystem) waitJob(t *testing.T, opType string, id any) object {
	t.Helper()
	for deadline := time.Now().Add(2 * time.Minute); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if job := f.ok(t, "viewer", opType, object{"jobId": id}).(object); job["state"] != "running" {
			return job
		}
	}
	t.Fatal("the job never finished")
	return nil
}

func toJSON(value any) string {
	out, _ := json.Marshal(value)
	return string(out)
}

func names(result any) string {
	var out []string
	for _, item := range result.(object)["entries"].([]any) {
		out = append(out, item.(object)["name"].(string))
	}
	return strings.Join(out, ",")
}

func b64(text string) string { return base64.StdEncoding.EncodeToString([]byte(text)) }

func TestFilesAsAdmin(t *testing.T) {
	t.Parallel()
	f := startFiles(t)
	const admin = "admin"

	must(t, os.WriteFile(filepath.Join(f.root, "var/www/site/B.txt"), nil, 0o644))
	result := f.ok(t, admin, "fs.list", object{"path": "/var/www/site"})
	if got := names(result); got != "sub,B.txt,index.html" {
		t.Errorf("unexpected order: %s", got)
	}
	entries := result.(object)["entries"].([]any)
	directory, file := entries[0].(object), entries[2].(object)
	if directory["type"] != "directory" || directory["size"] != nil || file["type"] != "file" || file["size"] != 13.0 {
		t.Errorf("unexpected metadata: %v %v", directory, file)
	}
	if _, err := time.Parse("2006-01-02T15:04:05.000Z", file["modifiedAt"].(string)); err != nil {
		t.Error(err)
	}
	if runtime.GOOS != "windows" && file["permissions"] != "-rw-r--r--" {
		t.Errorf("unexpected permissions: %v", file["permissions"])
	}

	f.ok(t, admin, "fs.mkdir", object{"path": "/", "name": "empty"})
	if got := f.ok(t, admin, "fs.list", object{"path": "/empty"}); names(got) != "" {
		t.Errorf("expected an empty list: %v", got)
	}
	f.fails(t, admin, "fs.mkdir", object{"path": "/", "name": "empty"}, "already exists")
	f.fails(t, admin, "fs.list", object{"path": "/missing"}, "not found")
	f.fails(t, admin, "fs.list", object{"path": "/etc/secret"}, "not a directory")

	f.ok(t, admin, "fs.write", object{"path": "/etc", "name": "new", "contentBase64": b64("a longer text")})
	f.ok(t, admin, "fs.write", object{"path": "/etc", "name": "new", "contentBase64": b64("short")})
	f.content(t, "etc/new", "short")
	f.fails(t, admin, "fs.write", object{"path": "/", "name": "etc", "contentBase64": ""}, "directory with that name")
	read := f.ok(t, admin, "fs.read", object{"path": "/etc/new"}).(object)
	if read["name"] != "new" || read["contentBase64"] != b64("short") {
		t.Errorf("unexpected read: %v", read)
	}
	f.fails(t, admin, "fs.read", object{"path": "/etc"}, "not a regular file")

	f.ok(t, admin, "fs.rename", object{"path": "/etc/new", "newName": "renamed"})
	f.fails(t, admin, "fs.rename", object{"path": "/etc/renamed", "newName": "secret"}, "already exists")
	f.content(t, "etc/secret", "top secret")

	f.ok(t, admin, "fs.copy", object{"source": "/var/www/site", "destinationDir": "/empty"})
	f.content(t, "empty/site/sub/a.txt", "a")
	f.fails(t, admin, "fs.copy", object{"source": "/var/www/site", "destinationDir": "/empty"}, "already exists")
	f.fails(t, admin, "fs.copy", object{"source": "/var", "destinationDir": "/var/www"}, "into itself")
	f.fails(t, admin, "fs.move", object{"source": "/", "destinationDir": "/etc"}, "root")
	f.ok(t, admin, "fs.move", object{"source": "/etc/renamed", "destinationDir": "/empty"})
	f.content(t, "empty/renamed", "short")
	if _, err := os.Stat(filepath.Join(f.root, "etc/renamed")); !os.IsNotExist(err) {
		t.Errorf("the moved file is still there: %v", err)
	}

	f.fails(t, admin, "fs.delete", object{"path": "/empty"}, "not empty")
	f.fails(t, admin, "fs.delete", object{"path": "/"}, "root")
	f.ok(t, admin, "fs.delete", object{"path": "/empty/renamed"})
	f.fails(t, admin, "fs.delete", object{"path": "/empty/renamed"}, "not found")
}

func TestFileSizeLimit(t *testing.T) {
	t.Parallel()
	f := startFiles(t)
	const limit = 5 * 1024 * 1024
	text := strings.Repeat("x", limit)
	f.ok(t, "admin", "fs.write", object{"path": "/etc", "name": "max", "contentBase64": b64(text)})
	read := f.ok(t, "admin", "fs.read", object{"path": "/etc/max"}).(object)
	if read["contentBase64"] != b64(text) {
		t.Error("content differs at the size limit")
	}
	f.fails(t, "admin", "fs.write", object{"path": "/etc", "name": "big", "contentBase64": b64(text + "x")}, "larger than")
	// leggere non ha limiti: un blocco alla volta
	must(t, os.WriteFile(filepath.Join(f.root, "etc/big"), []byte(text+"yz"), 0o644))
	first := f.ok(t, "admin", "fs.read", object{"path": "/etc/big"}).(object)
	rest := f.ok(t, "admin", "fs.read", object{"path": "/etc/big", "offset": limit}).(object)
	if first["contentBase64"] != b64(text) || rest["contentBase64"] != b64("yz") || rest["sizeBytes"] != float64(limit+2) {
		t.Errorf("unexpected blocks: %v", rest)
	}
}

func block(directory, name string, offset, size int, content string, folder ...string) object {
	if folder == nil {
		folder = []string{}
	}
	return object{"path": directory, "folder": folder, "name": name, "uploadId": "abcdefghij0123456789",
		"offset": offset, "sizeBytes": size, "content": content}
}

func TestUpload(t *testing.T) {
	t.Parallel()
	f := startFiles(t)
	const site, partial = "/var/www/site", "var/www/site/x/y/.nyra-upload-abcdefghij0123456789"
	missing := func(name string) {
		t.Helper()
		if _, err := os.Lstat(filepath.Join(f.root, name)); !os.IsNotExist(err) {
			t.Errorf("%s should not exist: %v", name, err)
		}
	}

	send := func(offset int, content string) {
		t.Helper()
		f.ok(t, "operator", "fs.upload", block(site, "a.zip", offset, 9, content, "x", "y"))
	}
	send(0, "abc")
	missing("var/www/site/x/y/a.zip")
	send(3, "def")
	send(3, "def") // risposta persa: il browser rimanda
	send(6, "ghi")
	send(6, "ghi")
	f.content(t, "var/www/site/x/y/a.zip", "abcdefghi")
	missing(partial)
	f.fails(t, "operator", "fs.upload", block(site, "a.zip", 6, 9, "XXX", "x", "y"), "start again")
	f.fails(t, "operator", "fs.upload", block(site, "b", 3, 9, "def"), "start again")
	f.fails(t, "operator", "fs.upload", block(site, "b", 0, 2, "abc"), "larger than declared")

	// finché il nuovo non è completo resta quello vecchio
	must(t, os.Chmod(filepath.Join(f.root, "var/www/site/index.html"), 0o600))
	f.ok(t, "operator", "fs.upload", block(site, "index.html", 0, 4, "nu"))
	f.content(t, "var/www/site/index.html", "<h1>ciao</h1>")
	f.ok(t, "operator", "fs.upload", block(site, "index.html", 2, 4, "ov"))
	f.content(t, "var/www/site/index.html", "nuov")
	if info, err := os.Stat(filepath.Join(f.root, "var/www/site/index.html")); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("the permissions changed: %v %v", info, err)
	}
	f.ok(t, "operator", "fs.upload", block(site, "empty", 0, 0, ""))
	f.content(t, "var/www/site/empty", "")

	folders := block(site, "", 0, 0, "", "only", "folders")
	delete(folders, "name")
	f.ok(t, "operator", "fs.upload", folders)
	if info, err := os.Stat(filepath.Join(f.root, "var/www/site/only/folders")); err != nil || !info.IsDir() {
		t.Errorf("folders: %v", err)
	}

	// annullato e abbandonato
	send(0, "abc")
	cancel := object{"path": site, "folder": []string{"x", "y"}, "uploadId": "abcdefghij0123456789"}
	f.ok(t, "operator", "fs.upload.cancel", cancel)
	f.ok(t, "operator", "fs.upload.cancel", cancel)
	missing(partial)
	old, recent := filepath.Join(f.root, "var/www/site/.nyra-upload-old"), filepath.Join(f.root, "var/www/site/.nyra-upload-new")
	must(t, os.WriteFile(old, nil, 0o644))
	must(t, os.WriteFile(recent, nil, 0o644))
	must(t, os.Chtimes(old, time.Now(), time.Now().Add(-25*time.Hour)))
	f.ok(t, "operator", "fs.upload", block(site, "z", 0, 9, "abc"))
	missing("var/www/site/.nyra-upload-old")
	f.content(t, "var/www/site/.nyra-upload-new", "")

	f.fails(t, "operator", "fs.upload", block(site, "sub", 0, 1, "a"), "directory with that name")
	f.fails(t, "operator", "fs.upload", block(site, "a", 0, 1, "a", "index.html"), "not a directory")
	f.fails(t, "operator", "fs.upload", block("/etc", "a", 0, 1, "a"), "outside")
	f.fails(t, "viewer", "fs.upload", block(site, "a", 0, 1, "a"), "requires the operator role")
	f.fails(t, "admin", "fs.upload", block(site, "a", 0, 1, "a", ".."), "invalid entry name")
	f.fails(t, "admin", "fs.upload", block(site, "../a", 0, 1, "a"), "invalid entry name")
}

func TestUploadDoesNotFollowSymlinks(t *testing.T) {
	t.Parallel()
	f := startFiles(t)
	f.symlink(t, filepath.Join(f.root, "etc/secret"), "var/www/site/link")
	f.symlink(t, filepath.Join(f.root, "etc/secret"), "var/www/site/.nyra-upload-abcdefghij0123456789")
	f.fails(t, "admin", "fs.upload", block("/var/www/site", "link", 0, 1, "a"), "not a regular file")
	f.fails(t, "admin", "fs.upload", block("/var/www/site", "new", 1, 2, "a"), "not a regular file")
	f.content(t, "etc/secret", "top secret")
}

func TestInvalidPathsAreRejected(t *testing.T) {
	t.Parallel()
	f := startFiles(t)
	for _, path := range []string{"", "etc", "/etc/", "//etc", "/etc/../etc", "/./etc", `/etc\secret`, "/etc\x00"} {
		f.fails(t, "admin", "fs.list", object{"path": path}, "invalid request")
		f.fails(t, "admin", "fs.copy", object{"source": "/etc/secret", "destinationDir": path}, "invalid request")
	}
	for _, name := range []string{"", ".", "..", "a/b", `a\b`, "a\x00"} {
		f.fails(t, "admin", "fs.mkdir", object{"path": "/", "name": name}, "invalid request")
		f.fails(t, "admin", "fs.rename", object{"path": "/etc", "newName": name}, "invalid request")
	}
}

func TestAdminFollowsSymlinks(t *testing.T) {
	t.Parallel()
	f := startFiles(t)
	f.symlink(t, filepath.Join(f.root, "etc"), "var/www/link")
	if got := names(f.ok(t, "admin", "fs.list", object{"path": "/var/www/link"})); got != "secret" {
		t.Errorf("unexpected entries: %s", got)
	}
}

func TestRestrictedRolesInsideSitesFolder(t *testing.T) {
	t.Parallel()
	f := startFiles(t)
	const role = "operator"

	// da "/" si arriva alla cartella dei siti senza vedere altro
	for path, want := range map[string]string{"/": "var", "/var": "www", "/var/www": "site"} {
		if got := names(f.ok(t, "viewer", "fs.list", object{"path": path})); got != want {
			t.Errorf("%s: want %q, got %q", path, want, got)
		}
	}
	f.ok(t, role, "fs.write", object{"path": "/var/www/site", "name": "n", "contentBase64": b64("n")})
	f.ok(t, role, "fs.read", object{"path": "/var/www/site/n"})
	f.ok(t, role, "fs.mkdir", object{"path": "/var/www", "name": "other"})
	f.ok(t, role, "fs.rename", object{"path": "/var/www/site/n", "newName": "m"})
	f.ok(t, role, "fs.copy", object{"source": "/var/www/site", "destinationDir": "/var/www/other"})
	f.content(t, "var/www/other/site/sub/a.txt", "a")
	f.ok(t, role, "fs.move", object{"source": "/var/www/site/m", "destinationDir": "/var/www"})
	f.ok(t, role, "fs.delete", object{"path": "/var/www/m"})
}

func TestRestrictedRolesCannotLeaveSitesFolder(t *testing.T) {
	t.Parallel()
	f := startFiles(t)
	must(t, os.MkdirAll(filepath.Join(f.root, "var/www-private"), 0o755))
	const outside = "outside the folder"
	for _, role := range []string{"viewer", "operator"} {
		f.fails(t, role, "fs.list", object{"path": "/etc"}, outside)
		f.fails(t, role, "fs.list", object{"path": "/var/www-private"}, outside)
		f.fails(t, role, "fs.read", object{"path": "/etc/secret"}, outside)
		f.fails(t, role, "fs.list", object{"path": "/@volumes"}, "only admins")
		f.fails(t, role, "fs.list", object{"path": "/@volumes/db"}, "only admins")
		f.fails(t, role, "fs.read", object{"path": "/@volumes/db/x"}, "only admins")
	}
	f.checkOperatorBlocked(t, "/etc", outside)
	f.fails(t, "operator", "fs.write", object{"path": "/@volumes/db", "name": "x", "contentBase64": ""}, "only admins")
	f.fails(t, "operator", "fs.delete", object{"path": "/var/www"}, "root")
	f.fails(t, "operator", "fs.rename", object{"path": "/var/www", "newName": "x"}, "root")
	f.fails(t, "operator", "fs.move", object{"source": "/var/www", "destinationDir": "/var/www/site"}, "root")
	f.fails(t, "operator", "fs.write", object{"path": "/var", "name": "x", "contentBase64": ""}, outside)
}

// checkOperatorBlocked prova ogni operazione su una cartella che porta a /etc.
func (f filesystem) checkOperatorBlocked(t *testing.T, directory, want string) {
	t.Helper()
	secret := directory + "/secret"
	const role = "operator"
	f.fails(t, role, "fs.write", object{"path": directory, "name": "x", "contentBase64": ""}, want)
	f.fails(t, role, "fs.write", object{"path": directory, "name": "secret", "contentBase64": ""}, want)
	f.fails(t, role, "fs.mkdir", object{"path": directory, "name": "d"}, want)
	f.fails(t, role, "fs.rename", object{"path": secret, "newName": "y"}, want)
	f.fails(t, role, "fs.delete", object{"path": secret}, want)
	f.fails(t, role, "fs.copy", object{"source": secret, "destinationDir": "/var/www"}, want)
	f.fails(t, role, "fs.move", object{"source": secret, "destinationDir": "/var/www"}, want)
	f.fails(t, role, "fs.copy", object{"source": "/var/www/site/index.html", "destinationDir": directory}, want)
	f.fails(t, role, "fs.move", object{"source": "/var/www/site/index.html", "destinationDir": directory}, want)
	f.content(t, "etc/secret", "top secret")
	f.content(t, "var/www/site/index.html", "<h1>ciao</h1>")
	if items, err := os.ReadDir(filepath.Join(f.root, "etc")); err != nil || len(items) != 1 {
		t.Errorf("/etc was modified: %v %v", items, err)
	}
}

func TestRestrictedRolesCannotEscapeThroughSymlinks(t *testing.T) {
	t.Parallel()
	f := startFiles(t)
	f.symlink(t, filepath.Join(f.root, "etc"), "var/www/absolute")
	f.symlink(t, "../../etc", "var/www/relative")
	f.symlink(t, filepath.Join(f.root, "etc/secret"), "var/www/file")
	f.symlink(t, "site", "var/www/inside")
	const outside = "outside the folder"
	for _, link := range []string{"/var/www/absolute", "/var/www/relative"} {
		f.fails(t, "viewer", "fs.list", object{"path": link}, outside)
		f.fails(t, "viewer", "fs.read", object{"path": link + "/secret"}, outside)
		f.checkOperatorBlocked(t, link, outside)
	}
	f.fails(t, "viewer", "fs.read", object{"path": "/var/www/file"}, "not a regular file")
	f.fails(t, "operator", "fs.write", object{"path": "/var/www", "name": "file", "contentBase64": ""}, outside)
	f.content(t, "etc/secret", "top secret")

	// copiare un link ne crea un altro, non il file a cui punta
	f.ok(t, "operator", "fs.copy", object{"source": "/var/www/file", "destinationDir": "/var/www/site"})
	f.fails(t, "operator", "fs.read", object{"path": "/var/www/site/file"}, "not a regular file")
	// un link che resta nella cartella funziona, e si può cancellare senza toccare il bersaglio
	f.ok(t, "viewer", "fs.read", object{"path": "/var/www/inside/index.html"})
	f.ok(t, "operator", "fs.delete", object{"path": "/var/www/inside"})
	f.content(t, "var/www/site/index.html", "<h1>ciao</h1>")
}

func TestCopyIntoItselfThroughSymlink(t *testing.T) {
	t.Parallel()
	f := startFiles(t)
	f.symlink(t, filepath.Join("site", "sub"), "var/www/shortcut")
	f.fails(t, "admin", "fs.copy", object{"source": "/var/www/site", "destinationDir": "/var/www/shortcut"}, "into itself")
	if _, err := os.Stat(filepath.Join(f.root, "var/www/site/sub/site")); !os.IsNotExist(err) {
		t.Errorf("partial copy left behind: %v", err)
	}
	f.content(t, "var/www/site/sub/a.txt", "a")
}
