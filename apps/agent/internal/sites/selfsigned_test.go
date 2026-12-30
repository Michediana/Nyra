package sites

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

func TestSelfSigned(t *testing.T) {
	t.Setenv("NYRA_SITES_ROOT", t.TempDir())
	t.Setenv("NYRA_HOME", t.TempDir())
	r := &record{Domain: "a.test", Aliases: []string{"www.a.test"}, SSL: &sslSettings{Mode: "selfsigned"}}
	now := time.Now()
	downloaded, err := Authority(nil)
	if err != nil {
		t.Fatal(err)
	}
	content, _ := json.Marshal(downloaded)
	var ca struct{ Certificate string }
	json.Unmarshal(content, &ca)
	installed := x509.NewCertPool()
	if !installed.AppendCertsFromPEM([]byte(ca.Certificate)) || strings.Contains(ca.Certificate, "PRIVATE") {
		t.Fatalf("unexpected CA: %s", ca.Certificate)
	}
	serial := func(now time.Time) string {
		t.Helper()
		if err := r.ensureSelfSigned(now); err != nil {
			t.Fatal(err)
		}
		if _, err := tls.LoadX509KeyPair(*r.SSL.CertPath, *r.SSL.KeyPath); err != nil {
			t.Fatal(err)
		}
		certificate, err := r.certificate()
		if err != nil {
			t.Fatal(err)
		}
		for _, domain := range append([]string{r.Domain}, r.Aliases...) {
			// come un dispositivo che ha installato solo la CA scaricata dal pannello
			if _, err := certificate.Verify(x509.VerifyOptions{DNSName: domain, Roots: installed}); err != nil {
				t.Error(err)
			}
		}
		return certificate.SerialNumber.String()
	}

	first := serial(now)
	if serial(now) != first || serial(now.AddDate(0, 0, 790)) != first {
		t.Error("replaced without a reason")
	}
	r.Aliases = nil
	if serial(now) != first {
		t.Error("replaced after removing an alias")
	}
	r.Aliases = []string{"b.test"}
	second := serial(now)
	if second == first {
		t.Error("the new alias is not covered")
	}
	if serial(now.AddDate(0, 0, 800)) == second {
		t.Error("not renewed before it expires")
	}

	// una CA rovinata non si sostituisce di nascosto
	if err := os.WriteFile(authorityFile(), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if r.ensureSelfSigned(now) == nil {
		t.Error("a broken CA was accepted or replaced")
	}

	r.SSL = &sslSettings{Mode: "none"}
	if err := os.RemoveAll(siteDir(r.Domain)); err != nil {
		t.Fatal(err)
	}
	if err := r.ensureSelfSigned(now); err != nil || exists(siteDir(r.Domain)) {
		t.Errorf("created without being asked: %v", err)
	}
}
