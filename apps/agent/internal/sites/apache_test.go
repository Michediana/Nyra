package sites

import (
	"strings"
	"testing"
)

// TestApachePort: la porta dell'Apache di un sito è sua, e cambiando altro resta.
func TestApachePort(t *testing.T) {
	t.Setenv("NYRA_HOME", t.TempDir())
	previous := apachePerSite
	t.Cleanup(func() { apachePerSite = previous })
	apachePerSite = func() bool { return true }
	r := &record{Domain: "a.test", Kind: "static", Engine: "apache", SSL: &sslSettings{Mode: "none"}}
	if err := r.assignPort(nil); err != nil || r.ApachePort == nil {
		t.Fatalf("no port: %v", err)
	}
	next := &record{Domain: "a.test", Kind: "static", Engine: "apache", SSL: &sslSettings{Mode: "none"}}
	if err := next.assignPort(r); err != nil || next.ApachePort == nil || *next.ApachePort != *r.ApachePort {
		t.Errorf("the port changed: %v", err)
	}
	host, err := r.apacheHost(*r.ApachePort, "", "syslog:daemon")
	if err != nil || strings.Contains(host, "AssignUserID") || !strings.Contains(host, "ErrorLog syslog:daemon") {
		t.Errorf("unexpected host: %s %v", host, err)
	}
	apachePerSite = func() bool { return false }
	shared := &record{Domain: "b.test", Kind: "static", Engine: "apache", SSL: &sslSettings{Mode: "none"}}
	if err := shared.assignPort(nil); err != nil || shared.ApachePort != nil || shared.usesService("apache") {
		t.Errorf("a shared Apache needs no port: %v", err)
	}
}
