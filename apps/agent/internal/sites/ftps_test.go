package sites

import (
	"crypto/tls"
	"regexp"
	"strings"
	"testing"
)

func TestGroupHasMembers(t *testing.T) {
	for content, want := range map[string]bool{
		"":                                    false,
		"nyra-ftps:x:977:\n":                  false,
		"nyra-ftps:x:977:mario\n":             true,
		"a:x:1:nyra-ftps\nnyra-ftps:x:977:\n": false,
		"root:x:0:\nnyra-ftps:x:977:a,b":      true,
	} {
		if got := groupHasMembers(content, ftpsGroup); got != want {
			t.Errorf("%q: %v", content, got)
		}
	}
}

func TestFTPSConf(t *testing.T) {
	conf := ftpsConf("/c.pem", "/k.pem", true)
	for _, line := range []string{"force_local_logins_ssl=YES", "force_local_data_ssl=YES", "anonymous_enable=NO", "chroot_local_user=YES", "passwd_chroot_enable=YES", "pasv_min_port=30000", "pasv_max_port=30099"} {
		if !strings.Contains(conf, "\n"+line+"\n") {
			t.Errorf("missing %s", line)
		}
	}
	for _, line := range strings.Split(strings.TrimSpace(conf), "\n") {
		if !strings.HasPrefix(line, "#") && !regexp.MustCompile(`^[a-z0-9_]+=\S.*$`).MatchString(line) {
			t.Errorf("vsftpd would refuse %q", line)
		}
	}
}

func TestFTPSCertificate(t *testing.T) {
	t.Setenv("NYRA_HOME", t.TempDir())
	if err := ensureFTPSCertificate(); err != nil {
		t.Fatal(err)
	}
	if _, err := tls.LoadX509KeyPair(ftpsFile("cert.pem"), ftpsFile("key.pem")); err != nil {
		t.Fatal(err)
	}
	first := fingerprintOf(ftpsFile("cert.pem"))
	if !regexp.MustCompile(`^([0-9a-f]{2}:){31}[0-9a-f]{2}$`).MatchString(first) {
		t.Errorf("unexpected fingerprint %q", first)
	}
	if err := ensureFTPSCertificate(); err != nil || fingerprintOf(ftpsFile("cert.pem")) != first {
		t.Errorf("the certificate changed: %v", err)
	}
}
