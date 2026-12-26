//go:build !windows

package contract

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// startEngines avvia un agent con nginx, Apache, OpenLiteSpeed e PHP 8.3 finti
// sotto NYRA_HOME. Un test di configurazione fallisce se esiste "broken-<app>",
// il reload se esiste "stopped".
func startEngines(t *testing.T) webserver {
	t.Helper()
	if runtime.GOOS != "linux" || os.Getuid() != 0 {
		t.Skip("creates a system user for every site: needs root on Linux")
	}
	dir := t.TempDir()
	script := func(name, body string) {
		path := filepath.Join(dir, name)
		must(t, os.MkdirAll(filepath.Dir(path), 0o755))
		must(t, os.WriteFile(path, []byte("#!/bin/bash\nROOT="+dir+"\n"+body), 0o755))
	}
	installed := func(path, record string) {
		must(t, os.MkdirAll(filepath.Join(dir, "etc", path), 0o755))
		must(t, os.WriteFile(filepath.Join(dir, "etc", path, "instance.json"), []byte(record), 0o644))
		must(t, os.MkdirAll(filepath.Join(dir, "server", path, "current"), 0o755))
	}
	installed("nginx", `{"version":"1.30.9","port":80}`)
	installed("apache", `{"version":"2.4.71","port":8081}`)
	installed("openlitespeed", `{"version":"1.9.6","port":8088}`)
	installed("php/8.3", `{"version":"8.3.38","port":0}`)
	must(t, os.MkdirAll(filepath.Join(dir, "etc/nginx/sites"), 0o755))
	script("server/nginx/current/usr/sbin/nginx", "exit 0\n")
	check := func(app string) string {
		return `[ -e "$ROOT/broken-` + app + `" ] && { echo "bad ` + app + `" >&2; exit 1; }; exit 0` + "\n"
	}
	script("server/apache/current/usr/sbin/apache2", check("apache"))
	script("server/php/8.3/current/usr/sbin/php-fpm8.3", check("php"))
	// OpenLiteSpeed viene verificato con systemd-run
	script("bin/systemd-run", check("openlitespeed"))
	script("bin/systemctl", `[ "$1" = reload ] && echo "$*" >> "$ROOT/systemctl.calls"; [ -e "$ROOT/stopped" ] && { echo "not active" >&2; exit 1; }; exit 0`+"\n")
	return webserver{filesystem{start(t, "NYRA_HOME="+dir, "NYRA_FS_ROOT="+dir, "NYRA_WWW_ROOT="+dir+"/www",
		"NYRA_SITES_ROOT="+dir+"/sites", "NYRA_NGINX_BIN=", "NYRA_NGINX_SITES_DIR=",
		"PATH="+dir+"/bin:"+os.Getenv("PATH")), dir}}
}

func (w webserver) read(t *testing.T, name string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(w.root, name))
	must(t, err)
	return string(content)
}

func TestSiteEngines(t *testing.T) {
	t.Parallel()
	w := startEngines(t)
	list := w.ok(t, "viewer", "site.list", object{}).(object)
	if got := toJSON([]any{list["phpVersions"], list["engines"]}); got != toJSON([]any{[]string{"8.3"}, []string{"apache", "openlitespeed"}}) {
		t.Errorf("unexpected choices: %s", got)
	}

	php := func(engine string, extra object) object {
		payload := object{"domain": "a.test", "kind": "php", "phpVersion": "8.3", "engine": engine, "aliases": []string{"www.a.test"}}
		for key, value := range extra {
			payload[key] = value
		}
		return payload
	}
	w.fails(t, "admin", "site.create", php("apache", object{"phpVersion": "8.4"}), "PHP 8.4 non è installato")
	w.fails(t, "admin", "site.create", php("caddy", nil), "invalid request")
	w.fails(t, "admin", "site.create", php("apache", object{"phpVersion": "8.3;"}), "invalid request")

	w.warning(t, "site.create", php("apache", nil), "")
	user, _ := w.site(t, "a.test")["user"].(string)
	if !strings.HasPrefix(user, "site-a-test-") {
		t.Fatalf("unexpected site user %q", user)
	}
	socket := "/run/nyra-php-8.3/" + user + ".sock"
	if conf := w.read(t, "etc/php/8.3/sites.conf"); !strings.Contains(conf, "["+user+"]\nuser = "+user+"\n") ||
		!strings.Contains(conf, "listen = "+socket+"\n") {
		t.Errorf("unexpected PHP pool:\n%s", conf)
	}
	info, err := os.Stat(filepath.Join(w.root, "www/a.test"))
	must(t, err)
	if info.Mode().Perm() != 0o750 {
		t.Errorf("other sites can enter the document root: %v", info.Mode())
	}
	if conf := w.read(t, "sites/a.test/nginx.conf"); !strings.Contains(conf, "proxy_pass http://127.0.0.1:8081;") ||
		!strings.Contains(conf, "X-Forwarded-For $remote_addr;") || strings.Contains(conf, "fastcgi_pass") {
		t.Errorf("unexpected nginx.conf:\n%s", conf)
	}
	if conf := w.read(t, "etc/apache/sites.conf"); !strings.Contains(conf, "<VirtualHost 127.0.0.1:8081>") ||
		!strings.Contains(conf, "AssignUserID "+user+" "+user+"\n") ||
		!strings.Contains(conf, "ServerName http://a.test:80\n    ServerAlias www.a.test\n") ||
		!strings.Contains(conf, "proxy:unix:"+socket+"|fcgi://localhost") ||
		!strings.Contains(conf, `DocumentRoot "`+w.root+`/www/a.test"`) {
		t.Errorf("unexpected Apache configuration:\n%s", conf)
	}

	// da un server all'altro: il primo non deve più conoscere il sito
	w.warning(t, "site.update", php("openlitespeed", nil), "")
	if conf := w.read(t, "etc/apache/sites.conf"); strings.Contains(conf, "a.test") {
		t.Errorf("Apache still serves the site:\n%s", conf)
	}
	served := w.read(t, "etc/openlitespeed/sites.conf")
	for _, want := range []string{"address uds:/" + socket, "virtualhost a.test {", "add fcgi:" + user + " php",
		"address 127.0.0.1:8088", "map a.test a.test, www.a.test"} {
		if !strings.Contains(served, want) {
			t.Errorf("OpenLiteSpeed lacks %q:\n%s", want, served)
		}
	}
	if calls := w.read(t, "systemctl.calls"); calls !=
		"reload nyra-php@8.3.service\nreload nyra-apache.service\nreload nyra-openlitespeed.service\nreload nyra-apache.service\nreload nyra-openlitespeed.service\n" {
		t.Errorf("unexpected reloads:\n%s", calls)
	}

	// configurazione rifiutata: tutto come prima
	w.flag(t, "broken-openlitespeed", true)
	w.fails(t, "admin", "site.update", php("openlitespeed", object{"aliases": []string{"new.a.test"}}), "bad openlitespeed")
	if got := w.read(t, "etc/openlitespeed/sites.conf"); got != served {
		t.Errorf("not restored:\n%s", got)
	}
	if got := w.site(t, "a.test"); toJSON(got["aliases"]) != `["www.a.test"]` {
		t.Errorf("not restored: %v", got)
	}
	w.flag(t, "broken-openlitespeed", false)

	w.flag(t, "stopped", true)
	w.warning(t, "site.toggle", object{"domain": "a.test", "enabled": false}, "OpenLiteSpeed non ha riletto")
	w.flag(t, "stopped", false)
	if conf := w.read(t, "etc/openlitespeed/sites.conf"); strings.Contains(conf, "a.test") {
		t.Errorf("a disabled site is still served:\n%s", conf)
	}

	// solo nginx, con il PHP di Nyra
	w.warning(t, "site.update", php("nginx", nil), "")
	w.warning(t, "site.toggle", object{"domain": "a.test", "enabled": true}, "")
	if conf := w.read(t, "sites/a.test/nginx.conf"); !strings.Contains(conf, "fastcgi_pass unix:"+socket+";") ||
		!strings.Contains(conf, "include "+w.root+"/server/nginx/current/etc/nginx/fastcgi_params;") {
		t.Errorf("unexpected nginx.conf:\n%s", conf)
	}
	// un proxy non passa mai da un altro web server
	w.warning(t, "site.update", object{"domain": "a.test", "kind": "proxy", "proxyPort": 3000, "engine": "apache"}, "")
	if got := w.site(t, "a.test"); got["engine"] != "nginx" {
		t.Errorf("unexpected engine: %v", got)
	}

	must(t, os.RemoveAll(filepath.Join(w.root, "server/apache")))
	w.fails(t, "admin", "site.update", php("apache", nil), "Apache non è installato")
}
