//go:build !windows

package contract

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// webserver avvia un agent con nginx e certbot finti: nginx -t fallisce se
// esiste il file "broken", il reload se esiste "stopped".
type webserver struct {
	filesystem
}

func startSites(t *testing.T) webserver {
	t.Helper()
	dir := t.TempDir()
	must(t, os.MkdirAll(filepath.Join(dir, "enabled"), 0o755))
	script := func(name, body string) string {
		path := filepath.Join(dir, name)
		must(t, os.WriteFile(path, []byte("#!/bin/bash\ncd "+dir+"\n"+body), 0o755))
		return path
	}
	nginx := script("nginx", `echo "$*" >> nginx.calls
[ "$1" = -t ] && [ -e broken ] && { echo "bad config" >&2; exit 1; }
[ "$1" = -s ] && [ -e stopped ] && { echo "no pid" >&2; exit 1; }
exit 0
`)
	certbot := script("certbot", `echo "$*" > certbot.calls
echo "richiesta in corso"
[ -e certbot-fails ] && exit 3
while [ "$1" != --cert-name ]; do shift; done
mkdir -p "le/live/$2" && touch "le/live/$2/fullchain.pem" "le/live/$2/privkey.pem"
`)
	return webserver{filesystem{start(t,
		"NYRA_FS_ROOT="+dir, "NYRA_WWW_ROOT="+dir+"/www", "NYRA_SITES_ROOT="+dir+"/sites",
		"NYRA_NGINX_SITES_DIR="+dir+"/enabled", "NYRA_NGINX_BIN="+nginx,
		"NYRA_CERTBOT_BIN="+certbot, "NYRA_LETSENCRYPT_DIR="+dir+"/le"), dir}}
}

func (w webserver) flag(t *testing.T, name string, on bool) {
	t.Helper()
	path := filepath.Join(w.root, name)
	if on {
		must(t, os.WriteFile(path, nil, 0o644))
	} else {
		must(t, os.Remove(path))
	}
}

func (w webserver) site(t *testing.T, domain string) object {
	t.Helper()
	for _, item := range w.ok(t, "admin", "site.list", object{}).(object)["sites"].([]any) {
		if item.(object)["domain"] == domain {
			return item.(object)
		}
	}
	return nil
}

func (w webserver) warning(t *testing.T, opType string, payload object, want string) {
	t.Helper()
	got, _ := w.ok(t, "admin", opType, payload).(object)["warning"].(string)
	if (want == "") != (got == "") || !strings.Contains(got, want) {
		t.Errorf("%s: want warning %q, got %q", opType, want, got)
	}
}

func (w webserver) conf(t *testing.T, domain, want string) {
	t.Helper()
	w.content(t, "sites/"+domain+"/nginx.conf", strings.NewReplacer("ROOT", w.root).Replace(want))
}

func (w webserver) missing(t *testing.T, name string) {
	t.Helper()
	if _, err := os.Lstat(filepath.Join(w.root, name)); !os.IsNotExist(err) {
		t.Errorf("%s should not exist: %v", name, err)
	}
}

const header = `# Generato da Nyra per %[1]s: non modificare a mano, viene
# sovrascritto a ogni salvataggio dal pannello.
server {
    listen 80;
    server_name %[2]s;
    access_log ROOT/sites/%[1]s/logs/access.log;
    error_log ROOT/sites/%[1]s/logs/error.log;
    location ^~ /.well-known/acme-challenge/ {
        root ROOT/www/%[1]s;
    }
`

const staticBackend = `    root ROOT/www/a.test;
    index index.html index.htm;
    location / {
        try_files $uri $uri/ =404;
    }
}
`

func TestSiteLifecycle(t *testing.T) {
	t.Parallel()
	w := startSites(t)
	list := w.ok(t, "viewer", "site.list", object{}).(object)
	if list["supported"] != true || list["message"] != nil || len(list["sites"].([]any)) != 0 {
		t.Fatalf("unexpected empty list: %v", list)
	}

	// solo i campi obbligatori: gli altri prendono i default di Zod
	w.warning(t, "site.create", object{"domain": "a.test", "kind": "static"}, "")
	w.conf(t, "a.test", fmt.Sprintf(header, "a.test", "a.test")+staticBackend)
	w.content(t, "nginx.calls", "-t\n-s reload\n")
	got := w.site(t, "a.test")
	created, _ := got["createdAt"].(string)
	delete(got, "createdAt")
	want := object{
		"domain": "a.test", "aliases": []any{}, "kind": "static", "phpVersion": nil, "proxyPort": nil, "nodeVersion": nil, "startCommand": nil, "appState": nil,
		"engine": "nginx", "certificateReady": false, "enabled": true, "root": w.root + "/www/a.test",
		"ssl": object{"mode": "none", "certPath": nil, "keyPath": nil, "redirectHttp": true, "letsencryptEmail": nil},
	}
	if gotJSON, wantJSON := toJSON(got), toJSON(want); gotJSON != wantJSON {
		t.Errorf("unexpected site:\n%s\n%s", gotJSON, wantJSON)
	}
	if _, err := time.Parse("2006-01-02T15:04:05.000Z", created); err != nil {
		t.Error(err)
	}
	index, err := os.ReadFile(filepath.Join(w.root, "www/a.test/index.html"))
	if err != nil || !strings.Contains(string(index), "<h1>a.test</h1>") {
		t.Errorf("unexpected placeholder: %s %v", index, err)
	}
	w.fails(t, "admin", "site.create", object{"domain": "a.test", "kind": "static"}, "esiste già")

	w.warning(t, "site.update", object{"domain": "a.test", "kind": "proxy", "proxyPort": 3000, "aliases": []string{"www.a.test"}}, "")
	w.conf(t, "a.test", fmt.Sprintf(header, "a.test", "a.test www.a.test")+`    location / {
        proxy_pass http://127.0.0.1:3000;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_http_version 1.1;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection $http_connection;
    }
}
`)
	if updated := w.site(t, "a.test"); updated["createdAt"] != created {
		t.Errorf("createdAt changed: %v", updated)
	}

	w.warning(t, "site.toggle", object{"domain": "a.test", "enabled": false}, "")
	if w.site(t, "a.test")["enabled"] != false {
		t.Error("the site should be disabled")
	}
	w.missing(t, "enabled/nyra-a.test.conf")
	w.fails(t, "admin", "site.ssl.issue", object{"domain": "a.test"}, "deve essere abilitato")
	w.flag(t, "stopped", true)
	w.warning(t, "site.toggle", object{"domain": "a.test", "enabled": true}, "reload non riuscito")
	w.flag(t, "stopped", false)

	w.warning(t, "site.delete", object{"domain": "a.test"}, "")
	w.missing(t, "enabled/nyra-a.test.conf")
	w.missing(t, "sites/a.test")
	if _, err := os.Stat(filepath.Join(w.root, "www/a.test/index.html")); err != nil {
		t.Errorf("the document root must survive: %v", err)
	}
	for _, opType := range []string{"site.delete", "site.ssl.issue"} {
		w.fails(t, "admin", opType, object{"domain": "a.test"}, "sito non trovato")
	}
	w.fails(t, "admin", "site.toggle", object{"domain": "a.test", "enabled": true}, "sito non trovato")
	w.fails(t, "admin", "site.update", object{"domain": "a.test", "kind": "static"}, "sito non trovato")
}

func TestSitePHP(t *testing.T) {
	t.Parallel()
	w := startSites(t)
	must(t, os.MkdirAll(filepath.Join(w.root, "www/p.test"), 0o755))
	must(t, os.WriteFile(filepath.Join(w.root, "www/p.test/index.php"), []byte("mio"), 0o644))
	w.warning(t, "site.create", object{"domain": "p.test", "kind": "php", "phpVersion": "8.3"}, "")
	upstream := "127.0.0.1:9000"
	if runtime.GOOS == "linux" {
		upstream = "unix:/run/php/php8.3-fpm.sock"
	}
	w.conf(t, "p.test", fmt.Sprintf(header, "p.test", "p.test")+`    root ROOT/www/p.test;
    index index.php index.html;
    location / {
        try_files $uri $uri/ /index.php?$query_string;
    }
    location ~ \.php$ {
        include fastcgi_params;
        fastcgi_pass `+upstream+`;
        fastcgi_index index.php;
        fastcgi_param SCRIPT_FILENAME $document_root$fastcgi_script_name;
    }
}
`)
	w.missing(t, "www/p.test/index.html") // la cartella non era vuota
}

func TestSiteRollback(t *testing.T) {
	t.Parallel()
	w := startSites(t)
	w.flag(t, "broken", true)
	w.fails(t, "admin", "site.create", object{"domain": "b.test", "kind": "static"}, "nginx -t:\nbad config")
	w.missing(t, "sites/b.test")
	w.missing(t, "enabled/nyra-b.test.conf")

	w.flag(t, "broken", false)
	w.warning(t, "site.create", object{"domain": "b.test", "kind": "static"}, "")
	before, err := os.ReadFile(filepath.Join(w.root, "sites/b.test/nginx.conf"))
	must(t, err)
	w.flag(t, "broken", true)
	w.fails(t, "admin", "site.update", object{"domain": "b.test", "kind": "proxy", "proxyPort": 1}, "bad config")
	w.content(t, "sites/b.test/nginx.conf", string(before))
	if site := w.site(t, "b.test"); site["kind"] != "static" || site["enabled"] != true {
		t.Errorf("not restored: %v", site)
	}
}

func TestSiteInvalidSettings(t *testing.T) {
	t.Parallel()
	w := startSites(t)
	for name, settings := range map[string]object{
		"php without version": {"domain": "x.test", "kind": "php"},
		"proxy without port":  {"domain": "x.test", "kind": "proxy", "proxyPort": nil},
		"port out of range":   {"domain": "x.test", "kind": "proxy", "proxyPort": 70000},
		"path in domain":      {"domain": "../x", "kind": "static"},
		"directive in alias":  {"domain": "x.test", "kind": "static", "aliases": []string{"a;b"}},
		"newline in alias":    {"domain": "x.test", "kind": "static", "aliases": []string{"a\n"}},
		"manual ssl, no key":  {"domain": "x.test", "kind": "static", "ssl": object{"mode": "manual", "certPath": "/c"}},
	} {
		t.Run(name, func(t *testing.T) {
			w.fails(t, "admin", "site.create", settings, "invalid request")
		})
	}
	w.fails(t, "admin", "site.create", object{"domain": "x.test", "kind": "static",
		"ssl": object{"mode": "manual", "certPath": "/missing.pem", "keyPath": "/missing.key"}}, "certificato non trovato")
	w.missing(t, "sites/x.test")
}

func TestSiteCertificate(t *testing.T) {
	t.Parallel()
	w := startSites(t)
	w.warning(t, "site.create", object{"domain": "a.test", "kind": "static", "aliases": []string{"www.a.test"}}, "")
	w.fails(t, "admin", "site.job", object{"jobId": "nope"}, "job non trovato")

	w.flag(t, "certbot-fails", true)
	started := w.ok(t, "admin", "site.ssl.issue", object{"domain": "a.test"}).(object)
	job := w.waitJob(t, "site.job", started["jobId"])
	if message, _ := job["error"].(string); job["state"] != "error" || !strings.Contains(message, "codice 3") {
		t.Errorf("unexpected job: %v", job)
	}
	w.flag(t, "certbot-fails", false)

	started = w.ok(t, "admin", "site.ssl.issue", object{"domain": "a.test", "email": "io@a.test"}).(object)
	job = w.waitJob(t, "site.job", started["jobId"])
	if job["state"] != "success" || job["kind"] != "ssl.issue" || job["domain"] != "a.test" || job["id"] != started["jobId"] ||
		job["error"] != nil || job["finishedAt"] == nil || !strings.Contains(job["log"].(string), "richiesta in corso") {
		t.Errorf("unexpected job: %v", job)
	}
	calls, err := os.ReadFile(filepath.Join(w.root, "certbot.calls"))
	must(t, err)
	wantCalls := strings.ReplaceAll("certonly --webroot --webroot-path ROOT/www/a.test --cert-name a.test -d a.test -d www.a.test "+
		"--non-interactive --agree-tos --email io@a.test --config-dir ROOT/le --work-dir ROOT/le/work --logs-dir ROOT/le/logs\n", "ROOT", w.root)
	if got := strings.ReplaceAll(string(calls), "--email=", "--email "); got != wantCalls {
		t.Errorf("unexpected certbot arguments:\n%s%s", got, wantCalls)
	}

	redirect := fmt.Sprintf(header, "a.test", "a.test www.a.test") + `    location / {
        return 301 https://$host$request_uri;
    }
}
`
	tls := `
server {
    listen 443 ssl;
    server_name a.test www.a.test;
    ssl_certificate ROOT/le/live/a.test/fullchain.pem;
    ssl_certificate_key ROOT/le/live/a.test/privkey.pem;
    access_log ROOT/sites/a.test/logs/access.log;
    error_log ROOT/sites/a.test/logs/error.log;
` + staticBackend
	w.conf(t, "a.test", redirect+tls)
	if site := w.site(t, "a.test"); site["certificateReady"] != true || site["ssl"].(object)["letsencryptEmail"] != "io@a.test" {
		t.Errorf("unexpected site: %v", site)
	}

	// un aggiornamento non può cambiare i percorsi decisi dall'agent
	w.warning(t, "site.update", object{"domain": "a.test", "kind": "static", "aliases": []string{"www.a.test"},
		"ssl": object{"mode": "letsencrypt", "certPath": "/etc/passwd", "keyPath": "/etc/passwd", "redirectHttp": true}}, "")
	w.conf(t, "a.test", redirect+tls)
}

func TestSiteCertificatePathsAreSafe(t *testing.T) {
	t.Parallel()
	w := startSites(t)
	for _, name := range []string{"c;return 200", "c\nd", "c d", "c$host", "c#", `c"`} {
		path := filepath.Join(w.root, name)
		must(t, os.WriteFile(path, nil, 0o644))
		w.fails(t, "admin", "site.create", object{"domain": "x.test", "kind": "static",
			"ssl": object{"mode": "manual", "certPath": path, "keyPath": path}}, "non valido")
	}
	w.missing(t, "sites/x.test")

	// con Let's Encrypt i percorsi del client vengono ignorati anche alla creazione
	w.warning(t, "site.create", object{"domain": "x.test", "kind": "static",
		"ssl": object{"mode": "letsencrypt", "certPath": "/etc/passwd", "keyPath": "/etc/passwd"}}, "")
	if site := w.site(t, "x.test"); site["certificateReady"] != false || site["ssl"].(object)["certPath"] != nil {
		t.Errorf("client paths were accepted: %v", site)
	}
}

func TestSiteRootSymlinkIsNotFollowed(t *testing.T) {
	t.Parallel()
	w := startSites(t)
	must(t, os.MkdirAll(filepath.Join(w.root, "outside"), 0o755))
	must(t, os.MkdirAll(filepath.Join(w.root, "www"), 0o755))
	must(t, os.Symlink(filepath.Join(w.root, "outside"), filepath.Join(w.root, "www/l.test")))
	w.warning(t, "site.create", object{"domain": "l.test", "kind": "static"}, "")
	w.missing(t, "outside/index.html")
}

func TestRolesAreEnforced(t *testing.T) {
	t.Parallel()
	w := startSites(t)
	settings := object{"domain": "a.test", "kind": "static"}
	domain := object{"domain": "a.test"}
	toggle := object{"domain": "a.test", "enabled": true}
	for _, role := range []string{"viewer", "operator"} {
		w.fails(t, role, "site.create", settings, "requires the admin role")
		w.fails(t, role, "site.update", settings, "requires the admin role")
		w.fails(t, role, "site.delete", domain, "requires the admin role")
		w.fails(t, role, "site.ssl.issue", domain, "requires the admin role")
	}
	w.fails(t, "viewer", "site.toggle", toggle, "requires the operator role")
	w.fails(t, "operator", "site.toggle", toggle, "sito non trovato")
	w.fails(t, "viewer", "service.restart", object{"service": missingService}, "requires the operator role")
	w.fails(t, "viewer", "fs.mkdir", object{"path": "/www", "name": "x"}, "requires the operator role")
}
