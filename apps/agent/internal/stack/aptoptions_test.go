package stack

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"nyra/agent/internal/system"
)

// Con l'apt vero: i pacchetti del sistema, anche rimossi lasciando la
// configurazione, non devono finire tra quelli da scaricare.
func TestAptIgnoresSystemPackages(t *testing.T) {
	if _, err := exec.LookPath("apt-cache"); err != nil {
		t.Skip("serve apt")
	}
	write := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	architecture, err := exec.Command("dpkg", "--print-architecture").Output()
	if err != nil {
		t.Fatal(err)
	}
	entry := func(name, version, more string) string {
		return "Package: " + name + "\nVersion: " + version + "\nArchitecture: " + strings.TrimSpace(string(architecture)) +
			"\nMaintainer: Nyra <root@localhost>\nDescription: prova\n" + more + "\n"
	}

	// il sistema: un residuo e un pacchetto installato
	machine := t.TempDir()
	write(machine+"/status", entry("mariadb-client-10.6", "1:10.6.22", "Status: deinstall ok config-files\n")+
		entry("mariadb-client-core", "1:99", "Status: install ok installed\n"))
	write(machine+"/apt.conf", `Dir::State::status "`+machine+`/status";`)
	t.Setenv("APT_CONFIG", machine+"/apt.conf")

	dir, repository := t.TempDir(), t.TempDir()
	write(repository+"/Packages", entry("mariadb-server", "1:11.8.3", "Filename: ./server.deb\nSize: 1\n")+
		entry("mariadb-client-core", "1:11.8.3", "Filename: ./core.deb\nSize: 1\n"))
	write(dir+"/sources.list", "deb [trusted=yes] file:"+repository+" ./\n")
	write(dir+"/status", "")
	for _, folder := range []string{"parts", "lists/partial", "cache/archives/partial"} {
		if err := os.MkdirAll(filepath.Join(dir, folder), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	run := func(binary string, args ...string) string {
		t.Helper()
		stdout, stderr, err := system.Exec(nil, binary, append(aptOptions(dir), args...)...)
		if err != nil {
			t.Fatalf("%s %v: %v\n%s", binary, args, err, stderr)
		}
		return stdout
	}
	run("apt-get", "update")
	names := strings.Fields(run("apt-cache", "pkgnames"))
	slices.Sort(names)
	if got := strings.Join(names, " "); got != "mariadb-client-core mariadb-server" {
		t.Errorf("packages: %s", got)
	}
	// una versione più nuova nel sistema non deve nascondere quella da scaricare
	if got := run("apt-cache", "policy", "mariadb-client-core"); !strings.Contains(got, "Candidate: 1:11.8.3") {
		t.Errorf("candidate: %s", got)
	}
}
