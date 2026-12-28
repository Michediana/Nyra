package sites

import (
	"os"
	"path/filepath"
	"testing"
)

// Togliere la configurazione di sshd mentre resta un account lo farebbe entrare
// fuori dalla gabbia.
func TestSSHDConfUsed(t *testing.T) {
	t.Setenv("NYRA_HOME", t.TempDir())
	expect := func(want bool) {
		t.Helper()
		if used, err := sshdConfUsed(); err != nil || used != want {
			t.Errorf("used = %v %v, want %v", used, err, want)
		}
	}
	write := func(name string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	expect(false)
	write(filepath.Join(filepath.Dir(sftpDir("x")), "sftp.sh"))
	expect(false)
	password := sftpAccount{Username: "mario"}
	if err := password.writeKeys(); err != nil {
		t.Fatal(err)
	}
	expect(true)
	if err := os.RemoveAll(sftpDir("mario")); err != nil {
		t.Fatal(err)
	}
	expect(false)
	write(sshKeysFile("site-x"))
	expect(true)
}

func TestCheckSFTPName(t *testing.T) {
	for _, name := range []string{"site-x", "nyra-sftp", "systemd-x", "www-data", "mysql", "root"} {
		if checkSFTPName(name) == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if err := checkSFTPName("mario-foto"); err != nil {
		t.Error(err)
	}
}

func TestSFTPFolder(t *testing.T) {
	root := t.TempDir()
	r := &record{}
	r.Root = root
	if err := os.MkdirAll(filepath.Join(root, "public", "img"), 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(root, "file"), nil, 0o644)
	for folder, ok := range map[string]bool{"": true, "public": true, "public/img": true, "manca": false, "file": false} {
		if _, err := r.sftpFolder(folder); (err == nil) != ok {
			t.Errorf("%q: %v", folder, err)
		}
	}
	if os.Symlink(filepath.Join(root, "public"), filepath.Join(root, "link")) == nil {
		if _, err := r.sftpFolder("link"); err == nil {
			t.Error("a symlink was accepted")
		}
	}
}
