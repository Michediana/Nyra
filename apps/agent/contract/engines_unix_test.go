//go:build !windows

package contract

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// startEngines avvia un agent con nginx, Apache, OpenLiteSpeed, PHP 8.3 e Node.js 24 finti
// sotto NYRA_HOME. Un test di configurazione fallisce se esiste "broken-<app>",
// il reload se esiste "stopped". Lo stato delle app è quello scritto in "state".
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
	must(t, os.WriteFile(filepath.Join(dir, "etc/openlitespeed/httpd_config.conf"), []byte("tuning {\n}\n"), 0o644))
	installed("php/8.3", `{"version":"8.3.38","port":0}`)
	installed("node/24", `{"version":"24.23.0","port":0}`)
	must(t, os.MkdirAll(filepath.Join(dir, "etc/nginx/sites"), 0o755))
	must(t, os.MkdirAll("/etc/systemd/system", 0o755)) // manca nei container senza systemd
	check := func(app string) string {
		return `[ -e "$ROOT/broken-` + app + `" ] && { echo "bad ` + app + `" >&2; exit 1; }; exit 0` + "\n"
	}
	script("server/nginx/current/usr/sbin/nginx", check("nginx"))
	script("server/apache/current/usr/sbin/apache2", check("apache"))
	script("server/php/8.3/current/usr/sbin/php-fpm8.3", check("php"))
	// OpenLiteSpeed viene verificato con systemd-run
	script("bin/systemd-run", check("openlitespeed"))
	script("bin/systemctl", `[ "$1" = is-active ] && { cat "$ROOT/state"; exit 0; }
[[ "$*" = *nyra-site-* ]] && echo "$*" >> "$ROOT/apps.calls"
[ "$1" = reload ] && echo "$*" >> "$ROOT/systemctl.calls"; [ -e "$ROOT/stopped" ] && { echo "not active" >&2; exit 1; }; exit 0`+"\n")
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

func TestNodeSite(t *testing.T) {
	t.Parallel()
	w := startEngines(t)
	must(t, os.WriteFile(filepath.Join(w.root, "state"), []byte("activating\n"), 0o644))
	if got := toJSON(w.ok(t, "viewer", "site.list", object{}).(object)["nodeVersions"]); got != `["24"]` {
		t.Errorf("unexpected Node.js versions: %s", got)
	}
	app := func(extra object) object {
		payload := object{"domain": "app.test", "kind": "node", "nodeVersion": "24", "startCommand": "node server.js"}
		for key, value := range extra {
			payload[key] = value
		}
		return payload
	}
	w.fails(t, "admin", "site.create", app(object{"startCommand": nil}), "obbligatori")
	w.fails(t, "admin", "site.create", app(object{"nodeVersion": nil}), "obbligatori")
	for _, command := range []string{"", " x", "a\nUser=root", "a\rb", "a\x00"} {
		w.fails(t, "admin", "site.create", app(object{"startCommand": command}), "invalid request")
	}
	w.fails(t, "admin", "site.create", app(object{"nodeVersion": "24/.."}), "invalid request")
	w.fails(t, "admin", "site.create", app(object{"nodeVersion": "26"}), "Node.js 26 non è installato")

	// la porta la decide Nyra; un'app che non parte è solo un avviso
	w.warning(t, "site.create", app(object{"proxyPort": 22, "engine": "apache", "startCommand": `X="$HOME" node 100%\`}), "si è fermata subito")
	got := w.site(t, "app.test")
	user, port := got["user"].(string), got["proxyPort"].(float64)
	service := "nyra-" + user + ".service"
	unitFile := "/etc/systemd/system/" + service
	t.Cleanup(func() { os.Remove(unitFile) })
	if port < 20000 || got["engine"] != "nginx" || got["appState"] != "failed" {
		t.Errorf("unexpected site: %v", got)
	}
	unit := func() string {
		content, err := os.ReadFile(unitFile)
		must(t, err)
		return string(content)
	}
	for _, want := range []string{"User=" + user + "\n", "WorkingDirectory=" + w.root + "/www/app.test\n",
		`ExecStart=/bin/sh -c "X=\"$$HOME\" node 100%%\\"` + "\n", fmt.Sprintf("PORT=%.0f HOST=127.0.0.1", port),
		"PATH=" + w.root + "/data/node/24/bin:" + w.root + "/server/node/24/current/bin:"} {
		if !strings.Contains(unit(), want) {
			t.Errorf("the unit lacks %q:\n%s", want, unit())
		}
	}
	if conf := w.read(t, "sites/app.test/nginx.conf"); !strings.Contains(conf, fmt.Sprintf("proxy_pass http://127.0.0.1:%.0f;", port)) ||
		strings.Contains(conf, "disable_symlinks") {
		t.Errorf("unexpected nginx.conf:\n%s", conf)
	}
	if page := w.read(t, "www/app.test/server.js"); !strings.Contains(page, "process.env.PORT") {
		t.Errorf("unexpected placeholder: %s", page)
	}
	calls := func(want string) {
		t.Helper()
		got, _ := os.ReadFile(filepath.Join(w.root, "apps.calls"))
		os.Remove(filepath.Join(w.root, "apps.calls"))
		if string(got) != strings.ReplaceAll(want, "APP", service) {
			t.Errorf("unexpected calls:\n%s\nwant:\n%s", got, want)
		}
	}
	calls("enable APP\nrestart APP\n")

	must(t, os.WriteFile(filepath.Join(w.root, "state"), []byte("active\n"), 0o644))
	listener, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%.0f", port))
	must(t, err)
	defer listener.Close()
	w.warning(t, "site.update", app(nil), "")
	calls("enable APP\nrestart APP\n")
	// ciò che non riguarda l'app non la riavvia, e la porta resta la sua
	w.warning(t, "site.update", app(object{"aliases": []string{"www.app.test"}}), "")
	calls("")
	if got := w.site(t, "app.test"); got["proxyPort"] != port || got["appState"] != "active" {
		t.Errorf("unexpected site: %v", got)
	}
	before := unit()
	w.flag(t, "broken-nginx", true)
	w.fails(t, "admin", "site.update", app(object{"startCommand": "node other.js"}), "bad nginx")
	w.flag(t, "broken-nginx", false)
	calls("")
	if unit() != before {
		t.Error("a rejected change reached the app")
	}

	w.fails(t, "viewer", "site.app.restart", object{"domain": "app.test"}, "")
	if got := w.ok(t, "operator", "site.app.restart", object{"domain": "app.test"}).(object); got["warning"] != nil {
		t.Errorf("unexpected warning: %v", got)
	}
	calls("restart APP\n")

	w.warning(t, "site.toggle", object{"domain": "app.test", "enabled": false}, "")
	calls("disable --now APP\n")
	w.fails(t, "operator", "site.app.restart", object{"domain": "app.test"}, "disabilitato")
	if got := w.site(t, "app.test"); got["appState"] != nil {
		t.Errorf("unexpected state: %v", got)
	}
	w.warning(t, "site.toggle", object{"domain": "app.test", "enabled": true}, "")
	calls("enable APP\nrestart APP\n")
	w.warning(t, "site.update", object{"domain": "app.test", "kind": "static"}, "")
	calls("disable --now APP\n")
	w.fails(t, "operator", "site.app.restart", object{"domain": "app.test"}, "non è un sito Node.js")
	w.fails(t, "viewer", "site.app.logs", object{"domain": "no.test"}, "sito non trovato")

	// anche con nginx rotto l'app di un sito eliminato non resta accesa
	listener.Close()
	must(t, os.WriteFile(filepath.Join(w.root, "state"), []byte("activating\n"), 0o644))
	w.warning(t, "site.update", app(nil), "si è fermata subito")
	w.flag(t, "broken-nginx", true)
	w.warning(t, "site.delete", object{"domain": "app.test"}, "bad nginx")
	if _, err := os.Stat(unitFile); !os.IsNotExist(err) {
		t.Errorf("the service survives its site: %v", err)
	}
}
