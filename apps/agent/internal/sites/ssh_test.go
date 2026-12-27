package sites

import (
	"crypto/x509"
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
