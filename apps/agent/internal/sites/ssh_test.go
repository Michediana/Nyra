package sites

import (
	"crypto/x509"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func TestCleanPublicKey(t *testing.T) {
	public, private, err := newKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.ParsePrivateKey([]byte(private))
	if err != nil || strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey()))) != public {
		t.Fatalf("the generated keys do not match: %v", err)
	}
	for _, text := range []string{public, "  " + public + " io@casa ", `command="id",no-pty ` + public + " x"} {
		if got, err := cleanPublicKey(text); err != nil || got != public {
			t.Errorf("%q: got %q %v", text, got, err)
		}
	}
	for text, want := range map[string]string{
		"":                 "non è valida",
		"ssh-ed25519 AAAA": "non è valida",
		"ssh-ed25519-cert-v01@openssh.com " + strings.Fields(public)[1]: "non è valida",
		private: "chiave privata",
	} {
		if _, err := cleanPublicKey(text); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: unexpected error %v", text, err)
		}
	}
}

func TestRenewDue(t *testing.T) {
	now := time.Now()
	for _, test := range []struct {
		age, days int
		want      bool
	}{{0, 90, false}, {59, 90, false}, {61, 90, true}, {100, 90, true}, {3, 6, false}, {5, 6, true}} {
		start := now.AddDate(0, 0, -test.age)
		certificate := &x509.Certificate{NotBefore: start, NotAfter: start.AddDate(0, 0, test.days)}
		if got := renewDue(certificate, now); got != test.want {
			t.Errorf("%d of %d days: got %v", test.age, test.days, got)
		}
	}
}

// TestSSHDConfig legge la configurazione come farebbe sshd quando entra un utente
// di un sito o un account SFTP: gli errori di un blocco Match si vedono solo così.
func TestSSHDConfig(t *testing.T) {
	config := sshdConfig()
	if strings.Contains(config, "AuthenticationMethods any") {
		t.Error("OpenSSH up to 9.6 rejects \"any\" after another Match block")
	}
	const sshd = "/usr/sbin/sshd"
	if _, err := os.Stat(sshd); err != nil {
		t.Skip("needs sshd")
	}
	dir := t.TempDir()
	key, file := filepath.Join(dir, "key"), filepath.Join(dir, "sshd_config")
	if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", key).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	// per nome invece che per gruppo: gli utenti non devono esistere
	config = strings.NewReplacer("Match Group "+sshGroup+"\n", "Match User site\n", "Match Group "+sftpGroup+"\n", "Match User files\n").Replace(config)
	if err := os.WriteFile(file, []byte("HostKey "+key+"\n"+config), 0o600); err != nil {
		t.Fatal(err)
	}
	for user, want := range map[string][]string{
		"site":  {"authenticationmethods publickey", "passwordauthentication no", "forcecommand none"},
		"files": {"authenticationmethods publickey password", "passwordauthentication yes", "forcecommand internal-sftp -d /www -u 022"},
		"other": {"authenticationmethods any", "chrootdirectory none"},
	} {
		out, err := exec.Command(sshd, "-T", "-f", file, "-C", "user="+user+",host=x,addr=127.0.0.1").CombinedOutput()
		if err != nil {
			t.Errorf("%s: %v: %s", user, err, out)
			continue
		}
		for _, line := range want {
			if !strings.Contains("\n"+string(out), "\n"+line+"\n") {
				t.Errorf("%s: missing %q", user, line)
			}
		}
	}
}
