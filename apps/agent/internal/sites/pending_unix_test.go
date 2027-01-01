//go:build unix

package sites

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"nyra/agent/internal/stack"
)

// Al primo avvio un sito con la configurazione sbagliata resta sospeso, gli altri no.
func TestFirstStart(t *testing.T) {
	home := t.TempDir()
	t.Setenv("NYRA_HOME", home)
	t.Setenv("NYRA_SITES_ROOT", home+"/sites")
	t.Setenv("NYRA_NGINX_BIN", "")
	t.Setenv("NYRA_NGINX_SITES_DIR", "")
	server := stack.Nginx()
	binary := server.NginxCommand()[0]
	write := func(path, content string, mode os.FileMode) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
	}
	dir := server.Config("sites")
	// rifiuta le app sulla porta 9 e, se c'è il file, qualunque configurazione
	write(binary, "#!/bin/sh\n[ -e "+home+"/broken ] && exit 1\ngrep -q 127.0.0.1:9\\; "+dir+"/*.conf 2>/dev/null && { echo bad >&2; exit 1; }\nexit 0\n", 0o755)
	port := map[string]int{"a.test": 3000, "b.test": 9, "c.test": 3001}
	start := func() string {
		for domain := range port {
			number := port[domain]
			r := &record{Domain: domain, Kind: "proxy", ProxyPort: &number, Engine: "nginx", User: "x", Root: home + "/www/" + domain}
			r.applyDefaults()
			if err := r.save(); err != nil {
				t.Fatal(err)
			}
			if err := replaceLink(enabledLink(dir, domain), domain); err != nil {
				t.Fatal(err)
			}
		}
		lines := []string{}
		firstStart(server, func(line string) { lines = append(lines, line) })
		return strings.Join(lines, "\n")
	}
	enabled := func() string {
		out := ""
		for _, domain := range []string{"a.test", "b.test", "c.test"} {
			if exists(enabledLink(dir, domain)) {
				out += domain + " "
			}
		}
		return out
	}
	if log := start(); enabled() != "a.test c.test " || !strings.Contains(log, "b.test: resta sospeso") || !strings.Contains(log, "bad") || !strings.Contains(log, "sito pronto: a.test") {
		t.Errorf("enabled %q\n%s", enabled(), log)
	}
	if conf, _ := os.ReadFile(suspendedFile(dir)); !strings.Contains(string(conf), "server_name b.test;") || strings.Contains(string(conf), "a.test") {
		t.Errorf("suspended sites: %s", conf)
	}
	// il problema non è nei siti: non si tocca niente
	write(home+"/broken", "", 0o644)
	if log := start(); enabled() != "a.test b.test c.test " {
		t.Errorf("enabled %q\n%s", enabled(), log)
	}
}
