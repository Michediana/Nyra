//go:build !windows

package contract

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"
)

// startEngines avvia un agent con nginx, Apache, OpenLiteSpeed, PHP, LSPHP e FrankenPHP 8.3 e Node.js 24 finti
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
	installed("lsphp/8.3", `{"version":"8.3.38","port":0}`)
	must(t, os.WriteFile(filepath.Join(dir, "etc/lsphp/8.3/php.ini"), []byte("memory_limit = 128M\n"), 0o644))
	installed("frankenphp/8.3", `{"version":"8.3.38-1.14.3","port":0}`)
	must(t, os.WriteFile(filepath.Join(dir, "etc/frankenphp/8.3/php.ini"), []byte("memory_limit = 128M\n"), 0o644))
	installed("node/24", `{"version":"24.23.0","port":0}`)
	must(t, os.MkdirAll(filepath.Join(dir, "etc/nginx/sites"), 0o755))
	must(t, os.MkdirAll("/etc/systemd/system", 0o755)) // manca nei container senza systemd
	check := func(app string) string {
		return `[ -e "$ROOT/broken-` + app + `" ] && { echo "bad ` + app + `" >&2; exit 1; }; exit 0` + "\n"
	}
	script("server/nginx/current/usr/sbin/nginx", check("nginx"))
	script("server/apache/current/usr/sbin/apache2", check("apache"))
	script("server/php/8.3/current/usr/sbin/php-fpm8.3", check("php"))
	script("server/lsphp/8.3/current/usr/local/lsws/lsphp83/bin/php", check("lsphp"))
	script("server/frankenphp/8.3/current/usr/bin/php-zts", check("frankenphp"))
	script("server/frankenphp/8.3/current/usr/bin/frankenphp", check("caddy"))
	// OpenLiteSpeed viene verificato con systemd-run
	script("bin/systemd-run", check("openlitespeed"))
	script("bin/systemctl", `[ "$1" = is-active ] && { cat "$ROOT/state"; exit 0; }
[ "$1" = show ] && exit 0
[[ "$*" = *nyra-site-* ]] && echo "$*" >> "$ROOT/apps.calls"
[[ "$*" = *restart\ nyra-frankenphp-* ]] && echo "$1" >> "$ROOT/frankenphp.calls"
[ "$1" = reload ] && echo "$*" >> "$ROOT/systemctl.calls"; [ -e "$ROOT/stopped" ] && { echo "not active" >&2; exit 1; }; exit 0`+"\n")
	return webserver{filesystem{start(t, "NYRA_HOME="+dir, "NYRA_FS_ROOT="+dir, "NYRA_WWW_ROOT="+dir+"/www",
		"NYRA_SITES_ROOT="+dir+"/sites", "NYRA_NGINX_BIN=", "NYRA_NGINX_SITES_DIR=",
		"PATH="+dir+"/bin:"+os.Getenv("PATH")), dir}}
}

// Senza nginx i siti si preparano lo stesso: utenti, PHP e vhost ci sono già.
func TestSitesWithoutNginx(t *testing.T) {
	t.Parallel()
	w := startEngines(t)
	if list := w.ok(t, "viewer", "site.list", object{}).(object); list["nginxPending"] != false {
		t.Errorf("nginx is installed: %v", list["nginxPending"])
	}
	must(t, os.RemoveAll(filepath.Join(w.root, "server/nginx")))
	must(t, os.RemoveAll(filepath.Join(w.root, "etc/nginx")))
	list := w.ok(t, "viewer", "site.list", object{}).(object)
	if list["nginxPending"] != true || list["supported"] != true || list["message"] != nil || toJSON(list["phpVersions"]) != `["8.3"]` {
		t.Fatalf("unexpected list: %s", toJSON(list))
	}
	w.warning(t, "site.create", object{"domain": "a.test", "kind": "php", "phpVersion": "8.3"}, "")
	user, _ := w.site(t, "a.test")["user"].(string)
	if conf := w.read(t, "etc/php/8.3/sites.conf"); user == "" || !strings.Contains(conf, "["+user+"]") {
		t.Errorf("no PHP pool for %q:\n%s", user, conf)
	}
	if conf := w.read(t, "etc/nginx/sites/nyra-a.test.conf"); !strings.Contains(conf, "include "+w.root+"/server/nginx/current/etc/nginx/fastcgi_params;") {
		t.Errorf("unexpected nginx.conf:\n%s", conf)
	}
	w.ok(t, "admin", "site.cache.write", object{"domain": "a.test", "enabled": true})
	w.ok(t, "operator", "site.toggle", object{"domain": "a.test", "enabled": false})
	w.ok(t, "operator", "site.toggle", object{"domain": "a.test", "enabled": true})
	w.fails(t, "admin", "site.ssl.issue", object{"domain": "a.test"}, "nginx non è ancora installato")
	w.warning(t, "site.delete", object{"domain": "a.test"}, "")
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
	if got := toJSON([]any{list["phpVersions"], list["engines"]}); got != toJSON([]any{[]string{"8.3"}, []string{"apache", "openlitespeed", "frankenphp"}}) {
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

	// da un server all'altro: il primo non deve più conoscere il sito, e PHP-FPM
	// nemmeno, perché con OpenLiteSpeed si usa LSPHP
	w.fails(t, "admin", "site.update", php("openlitespeed", object{"phpVersion": "8.4"}), "LSPHP 8.4 non è installato")
	w.warning(t, "site.update", php("openlitespeed", nil), "")
	if conf := w.read(t, "etc/php/8.3/sites.conf"); strings.Contains(conf, user) {
		t.Errorf("PHP-FPM still has the pool:\n%s", conf)
	}
	lsphp := map[string]string{}
	units := "/etc/systemd/system/nyra-lsphp-" + user
	t.Cleanup(func() { os.Remove(units + ".socket"); os.Remove(units + ".service") })
	readLSPHP := func() {
		t.Helper()
		for name, file := range map[string]string{"socket": units + ".socket", "service": units + ".service",
			"ini": w.root + "/etc/lsphp/sites/" + user + "/php.ini"} {
			content, err := os.ReadFile(file)
			must(t, err)
			lsphp[name] = string(content)
		}
	}
	readLSPHP()
	for name, want := range map[string]string{"socket": "SocketUser=" + user + "\nSocketGroup=nyra-www\nSocketMode=0660\n",
		"service": "User=" + user + "\nGroup=" + user + "\nExecStart=" + w.root + "/server/lsphp/8.3/current/usr/local/lsws/lsphp83/bin/lsphp\n",
		"ini":     "memory_limit = 128M\n"} {
		if !strings.Contains(lsphp[name], want) {
			t.Errorf("%s lacks %q:\n%s", name, want, lsphp[name])
		}
	}
	w.ok(t, "admin", "site.config.write", object{"domain": "a.test", "name": "php",
		"content": "php_value[memory_limit] = 512M\nenv[KEY] = 50%\npm.max_children = 3"})
	w.fails(t, "admin", "site.config.write", object{"domain": "a.test", "name": "php", "content": "slowlog = /x"}, "non si può usare con OpenLiteSpeed")
	w.flag(t, "broken-lsphp", true)
	w.fails(t, "admin", "site.config.write", object{"domain": "a.test", "name": "php", "content": "php_value[x] = ("}, "bad lsphp")
	w.flag(t, "broken-lsphp", false)
	readLSPHP()
	if !strings.HasSuffix(lsphp["ini"], "memory_limit = 512M\n") || !strings.Contains(lsphp["service"], "Environment=\"KEY=50%%\"\n") ||
		!strings.Contains(lsphp["service"], "PHP_LSAPI_CHILDREN=3 ") || !strings.Contains(w.read(t, "etc/openlitespeed/sites.conf"), "maxConns 3\n") {
		t.Errorf("the custom directives are not applied:\n%v", lsphp)
	}
	w.ok(t, "admin", "site.config.write", object{"domain": "a.test", "name": "php", "content": ""})
	if conf := w.read(t, "etc/apache/sites.conf"); strings.Contains(conf, "a.test") {
		t.Errorf("Apache still serves the site:\n%s", conf)
	}
	served := w.read(t, "etc/openlitespeed/sites.conf")
	for _, want := range []string{"address uds://run/nyra-lsphp/" + user + ".sock", "virtualhost a.test {", "add lsapi:" + user + " php", "persistConn 0",
		"address 127.0.0.1:8088", "map a.test a.test, www.a.test"} {
		if !strings.Contains(served, want) {
			t.Errorf("OpenLiteSpeed lacks %q:\n%s", want, served)
		}
	}
	if calls := w.read(t, "systemctl.calls"); !strings.HasPrefix(calls,
		"reload nyra-php@8.3.service\nreload nyra-apache.service\nreload nyra-openlitespeed.service\nreload nyra-php@8.3.service\nreload nyra-apache.service\nreload nyra-openlitespeed.service\n") {
		t.Errorf("unexpected reloads:\n%s", calls)
	}

	// la cache: una cartella per sito, tolta quando si spegne
	cached := func(want bool) {
		t.Helper()
		dir := w.root + "/data/openlitespeed/cachedata/" + user
		if got := strings.Contains(w.read(t, "etc/openlitespeed/sites.conf"), "  module cache {\n    ls_enabled 1\n    storagePath "+dir+"\n"); got != want {
			t.Errorf("cache in the configuration: %v, want %v", got, want)
		}
		if _, err := os.Stat(dir); (err == nil) != want {
			t.Errorf("cache folder: %v, want present %v", err, want)
		}
	}
	domain := object{"domain": "a.test"}
	w.fails(t, "operator", "site.cache.clear", domain, "non è attiva")
	w.fails(t, "operator", "site.cache.write", object{"domain": "a.test", "enabled": true}, "requires the admin role")
	w.warning(t, "site.cache.write", object{"domain": "a.test", "enabled": true}, "")
	cached(true)
	page := filepath.Join(w.root, "data/openlitespeed/cachedata", user, "a/b/page")
	must(t, os.MkdirAll(filepath.Dir(page), 0o755))
	must(t, os.WriteFile(page, []byte("12345"), 0o644))
	must(t, os.WriteFile(filepath.Join(w.root, "data/openlitespeed/cachedata", user, ".cacheman.shm"), []byte("index"), 0o644))
	if got := toJSON(w.ok(t, "viewer", "site.cache.read", domain)); got != `{"browser":false,"browserProblem":null,"bytes":5,"enabled":true,"prestashop":false,"problem":null,"rules":{"cookies":[],"enabled":false,"exclude":[],"paths":[]},"rulesProblem":null,"server":"openlitespeed","wordpress":false}` {
		t.Errorf("unexpected cache: %s", got)
	}
	shop := filepath.Join(w.root, "www/a.test/classes")
	must(t, os.Mkdir(shop, 0o755))
	must(t, os.WriteFile(filepath.Join(shop, "PrestaShopCollection.php"), nil, 0o644))
	if got := w.ok(t, "viewer", "site.cache.read", domain).(object); got["prestashop"] != true {
		t.Errorf("PrestaShop is not recognised: %v", got)
	}
	must(t, os.RemoveAll(shop))
	w.ok(t, "operator", "site.cache.clear", domain)
	if _, err := os.Stat(page); !os.IsNotExist(err) {
		t.Errorf("the page is still cached: %v", err)
	}
	cached(true)
	w.warning(t, "site.update", php("openlitespeed", nil), "") // un salvataggio la lascia accesa
	cached(true)
	manual := filepath.Join(w.root, "data/openlitespeed/cachedata/0")
	must(t, os.Mkdir(manual, 0o755))
	w.warning(t, "site.update", php("apache", nil), "")
	cached(false)
	if _, err := os.Stat(manual); err != nil {
		t.Errorf("a folder of someone else was removed: %v", err)
	}
	w.warning(t, "site.update", php("openlitespeed", nil), "")
	cached(true)
	rules := func(extra object) object {
		value := object{"enabled": true, "paths": []object{{"path": "/", "seconds": 60, "query": false}, {"path": "/blog/*", "seconds": 600, "query": true}},
			"exclude": []string{"/blog/admin*"}, "cookies": []string{"tema"}}
		for key, item := range extra {
			value[key] = item
		}
		return object{"domain": "a.test", "rules": value}
	}
	w.fails(t, "operator", "site.cache.rules", rules(nil), "requires the admin role")
	w.fails(t, "admin", "site.cache.rules", rules(object{"cookies": []string{"PHP*"}}), "identifica il visitatore")
	w.fails(t, "admin", "site.cache.rules", rules(object{"paths": []object{}}), "almeno un percorso")
	for _, path := range []string{"blog", "/a b", "/a\nEND_rules", "/a*b", "/a%2F", "/a?b"} {
		w.fails(t, "admin", "site.cache.rules", rules(object{"exclude": []string{path}}), "invalid request")
	}
	w.fails(t, "admin", "site.cache.rules", rules(object{"cookies": []string{"a|b"}}), "invalid request")
	w.warning(t, "site.cache.rules", rules(nil), "")
	for _, want := range []string{"    respCookieCache 0\n", "/cachedata/" + user + "-", "E=Cache-Control:max-age=60,S=2]", "E=Cache-Control:max-age=600,S=1]",
		`!^\S+\s(?:/blog/admin[^?\s]*)(?:\?\S*)?\s [NC]`, "E=Cache-Control:vary=nyra-php]\n    END_rules\n"} {
		if conf := w.read(t, "etc/openlitespeed/sites.conf"); !strings.Contains(conf, want) {
			t.Errorf("the rules lack %q:\n%s", want, conf)
		}
	}
	// con un altro web server la tiene nginx, con le stesse regole
	kept := func(want bool) {
		t.Helper()
		conf := w.read(t, "sites/a.test/nginx.conf")
		for _, text := range []string{"proxy_cache_path " + w.root + "/data/nginx/cachedata/" + user + "-", "    error_page 418 = $nyra_cache_",
			"    location @nyra_cache_60 {\n        proxy_pass http://127.0.0.1:8081;\n", "    location @nyra_cache_600 {\n"} {
			if strings.Contains(conf, text) != want {
				t.Errorf("nginx cache, want %v for %q:\n%s", want, text, conf)
			}
		}
	}
	kept(false)
	w.warning(t, "site.update", php("apache", nil), "")
	cached(false)
	kept(true)
	page = filepath.Join(w.root, "data/nginx/cachedata/site-old-1234/page")
	must(t, os.MkdirAll(filepath.Dir(page), 0o755))
	w.fails(t, "operator", "site.cache.browser", object{"domain": "a.test", "enabled": true}, "requires the admin role")
	w.warning(t, "site.cache.browser", object{"domain": "a.test", "enabled": true}, "")
	if _, err := os.Stat(filepath.Dir(page)); !os.IsNotExist(err) {
		t.Errorf("an unused cache was kept: %v", err)
	}
	if conf := w.read(t, "sites/a.test/nginx.conf"); strings.Count(conf, "    expires $nyra_expires_") != 1 {
		t.Errorf("no browser cache:\n%s", conf)
	}
	w.flag(t, "broken-nginx", true)
	w.fails(t, "admin", "site.cache.write", object{"domain": "a.test", "enabled": false}, "bad nginx")
	w.flag(t, "broken-nginx", false)
	kept(true)
	w.ok(t, "operator", "site.cache.clear", domain)
	w.warning(t, "site.cache.browser", object{"domain": "a.test", "enabled": false}, "")
	w.warning(t, "site.update", php("openlitespeed", nil), "")
	kept(false)
	w.warning(t, "site.cache.rules", rules(object{"enabled": false}), "")
	cached(true)
	w.warning(t, "site.cache.write", object{"domain": "a.test", "enabled": false}, "")
	cached(false)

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

	if _, err := os.Stat(units + ".socket"); !os.IsNotExist(err) {
		t.Errorf("the PHP of a disabled site survives: %v", err)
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

func TestFrankenPHPSite(t *testing.T) {
	t.Parallel()
	w := startEngines(t)
	if got := toJSON(w.ok(t, "viewer", "site.list", object{}).(object)["frankenphpVersions"]); got != `["8.3"]` {
		t.Errorf("unexpected FrankenPHP versions: %s", got)
	}
	site := func(extra object) object {
		payload := object{"domain": "f.test", "kind": "php", "phpVersion": "8.3", "engine": "frankenphp", "publicDir": "public", "rewrite": "wordpress"}
		for key, value := range extra {
			payload[key] = value
		}
		return payload
	}
	w.fails(t, "admin", "site.create", site(object{"phpVersion": "8.4"}), "FrankenPHP 8.4 non è installato")
	w.fails(t, "admin", "site.create", site(object{"worker": "../x"}), "invalid request")
	w.warning(t, "site.create", site(nil), "")
	user := w.site(t, "f.test")["user"].(string)
	unit := "/etc/systemd/system/nyra-frankenphp-" + user
	t.Cleanup(func() { os.Remove(unit + ".socket"); os.Remove(unit + ".service") })
	read := func(path string) string {
		content, err := os.ReadFile(path)
		must(t, err)
		return string(content)
	}
	has := func(text string, parts ...string) {
		t.Helper()
		for _, part := range parts {
			if !strings.Contains(text, part) {
				t.Errorf("%q is missing:\n%s", part, text)
			}
		}
	}
	calls := func(want string) {
		t.Helper()
		got, _ := os.ReadFile(filepath.Join(w.root, "frankenphp.calls"))
		os.Remove(filepath.Join(w.root, "frankenphp.calls"))
		if string(got) != want {
			t.Errorf("unexpected calls: %q, want %q", got, want)
		}
	}
	has(read(unit+".socket"), "ListenStream=/run/nyra-frankenphp/"+user+".sock\nSocketUser="+user+"\nSocketGroup=nyra-www\nSocketMode=0660\n")
	has(read(unit+".service"), "User="+user+"\n", "NoNewPrivileges=true")
	folder := "etc/frankenphp/sites/" + user
	has(w.read(t, folder+"/Caddyfile"), "admin off", `root "`+w.root+`/www/f.test/public"`)
	has(w.read(t, "sites/f.test/nginx.conf"), "proxy_pass http://unix:/run/nyra-frankenphp/"+user+".sock;", "X-Nyra-Addr $remote_addr;",
		"disable_symlinks if_not_owner", "wp-content/uploads", "deny all;")
	if conf := w.read(t, "etc/php/8.3/sites.conf"); strings.Contains(conf, user) {
		t.Errorf("PHP-FPM has a pool too:\n%s", conf)
	}
	os.Remove(filepath.Join(w.root, "frankenphp.calls"))

	// le direttive di PHP-FPM valgono anche qui; una sbagliata non cambia niente
	w.ok(t, "admin", "site.config.write", object{"domain": "f.test", "name": "php", "content": "php_value[memory_limit] = 512M\npm.max_children = 3"})
	has(w.read(t, folder+"/php.ini"), "memory_limit = 512M\n")
	has(w.read(t, folder+"/Caddyfile"), "max_threads 3\n")
	calls("try-restart\n")
	w.fails(t, "admin", "site.config.write", object{"domain": "f.test", "name": "php", "content": "slowlog = /x"}, "non si può usare con FrankenPHP")
	before := w.read(t, folder+"/Caddyfile")
	w.flag(t, "broken-caddy", true)
	w.fails(t, "admin", "site.config.write", object{"domain": "f.test", "name": "php", "content": "pm.max_children = 4"}, "bad caddy")
	w.flag(t, "broken-caddy", false)
	if got := w.read(t, folder+"/Caddyfile"); got != before {
		t.Errorf("not restored:\n%s", got)
	}

	// il worker parte solo quando c'è il suo script
	w.warning(t, "site.update", site(object{"worker": "laravel"}), "octane:install")
	if conf := w.read(t, folder+"/Caddyfile"); strings.Contains(conf, "worker") {
		t.Errorf("the worker has no script:\n%s", conf)
	}
	must(t, os.WriteFile(filepath.Join(w.root, "www/f.test/public/frankenphp-worker.php"), nil, 0o644))
	os.Remove(filepath.Join(w.root, "frankenphp.calls"))
	if got := w.ok(t, "operator", "site.app.restart", object{"domain": "f.test"}).(object); got["warning"] != nil {
		t.Errorf("unexpected warning: %v", got)
	}
	calls("restart\n")
	has(w.read(t, folder+"/Caddyfile"), `file "`+w.root+`/www/f.test/public/frankenphp-worker.php"`)
	w.warning(t, "site.update", site(object{"worker": "laravel"}), "")
	calls("") // niente di cambiato
	w.ok(t, "operator", "site.app.restart", object{"domain": "f.test"})
	calls("restart\n")

	// con un altro web server non resta niente
	w.warning(t, "site.update", site(object{"engine": "nginx", "worker": "laravel"}), "")
	if got := w.site(t, "f.test"); got["worker"] != "none" {
		t.Errorf("unexpected worker: %v", got)
	}
	for _, path := range []string{unit + ".socket", unit + ".service", filepath.Join(w.root, folder)} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("%s survives: %v", path, err)
		}
	}
	w.fails(t, "operator", "site.app.restart", object{"domain": "f.test"}, "né FrankenPHP")
	w.warning(t, "site.update", object{"domain": "f.test", "kind": "static", "engine": "frankenphp"}, "")
	if got := w.site(t, "f.test"); got["engine"] != "nginx" {
		t.Errorf("a static site uses FrankenPHP: %v", got)
	}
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
	serve := func(port float64) *http.Server {
		listener, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%.0f", port))
		must(t, err)
		server := &http.Server{Handler: http.NotFoundHandler()}
		go server.Serve(listener)
		t.Cleanup(func() { server.Close() })
		return server
	}
	live := serve(port)
	// swap fa rispondere la copia nuova appena parte, e aspetta la fine della vecchia
	swap := func(do func()) {
		t.Helper()
		next := strings.TrimSuffix(service, ".service") + "-2.service"
		if strings.HasSuffix(service, "-2.service") {
			next = strings.TrimSuffix(service, "-2.service") + ".service"
		}
		until := func(what string, done func() bool) {
			for range 100 {
				if done() {
					return
				}
				time.Sleep(100 * time.Millisecond)
			}
			t.Errorf("timeout: %s", what)
		}
		started := make(chan *http.Server, 1)
		go func() {
			var server *http.Server
			until("the new copy", func() bool {
				calls, _ := os.ReadFile(filepath.Join(w.root, "apps.calls"))
				return strings.Contains(string(calls), "restart "+next)
			})
			content, _ := os.ReadFile("/etc/systemd/system/" + next)
			if match := regexp.MustCompile(`PORT=(\d+)`).FindSubmatch(content); match != nil {
				if listener, err := net.Listen("tcp", "127.0.0.1:"+string(match[1])); err == nil {
					server = &http.Server{Handler: http.NotFoundHandler()}
					go server.Serve(listener)
				}
			}
			started <- server
		}()
		do()
		server := <-started
		if server == nil {
			t.Fatal("the new copy has no port")
		}
		t.Cleanup(func() { server.Close() })
		until("the end of the old copy", func() bool { _, err := os.Stat(unitFile); return os.IsNotExist(err) })
		live.Close()
		old := service
		live, service, unitFile = server, next, "/etc/systemd/system/"+next
		got := w.site(t, "app.test")
		if got["proxyPort"] == port || !strings.Contains(w.read(t, "sites/app.test/nginx.conf"), fmt.Sprintf("127.0.0.1:%.0f;", got["proxyPort"])) {
			t.Errorf("visitors did not move from %v: %v", port, got)
		}
		port = got["proxyPort"].(float64)
		time.Sleep(200 * time.Millisecond) // l'ultimo daemon-reload
		calls("restart APP\nenable APP\ndisable " + old + "\ndisable --now " + old + "\n")
	}
	swap(func() { w.warning(t, "site.update", app(nil), "") })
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
	swap(func() {
		if got := w.ok(t, "operator", "site.app.restart", object{"domain": "app.test"}).(object); got["warning"] != nil {
			t.Errorf("unexpected warning: %v", got)
		}
	})

	// variabili e limite di memoria; nel modo semplice non c'è una seconda copia
	settings := object{"domain": "app.test", "simpleRestart": true, "memoryMb": 256, "env": []any{object{"name": "KEY", "value": "a \"b\" $c"}}}
	w.fails(t, "operator", "site.app.write", settings, "requires the admin role")
	w.fails(t, "operator", "site.app.read", object{"domain": "app.test"}, "requires the admin role")
	w.warning(t, "site.app.write", settings, "")
	calls("enable APP\nrestart APP\n")
	slot := "app-1.env"
	if strings.HasSuffix(service, "-2.service") {
		slot = "app-2.env"
	}
	if got := w.read(t, "sites/app.test/"+slot); got != "KEY=\"a \\\"b\\\" \\$c\"\n" {
		t.Errorf("unexpected variables: %s", got)
	}
	if !strings.Contains(unit(), "EnvironmentFile="+w.root+"/sites/app.test/"+slot+"\n") || !strings.Contains(unit(), "MemoryMax=256M\n") || strings.Contains(unit(), "KEY") {
		t.Errorf("unexpected unit:\n%s", unit())
	}
	for _, name := range []string{slot, "app-env.json"} {
		if info, err := os.Stat(filepath.Join(w.root, "sites/app.test", name)); err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("%s can be read by others: %v %v", name, info, err)
		}
	}
	if strings.Contains(w.read(t, "sites/app.test/site.json"), "KEY") {
		t.Error("the variables are in site.json")
	}
	if got := w.ok(t, "admin", "site.app.read", object{"domain": "app.test"}).(object); toJSON(got["env"]) != `[{"name":"KEY","value":"a \"b\" $c"}]` || fmt.Sprint(got["memoryMb"]) != "256" || got["simpleRestart"] != true {
		t.Errorf("unexpected settings: %v", got)
	}
	w.fails(t, "admin", "site.app.write", object{"domain": "app.test", "simpleRestart": true, "memoryMb": nil, "env": []any{object{"name": "PORT", "value": "1"}}}, "la imposta Nyra")
	calls("")
	// modificare il sito non le cancella
	w.warning(t, "site.update", app(object{"startCommand": "node b.js"}), "")
	calls("enable APP\nrestart APP\n")
	if !strings.Contains(unit(), "MemoryMax=256M\n") {
		t.Error("the update lost the settings of the app")
	}
	w.warning(t, "site.app.write", object{"domain": "app.test", "simpleRestart": true, "memoryMb": nil, "env": []any{}}, "")
	calls("enable APP\nrestart APP\n")
	if strings.Contains(unit(), "EnvironmentFile") || strings.Contains(unit(), "MemoryMax") {
		t.Errorf("unexpected unit:\n%s", unit())
	}

	// ferma resta ferma, anche se il sito cambia
	w.warning(t, "site.app.power", object{"domain": "app.test", "running": false}, "")
	calls("disable --now APP\n")
	w.warning(t, "site.update", app(nil), "")
	calls("")
	w.fails(t, "operator", "site.app.restart", object{"domain": "app.test"}, "l'app è ferma")
	if got := w.ok(t, "viewer", "site.app.status", object{"domain": "app.test"}).(object); got["state"] != "inactive" || got["stopped"] != true || got["restarting"] != false {
		t.Errorf("unexpected status: %v", got)
	}
	w.warning(t, "site.app.power", object{"domain": "app.test", "running": true}, "")
	calls("enable APP\nrestart APP\n")

	w.warning(t, "site.toggle", object{"domain": "app.test", "enabled": false}, "")
	calls("disable --now APP\n")
	w.fails(t, "operator", "site.app.restart", object{"domain": "app.test"}, "il sito è sospeso")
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
	live.Close()
	must(t, os.WriteFile(filepath.Join(w.root, "state"), []byte("activating\n"), 0o644))
	w.warning(t, "site.update", app(nil), "si è fermata subito")
	w.flag(t, "broken-nginx", true)
	w.warning(t, "site.delete", object{"domain": "app.test"}, "bad nginx")
	if _, err := os.Stat(unitFile); !os.IsNotExist(err) {
		t.Errorf("the service survives its site: %v", err)
	}
}
