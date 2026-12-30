package sites

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"nyra/agent/internal/stack"
	"nyra/agent/internal/system"
)

// installed finge un'app installata sotto NYRA_HOME.
func installed(t *testing.T, app, series, version string) *stack.Instance {
	t.Helper()
	for _, dir := range []string{"etc", "server"} {
		if err := os.MkdirAll(filepath.Join(system.Home(), dir, app, series, "current"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(system.Home(), "etc", app, series, "instance.json")
	if err := os.WriteFile(file, []byte(`{"version":"`+version+`","port":6379}`), 0o644); err != nil {
		t.Fatal(err)
	}
	instance, err := stack.Installed(app, series)
	if err != nil || instance == nil {
		t.Fatalf("%s: %v", app, err)
	}
	return instance
}

func TestSessionINI(t *testing.T) {
	t.Setenv("NYRA_HOME", t.TempDir())
	t.Setenv("NYRA_SITES_ROOT", t.TempDir())
	version, series := "8.5", "8.12"
	site := func(domain string) *record {
		r := &record{Domain: domain, Kind: "php", PHPVersion: &version, User: siteUser(domain)}
		r.applyDefaults()
		if err := os.MkdirAll(siteDir(domain), 0o755); err != nil {
			t.Fatal(err)
		}
		return r
	}
	a, b := site("a.test"), site("b.test")
	php := installed(t, "php", version, "8.5.1")
	read := func(r *record) map[string]string {
		t.Helper()
		values, err := r.sessionINI()
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, v := range values {
			out[v.name] = v.value
		}
		return out
	}
	choose := func(store stack.SessionStore) {
		t.Helper()
		if err := php.SetSessionStore(store); err != nil {
			t.Fatal(err)
		}
	}

	if got := read(a); got["session.save_handler"] != "files" || got["session.save_path"] != siteData(a.User)+"/sessions" {
		t.Errorf("disk: %v", got)
	}
	choose(stack.SessionStore{Store: "memory"})
	if got := read(a); got["session.save_handler"] != "files" || got["session.save_path"] != filepath.Join(ramSessions(), a.User) {
		t.Errorf("memory: %v", got)
	}

	choose(stack.SessionStore{Store: "redis", Redis: &series})
	if got := read(a); got["session.save_handler"] != "files" {
		t.Errorf("a missing Redis is used: %v", got)
	}
	installed(t, "redis", series, "8.12.0")
	first, second := read(a), read(b)
	if first["session.save_handler"] != "redis" || !strings.Contains(first["session.save_path"], "prefix=nyra:sessions:"+a.User+":") {
		t.Errorf("redis: %v", first)
	}
	passwordA, _ := a.sessionPassword()
	passwordB, _ := b.sessionPassword()
	if passwordA == passwordB || strings.Contains(second["session.save_path"], passwordA) || !strings.Contains(first["session.save_path"], passwordA) {
		t.Error("sites do not have a password each")
	}
	if !a.keepsSessionsIn(series) || a.keepsSessionsIn("7.4") {
		t.Error("the Redis in use is not recognized")
	}

	// ciò che è scritto a mano vince e non si mescola con Redis
	if err := os.WriteFile(a.customFile("php"), []byte("php_value[session.save_path] = /tmp/mie\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := read(a); len(got) != 1 || got["session.save_handler"] != "files" {
		t.Errorf("custom: %v", got)
	}
}
