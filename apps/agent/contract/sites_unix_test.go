//go:build !windows

package contract

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"math/big"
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

func startSites(t *testing.T, extraEnv ...string) webserver {
	t.Helper()
	return restartSites(t, t.TempDir(), extraEnv...)
}

// restartSites avvia un altro agent sugli stessi dati.
func restartSites(t *testing.T, dir string, extraEnv ...string) webserver {
	t.Helper()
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
	return webserver{filesystem{start(t, append(extraEnv,
		"NYRA_FS_ROOT="+dir, "NYRA_WWW_ROOT="+dir+"/www", "NYRA_SITES_ROOT="+dir+"/sites",
		"NYRA_NGINX_SITES_DIR="+dir+"/enabled", "NYRA_NGINX_BIN="+nginx,
		"NYRA_CERTBOT_BIN="+certbot, "NYRA_LETSENCRYPT_DIR="+dir+"/le")...), dir}}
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
	sum := sha256.Sum256([]byte(domain))
	w.content(t, "sites/"+domain+"/nginx.conf", strings.NewReplacer("ROOT", w.root, "FORMAT", "nyra_"+hex.EncodeToString(sum[:5])).Replace(want))
}

func (w webserver) missing(t *testing.T, name string) {
	t.Helper()
	if _, err := os.Lstat(filepath.Join(w.root, name)); !os.IsNotExist(err) {
		t.Errorf("%s should not exist: %v", name, err)
	}
}

const header = `# Generato da Nyra per %[1]s: non modificare a mano, viene
# sovrascritto a ogni salvataggio dal pannello.
log_format FORMAT '$remote_addr - $remote_user [$time_local] "$request" $status $body_bytes_sent "$http_referer" "$http_user_agent" $request_time';
server {
    listen 80;
    server_name %[2]s;
    access_log ROOT/sites/%[1]s/logs/access.log FORMAT;
    error_log ROOT/sites/%[1]s/logs/error.log;
    location ^~ /.well-known/acme-challenge/ {
        root ROOT/www/%[1]s;
    }
`

const hidden = `    location ~ /\.(?!well-known(/|$)) {
        deny all;
    }
`

const staticBackend = hidden + `    root ROOT/www/a.test;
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
		"engine": "nginx", "publicDir": "", "rewrite": "default", "worker": "none", "certificateReady": false, "enabled": true, "root": w.root + "/www/a.test",
		"filesPath": "/www/a.test", "databases": []any{}, "certificateExpiresAt": nil, "certificateError": nil,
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
	w.fails(t, "admin", "site.ssl.issue", object{"domain": "a.test"}, "il sito è sospeso")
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

// writeCertificate scrive un certificato vero, valido da start per 90 giorni.
func writeCertificate(t *testing.T, path string, start time.Time) {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	template := &x509.Certificate{SerialNumber: big.NewInt(start.Unix()), NotBefore: start, NotAfter: start.AddDate(0, 0, 90)}
	der, err := x509.CreateCertificate(rand.Reader, template, template, public, private)
	must(t, err)
	must(t, os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644))
}

// Un sito sospeso risponde con la sua pagina, che segue domini, certificato ed eliminazione.
func TestSiteSuspended(t *testing.T) {
	t.Parallel()
	home := "NYRA_HOME=" + t.TempDir()
	w := startSites(t, home)
	read := func() string {
		t.Helper()
		content, err := os.ReadFile(filepath.Join(w.root, "enabled/nyra_suspended.conf"))
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		return string(content)
	}
	has := func(want ...string) {
		t.Helper()
		conf := read()
		for _, text := range want {
			if !strings.Contains(conf, text) {
				t.Errorf("missing %q in:\n%s", text, conf)
			}
		}
	}
	toggle := func(domain string, enabled bool) {
		t.Helper()
		w.warning(t, "site.toggle", object{"domain": domain, "enabled": enabled}, "")
	}
	for _, domain := range []string{"a.test", "b.test"} {
		w.warning(t, "site.create", object{"domain": domain, "kind": "static", "ssl": object{"mode": "selfsigned"}}, "")
	}
	if got := read(); got != "" {
		t.Errorf("no site is suspended: %s", got)
	}
	toggle("a.test", false)
	toggle("b.test", false)
	has("server_name a.test;", "server_name b.test;", "listen 443 ssl;", "return 503 '")

	w.warning(t, "site.update", object{"domain": "a.test", "aliases": []any{"www.a.test"}, "kind": "static"}, "")
	has("    listen 80;\n    server_name a.test www.a.test;")

	// una configurazione rifiutata: il sito resta com'era, con la sua pagina
	w.flag(t, "broken", true)
	w.fails(t, "admin", "site.toggle", object{"domain": "a.test", "enabled": true}, "bad config")
	w.flag(t, "broken", false)
	has("server_name a.test www.a.test;")

	toggle("a.test", true)
	w.warning(t, "site.delete", object{"domain": "b.test"}, "")
	if got := read(); got != "" {
		t.Errorf("no site is suspended: %s", got)
	}

	// dopo un aggiornamento da una versione senza pagina, la crea l'avvio
	toggle("a.test", false)
	must(t, os.Remove(filepath.Join(w.root, "enabled/nyra_suspended.conf")))
	w = restartSites(t, w.root, home)
	for i := 0; i < 100 && read() == ""; i++ {
		time.Sleep(50 * time.Millisecond)
	}
	has("server_name a.test www.a.test;")
}

func TestSiteCertificateRenewal(t *testing.T) {
	t.Parallel()
	w := startSites(t)
	issue := func(domain string) {
		t.Helper()
		w.warning(t, "site.create", object{"domain": domain, "kind": "static"}, "")
		started := w.ok(t, "admin", "site.ssl.issue", object{"domain": domain}).(object)
		if job := w.waitJob(t, "site.job", started["jobId"]); job["state"] != "success" {
			t.Fatalf("unexpected job: %v", job)
		}
	}
	issue("old.test")
	issue("new.test")
	issue("off.test")
	w.warning(t, "site.toggle", object{"domain": "off.test", "enabled": false}, "")
	live := func(domain string) string { return filepath.Join(w.root, "le/live", domain, "fullchain.pem") }
	now := time.Now()
	writeCertificate(t, live("old.test"), now.AddDate(0, 0, -70))
	writeCertificate(t, live("off.test"), now.AddDate(0, 0, -70))
	writeCertificate(t, live("new.test"), now.AddDate(0, 0, -10))
	end := now.AddDate(0, 0, 80).UTC().Format("2006-01-02")
	if got, _ := w.site(t, "new.test")["certificateExpiresAt"].(string); !strings.HasPrefix(got, end) {
		t.Errorf("want expiry %s, got %q", end, got)
	}

	// all'avvio l'agent ricarica nginx e rinnova solo ciò che serve
	must(t, os.Remove(filepath.Join(w.root, "certbot.calls")))
	must(t, os.Remove(filepath.Join(w.root, "nginx.calls")))
	w.flag(t, "certbot-fails", true)
	w = restartSites(t, w.root)
	wait := func(what string, done func() bool) {
		t.Helper()
		for range 100 {
			if done() {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatalf("timeout: %s", what)
	}
	wait("renewal failure", func() bool {
		message, _ := w.site(t, "old.test")["certificateError"].(string)
		return strings.Contains(message, "codice 3")
	})
	calls, err := os.ReadFile(filepath.Join(w.root, "nginx.calls"))
	if err != nil || !strings.Contains(string(calls), "-s reload") {
		t.Errorf("nginx was not reloaded: %s %v", calls, err)
	}

	w.flag(t, "certbot-fails", false)
	w = restartSites(t, w.root)
	wait("renewal", func() bool {
		calls, _ := os.ReadFile(filepath.Join(w.root, "certbot.calls"))
		return strings.Contains(string(calls), "--cert-name old.test")
	})
	if w.site(t, "new.test")["certificateError"] != nil || w.site(t, "off.test")["certificateError"] != nil {
		t.Error("only old.test needed a renewal")
	}
}

func TestSiteLogs(t *testing.T) {
	t.Parallel()
	w := startSites(t)
	w.warning(t, "site.create", object{"domain": "a.test", "kind": "static"}, "")
	logs := func(source string, tail int) any {
		t.Helper()
		return w.ok(t, "viewer", "site.logs", object{"domain": "a.test", "source": source, "tail": tail}).(object)["logs"]
	}
	if got := logs("access", 10); got != "" { // non c'è ancora
		t.Errorf("unexpected logs: %q", got)
	}
	must(t, os.WriteFile(filepath.Join(w.root, "sites/a.test/logs/access.log"), []byte("uno\ndue\xff\ntre\n"), 0o644))
	must(t, os.WriteFile(filepath.Join(w.root, "sites/a.test/logs/error.log"),
		[]byte(strings.Repeat("riga lunga\n", 200_000)+"ultima\n"), 0o644))
	if got := logs("access", 2); got != "due�\ntre" {
		t.Errorf("unexpected logs: %q", got)
	}
	if got := logs("error", 2); got != "riga lunga\nultima" {
		t.Errorf("unexpected logs: %q", got)
	}
	w.fails(t, "viewer", "site.logs", object{"domain": "a.test", "source": "engine"}, "solo da nginx")
	w.fails(t, "viewer", "site.logs", object{"domain": "a.test", "source": "../../x"}, "invalid request")
	w.fails(t, "viewer", "site.logs", object{"domain": "b.test", "source": "error"}, "sito non trovato")
}

func TestSiteDeleteFiles(t *testing.T) {
	t.Parallel()
	w := startSites(t)
	for _, domain := range []string{"a.test", "b.test"} {
		w.warning(t, "site.create", object{"domain": domain, "kind": "static"}, "")
	}
	w.warning(t, "site.delete", object{"domain": "a.test", "deleteFiles": true}, "")
	w.missing(t, "www/a.test")
	w.missing(t, "sites/a.test")
	if _, err := os.Stat(filepath.Join(w.root, "www/b.test/index.html")); err != nil {
		t.Error(err)
	}
	// di un symlink si toglie il collegamento, non ciò a cui porta
	must(t, os.MkdirAll(filepath.Join(w.root, "outside"), 0o755))
	must(t, os.WriteFile(filepath.Join(w.root, "outside/mio"), nil, 0o644))
	must(t, os.Symlink(filepath.Join(w.root, "outside"), filepath.Join(w.root, "www/l.test")))
	w.warning(t, "site.create", object{"domain": "l.test", "kind": "static"}, "")
	w.warning(t, "site.delete", object{"domain": "l.test", "deleteFiles": true}, "")
	w.missing(t, "www/l.test")
	w.content(t, "outside/mio", "")
	for range 100 {
		if left, _ := filepath.Glob(filepath.Join(w.root, "www/.nyra-deleted-*")); len(left) == 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Error("the files were moved but not deleted")
}

// Con l'nginx di sistema i siti non hanno un utente: l'accesso non si può dare.
func TestSiteSSHNeedsManagedNginx(t *testing.T) {
	t.Parallel()
	w := startSites(t)
	w.warning(t, "site.create", object{"domain": "a.test", "kind": "static"}, "")
	got := w.ok(t, "viewer", "site.ssh.get", object{"domain": "a.test"}).(object)
	if message, _ := got["message"].(string); got["supported"] != false || message == "" || len(got["keys"].([]any)) != 0 {
		t.Errorf("unexpected answer: %v", got)
	}
	add := object{"domain": "a.test", "name": "x"}
	w.fails(t, "admin", "site.ssh.key.add", add, "SSH")
	w.fails(t, "operator", "site.ssh.key.add", add, "requires the admin role")
	add["publicKey"] = "ssh-ed25519 AAAA\ncommand=\"x\" ssh-ed25519 AAAA"
	w.fails(t, "admin", "site.ssh.key.add", add, "invalid request")
}

func TestSiteSFTPNeedsManagedNginx(t *testing.T) {
	t.Parallel()
	w := startSites(t)
	w.warning(t, "site.create", object{"domain": "a.test", "kind": "static"}, "")
	got := w.ok(t, "viewer", "site.sftp.list", object{"domain": "a.test"}).(object)
	if message, _ := got["message"].(string); got["supported"] != false || message == "" || len(got["accounts"].([]any)) != 0 {
		t.Errorf("unexpected answer: %v", got)
	}
	payload := func(key string, value any) object {
		out := object{"domain": "a.test", "username": "mario", "folder": "", "password": "abbastanza lunga"}
		out[key] = value
		return out
	}
	w.fails(t, "admin", "site.sftp.create", payload("folder", ""), "SSH")
	w.fails(t, "operator", "site.sftp.create", payload("folder", ""), "requires the admin role")
	w.fails(t, "operator", "site.ftps.install", object{}, "requires the admin role")
	w.fails(t, "admin", "site.ftps.install", object{}, "SSH")
	w.fails(t, "operator", "site.ftps.certificate", object{"domain": nil}, "requires the admin role")
	w.fails(t, "admin", "site.ftps.certificate", object{"domain": "a.test"}, "non ha un certificato")
	w.fails(t, "operator", "site.sftp.update", object{"domain": "a.test", "username": "mario", "folder": "", "enabled": false, "ftps": false}, "requires the admin role")
	w.fails(t, "operator", "site.sftp.delete", object{"domain": "a.test", "username": "mario"}, "requires the admin role")
	w.fails(t, "admin", "site.sftp.delete", object{"domain": "a.test", "username": "mario"}, "non trovato")
	for _, name := range []string{"", "ab", "Mario", "1mario", "-mario", "a b c", "mario:x", "../mario", "mario\nroot", strings.Repeat("a", 33)} {
		w.fails(t, "admin", "site.sftp.create", payload("username", name), "invalid request")
	}
	for _, password := range []string{"corta", "con\nun a capo dentro", strings.Repeat("a", 129)} {
		w.fails(t, "admin", "site.sftp.create", payload("password", password), "invalid request")
	}
	for _, folder := range []string{"..", "../b.test", "a/../..", "/etc", "a b", "a%h"} {
		w.fails(t, "admin", "site.sftp.create", payload("folder", folder), "invalid request")
	}
}

func TestSiteDatabases(t *testing.T) {
	t.Parallel()
	w := startSites(t, "NYRA_PKG_SIMULATE=1", "NYRA_HOME="+t.TempDir())
	const id = "mariadb@10.11"
	link := func(name string) object { return object{"domain": "a.test", "instanceId": id, "name": name} }
	linked := func(want ...string) {
		t.Helper()
		got := []string{}
		for _, item := range w.site(t, "a.test")["databases"].([]any) {
			if item.(object)["instanceId"] != id {
				t.Errorf("unexpected link: %v", item)
			}
			got = append(got, item.(object)["name"].(string))
		}
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("want databases %v, got %v", want, got)
		}
	}
	w.fails(t, "admin", "site.database.link", link("uno"), "sito non trovato")
	w.warning(t, "site.create", object{"domain": "a.test", "kind": "static"}, "")
	w.fails(t, "admin", "site.database.link", link("uno"), "non esiste")
	for _, name := range []string{"uno", "due"} {
		w.ok(t, "admin", "db.database.create", object{"instanceId": id, "name": name})
		w.ok(t, "admin", "site.database.link", link(name))
	}
	w.ok(t, "admin", "site.database.link", link("uno")) // due volte non lo raddoppia
	linked("uno", "due")

	// salvare le impostazioni del sito non perde i collegamenti
	w.warning(t, "site.update", object{"domain": "a.test", "kind": "proxy", "proxyPort": 3000}, "")
	linked("uno", "due")
	// si scollega anche ciò che non esiste più
	w.ok(t, "admin", "site.database.unlink", link("uno"))
	w.ok(t, "admin", "site.database.unlink", link("mai-visto"))
	linked("due")

	redis := link("0")
	redis["instanceId"] = "redis@8.0"
	w.fails(t, "admin", "site.database.link", redis, "invalid request")
	for _, opType := range []string{"site.database.link", "site.database.unlink"} {
		w.fails(t, "operator", opType, link("due"), "requires the admin role")
	}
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
	w.conf(t, "p.test", fmt.Sprintf(header, "p.test", "p.test")+hidden+`    root ROOT/www/p.test;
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

func TestSitePublicDirAndRewrite(t *testing.T) {
	t.Parallel()
	w := startSites(t)
	has := func(domain string, wanted bool, texts ...string) {
		t.Helper()
		content, err := os.ReadFile(filepath.Join(w.root, "sites", domain, "nginx.conf"))
		must(t, err)
		for _, text := range texts {
			if strings.Contains(string(content), text) != wanted {
				t.Errorf("%s: %q present: %v\n%s", domain, text, !wanted, content)
			}
		}
	}
	laravel := object{"domain": "l.test", "kind": "php", "phpVersion": "8.3", "publicDir": "public"}
	w.warning(t, "site.create", laravel, "")
	has("l.test", true, "root "+w.root+"/www/l.test/public;", "/index.php?$query_string")
	if _, err := os.Stat(filepath.Join(w.root, "www/l.test/public/index.html")); err != nil {
		t.Error(err)
	}
	w.missing(t, "www/l.test/index.html")
	if site := w.site(t, "l.test"); site["publicDir"] != "public" || site["root"] != w.root+"/www/l.test" {
		t.Errorf("unexpected site: %v", site)
	}

	laravel["publicDir"] = "web"
	w.fails(t, "admin", "site.update", laravel, "non c'è")
	must(t, os.MkdirAll(filepath.Join(w.root, "www/l.test/releases/1/public"), 0o755))
	must(t, os.Symlink("releases/1", filepath.Join(w.root, "www/l.test/current")))
	must(t, os.MkdirAll(filepath.Join(w.root, "outside"), 0o755))
	must(t, os.Symlink(filepath.Join(w.root, "outside"), filepath.Join(w.root, "www/l.test/out")))
	laravel["publicDir"] = "out"
	w.fails(t, "admin", "site.update", laravel, "fuori dal sito")
	laravel["publicDir"] = "current/public"
	w.warning(t, "site.update", laravel, "")
	has("l.test", true, "/www/l.test/current/public;")

	laravel["rewrite"] = "prestashop"
	w.warning(t, "site.update", laravel, "")
	has("l.test", true, `rewrite ^/(\d)(\d)(?<size>-[\w-]+)?/.+\.(?<ext>jpe?g|png|webp|avif)$ /img/p/$1/$2/$1$2$size.$ext last;`, "/$admin/index.php")
	laravel["rewrite"] = "wordpress"
	w.warning(t, "site.update", laravel, "")
	has("l.test", true, "wp-content/uploads")
	laravel["rewrite"] = "none"
	w.warning(t, "site.update", laravel, "")
	has("l.test", false, "$query_string")
	laravel["rewrite"] = "spa" // solo per i siti statici
	w.warning(t, "site.update", laravel, "")
	has("l.test", true, "/index.php?$query_string")

	for rewrite, want := range map[string]string{"spa": "$uri $uri/ /index.html;", "html": "$uri $uri.html $uri/ =404;"} {
		w.warning(t, "site.create", object{"domain": rewrite + ".test", "kind": "static", "rewrite": rewrite}, "")
		has(rewrite+".test", true, want)
	}
	w.warning(t, "site.create", object{"domain": "p.test", "kind": "proxy", "proxyPort": 3000, "publicDir": "public", "rewrite": "spa"}, "")
	if site := w.site(t, "p.test"); site["publicDir"] != "" || site["rewrite"] != "default" {
		t.Errorf("a proxy has no files: %v", site)
	}
	has("p.test", false, "deny all")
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
		"public dir outside":  {"domain": "x.test", "kind": "static", "publicDir": "../y"},
		"absolute public dir": {"domain": "x.test", "kind": "static", "publicDir": "/etc"},
		"hidden public dir":   {"domain": "x.test", "kind": "static", "publicDir": "a/.git"},
		"directive in dir":    {"domain": "x.test", "kind": "static", "publicDir": "a;b"},
		"unknown rewrite":     {"domain": "x.test", "kind": "static", "rewrite": "x"},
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
    access_log ROOT/sites/a.test/logs/access.log FORMAT;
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

func TestSiteSelfSigned(t *testing.T) {
	t.Parallel()
	w := startSites(t, "NYRA_HOME="+t.TempDir())
	if ca := w.ok(t, "viewer", "site.ca", object{}).(object)["certificate"].(string); !strings.HasPrefix(ca, "-----BEGIN CERTIFICATE-----") || strings.Contains(ca, "PRIVATE") {
		t.Errorf("unexpected CA: %s", ca)
	}
	settings := object{"domain": "a.test", "kind": "static",
		"ssl": object{"mode": "selfsigned", "certPath": "/etc/passwd", "keyPath": "/etc/passwd", "redirectHttp": true}}
	w.warning(t, "site.create", settings, "")
	path := filepath.Join(w.root, "sites/a.test/selfsigned.pem")
	info, err := os.Stat(path)
	must(t, err)
	if info.Mode().Perm() != 0o600 {
		t.Errorf("the key can be read by others: %v", info.Mode())
	}
	conf, err := os.ReadFile(filepath.Join(w.root, "sites/a.test/nginx.conf"))
	must(t, err)
	if !strings.Contains(string(conf), "ssl_certificate "+path+";") || !strings.Contains(string(conf), "ssl_certificate_key "+path+";") {
		t.Errorf("unexpected configuration:\n%s", conf)
	}
	if site := w.site(t, "a.test"); site["certificateReady"] != true || site["certificateExpiresAt"] == nil {
		t.Errorf("unexpected site: %v", site)
	}
	before, err := os.ReadFile(path)
	must(t, err)
	w.warning(t, "site.update", settings, "")
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Error("saving again replaced the certificate")
	}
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
