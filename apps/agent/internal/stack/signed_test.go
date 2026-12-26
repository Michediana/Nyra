package stack

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestSignedFiles: si installano solo i pacchetti richiesti, integri e firmati
// con la chiave dell'app.
func TestSignedFiles(t *testing.T) {
	for _, tool := range []string{"gpg", "gpgv", "dpkg-deb"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip("needs " + tool)
		}
	}
	site := t.TempDir()
	home, err := os.MkdirTemp("", "gpg") // il socket di gpg-agent vuole un percorso corto
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	run := func(name string, args ...string) []byte {
		t.Helper()
		cmd := exec.Command(name, args...)
		cmd.Env = append(os.Environ(), "GNUPGHOME="+home)
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%s %v: %v", name, args, err)
		}
		return out
	}
	t.Cleanup(func() { run("gpgconf", "--kill", "gpg-agent") })
	for _, name := range []string{"vendor", "other"} {
		run("gpg", "--batch", "--passphrase", "", "--quick-generate-key", name+"@example.com", "rsa2048", "sign", "never")
	}
	sign := func(key, file string) {
		run("gpg", "--batch", "--yes", "-u", key+"@example.com", "--armor", "--detach-sign", filepath.Join(site, file))
	}
	build := func(version, file string) {
		t.Helper()
		root := t.TempDir()
		control := "Package: app\nVersion: " + version + "\nArchitecture: amd64\nMaintainer: x <x@example.com>\nDescription: x\n"
		if err := os.Chmod(root, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(filepath.Join(root, "DEBIAN"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "DEBIAN/control"), []byte(control), 0o644); err != nil {
			t.Fatal(err)
		}
		run("dpkg-deb", "-b", root, filepath.Join(site, file))
	}
	build("2.0-1", "app_2.0-1_amd64.deb")
	sign("vendor", "app_2.0-1_amd64.deb")
	build("3.0-1", "app_3.0-1_amd64.deb")
	sign("other", "app_3.0-1_amd64.deb")
	build("1.0-1", "app_4.0-1_amd64.deb") // autentico, ma non è quello che dice il nome
	sign("vendor", "app_4.0-1_amd64.deb")
	build("5.0-1", "app_5.0-1_amd64.deb")
	sign("vendor", "app_5.0-1_amd64.deb")
	tampered, err := os.OpenFile(filepath.Join(site, "app_5.0-1_amd64.deb"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	tampered.WriteString("x")
	tampered.Close()
	build("6.0-1", "app_6.0-1_amd64.deb") // senza firma

	// un archivio vale solo se il suo SHA-256 è nell'elenco firmato
	write := func(file, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(site, file), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	const sum = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" // di "abc"
	write("app-1.0.tar.gz", "abc")
	write("app-2.0.tar.gz", "altered")
	write("app-3.0.tar.gz", "abc")
	write("good", sum+"  app-1.0.tar.gz\n"+sum+"  app-2.0.tar.gz\n")
	write("forged", sum+"  app-1.0.tar.gz\n")
	run("gpg", "--batch", "-u", "vendor@example.com", "--detach-sign", filepath.Join(site, "good"))
	run("gpg", "--batch", "-u", "other@example.com", "--detach-sign", filepath.Join(site, "forged"))

	server := httptest.NewServer(http.FileServer(http.Dir(site)))
	defer server.Close()
	key := run("gpg", "--armor", "--export", "vendor@example.com")
	check := func(name, want string, err error, found []string, log string) {
		t.Helper()
		if want == "" {
			if err != nil || len(found) != 1 {
				t.Errorf("%s should be accepted: %v %v\n%s", name, err, found, log)
			}
		} else if err == nil || !strings.Contains(err.Error(), want) || len(found) != 0 {
			t.Errorf("%s should fail with %q: %v %v\n%s", name, want, err, found, log)
		}
	}
	for version, want := range map[string]string{
		"2.0-1": "", "3.0-1": "firma non valida", "4.0-1": "diverso da quello richiesto",
		"5.0-1": "firma non valida", "6.0-1": "HTTP 404",
	} {
		dir := t.TempDir()
		debs := filepath.Join(dir, "debs")
		if err := os.Mkdir(debs, 0o700); err != nil {
			t.Fatal(err)
		}
		from := source{key: key, files: []string{server.URL + "/app_" + version + "_amd64.deb"}}
		log := ""
		err := signedFiles(&recipe{Name: "App"}, version, from, dir, debs).Run(func(line string) { log += line + "\n" })
		found, _ := filepath.Glob(filepath.Join(debs, "*"))
		check(version, want, err, found, log)
	}
	for _, item := range [][3]string{
		{"good", "app-1.0", ""}, {"good", "app-2.0", "non corrisponde"}, {"good", "app-3.0", "non corrisponde"},
		{"forged", "app-1.0", "firma non valida"}, {"missing", "app-1.0", "HTTP 404"},
	} {
		dir := t.TempDir()
		debs := filepath.Join(dir, "debs")
		if err := os.Mkdir(debs, 0o700); err != nil {
			t.Fatal(err)
		}
		from := source{key: key, files: []string{server.URL + "/" + item[1] + ".tar.gz"}, sums: server.URL + "/" + item[0]}
		log := ""
		err := signedFiles(&recipe{Name: "App"}, "1", from, dir, debs).Run(func(line string) { log += line + "\n" })
		found, _ := filepath.Glob(filepath.Join(debs, "*"))
		check(item[0]+"/"+item[1], item[2], err, found, log)
	}
}
