//go:build !windows

package contract

import (
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// editConfig applica una modifica; con failure vuoto deve riuscire, altrimenti
// deve restare il file di prima.
func (f filesystem) editConfig(t *testing.T, app, series, name string, change func(string) string, failure string) string {
	t.Helper()
	file := f.config(t, app, series, name)
	started := f.ok(t, "admin", "stack.config.write", object{"app": app, "series": series, "name": name,
		"content": change(file["content"].(string)), "version": file["version"]}).(object)
	job := f.waitJob(t, "stack.job", started["jobId"])
	after := f.config(t, app, series, name)["content"]
	message, _ := job["error"].(string)
	if failure == "" && job["state"] != "success" || failure != "" && !strings.Contains(message, failure) {
		t.Errorf("%s %s: want %q, got %v", app, name, failure, job)
	}
	if failure != "" && after != file["content"] {
		t.Errorf("%s %s: the previous file should be back", app, name)
	}
	return message + job["log"].(string)
}

func appended(text string) func(string) string {
	return func(old string) string { return old + "\n" + text + "\n" }
}

// TestConfigAppsReal prova una modifica giusta e una sbagliata nelle app che
// TestConfigReal non installa. NYRA_TEST_CONFIG_APPS le elenca, ad esempio
// "openlitespeed,mysql,mongodb".
func TestConfigAppsReal(t *testing.T) {
	apps := os.Getenv("NYRA_TEST_CONFIG_APPS")
	if apps == "" {
		t.Skip("set NYRA_TEST_CONFIG_APPS in a disposable machine")
	}
	f := startDocker(t)
	cases := map[string][3]string{ // file, modifica valida, modifica sbagliata
		"openlitespeed": {"httpd_config.conf", "# prova", "listener rotto {\n  address non-valido"},
		"mysql":         {"my.cnf", "[mysqld]\nmax_connections = 77", "[mysqld]\ninventata = 1"},
		"mongodb":       {"mongod.conf", "# prova", "inventata: 1"},
	}
	for app := range strings.SplitSeq(apps, ",") {
		version := f.ok(t, "viewer", "stack.versions", object{"app": app}).(object)["versions"].([]any)[0].(object)
		f.succeed(t, "stack.install", object{"app": app, "version": version["version"]})
		series, c := version["series"].(string), cases[app]
		f.editConfig(t, app, series, c[0], appended(c[1]), "")
		if app == "openlitespeed" { // accetta anche ciò che non conosce: almeno si deve sapere
			if out := f.editConfig(t, app, series, c[0], appended("inventata 1"), ""); !strings.Contains(out, "attenzione: ") {
				t.Errorf("the warning is missing: %s", out)
			}
		}
		t.Log(f.editConfig(t, app, series, c[0], appended(c[2]), "configurazione di prima"))
		instance := find(f.ok(t, "viewer", "stack.list", object{}).(object), "instances", "app", app)
		if instance["serviceState"] != "active" {
			t.Errorf("%s is %v", app, instance["serviceState"])
		}
	}
}

// TestConfigReal modifica le configurazioni di app e siti veri e salva e
// ripristina i file di un sito. NYRA_TEST_CONFIG=1, solo come root in una
// macchina usa e getta con systemd: installa openssh-server, nginx, Apache, PHP,
// Node.js, Redis e MariaDB.
func TestConfigReal(t *testing.T) {
	if os.Getenv("NYRA_TEST_CONFIG") != "1" {
		t.Skip("set NYRA_TEST_CONFIG=1 in a disposable machine")
	}
	f := startDocker(t)
	shell := func(script string) string {
		t.Helper()
		out, err := exec.Command("sh", "-c", script).CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", script, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	install := func(app string) string {
		t.Helper()
		for _, item := range f.ok(t, "viewer", "stack.versions", object{"app": app}).(object)["versions"].([]any) {
			if version := item.(object); version["support"] == "stable" || version["support"] == "lts" {
				f.succeed(t, "stack.install", object{"app": app, "version": version["version"]})
				return version["series"].(string)
			}
		}
		t.Fatalf("no version of %s", app)
		return ""
	}
	client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{
		DisableKeepAlives: true,
		Dial:              func(string, string) (net.Conn, error) { return net.Dial("tcp", "127.0.0.1:80") },
	}}
	expect := func(url string, status int, body string) {
		t.Helper()
		got, gotStatus := "", 0
		for range 40 {
			if response, err := client.Get("http://" + url); err == nil {
				content, _ := io.ReadAll(response.Body)
				response.Body.Close()
				got, gotStatus = strings.TrimSpace(string(content)), response.StatusCode
				if gotStatus == status && (body == "" || got == body) {
					return
				}
			}
			time.Sleep(200 * time.Millisecond)
		}
		t.Errorf("%s: want %d %q, got %d %q", url, status, body, gotStatus, got)
	}
	active := func(service string) {
		t.Helper()
		if state := shell("systemctl is-active " + service + " || true"); state != "active" {
			t.Errorf("%s is %s", service, state)
		}
	}
	edit := func(app, series, name string, change func(string) string, failure string) string {
		t.Helper()
		return f.editConfig(t, app, series, name, change, failure)
	}

	shell("command -v sshd || (apt-get update && apt-get install -y --no-install-recommends openssh-server)")
	shell("systemctl start ssh")
	nginx, apache, php, node := install("nginx"), install("apache"), install("php"), install("node")
	f.ok(t, "admin", "site.create", object{"domain": "a.test", "kind": "php", "phpVersion": php})
	const root = "/nyra/www/a.test"
	write := func(name, content string) {
		t.Helper()
		must(t, os.WriteFile(root+"/"+name, []byte(content), 0o644))
		shell("chown --reference=" + root + " " + root + "/" + name)
	}
	write("index.php", `<?php echo ini_get("memory_limit"), " ", ini_get("upload_max_filesize");`)
	expect("a.test/", 200, "128M 128M")

	// ---------------------------------------------------- web server e PHP
	edit("php", php, "php.ini", appended("memory_limit = 300M"), "")
	expect("a.test/", 200, "300M 128M")
	edit("php", php, "php-fpm.conf", appended("[rotto]\npm = boh"), "configurazione di prima")
	expect("a.test/", 200, "300M 128M")
	edit("nginx", nginx, "nginx.conf", func(old string) string {
		return strings.Replace(old, "http {", "http {\n    add_header X-Prova si;", 1)
	}, "")
	if got := shell(`sleep 1; bash -c 'exec 3<>/dev/tcp/127.0.0.1/80; printf "GET / HTTP/1.0\r\nHost: a.test\r\n\r\n" >&3; cat <&3'`); !strings.Contains(got, "X-Prova: si") {
		t.Errorf("nginx.conf is not in use: %s", got)
	}
	if out := edit("nginx", nginx, "nginx.conf", appended("direttiva_inventata si;"), "configurazione di prima"); !strings.Contains(out, "direttiva_inventata") {
		t.Errorf("the reason is missing: %s", out)
	}
	file := f.config(t, "nginx", nginx, "nginx.conf")
	f.fails(t, "admin", "stack.config.write", object{"app": "nginx", "series": nginx, "name": "nginx.conf", "version": file["version"],
		"content": "events {}\nhttp {}\n"}, "tutti i siti")
	edit("apache", apache, "httpd.conf", appended("Timeout 77"), "")
	edit("apache", apache, "httpd.conf", appended("Inventata si"), "configurazione di prima")
	active("nyra-nginx")
	active("nyra-apache")
	active("nyra-php@" + php)
	expect("a.test/", 200, "300M 128M")

	// ----------------------------------------------------------- database
	redis, mariadb := install("redis"), install("mariadb")
	ask := func() string {
		return shell("/nyra/server/mariadb/" + mariadb + "/current/usr/bin/mariadb --no-defaults -uroot -NB --socket=/run/nyra-mariadb-" + mariadb +
			"/mariadb.sock -e 'select @@max_connections'")
	}
	edit("mariadb", mariadb, "my.cnf", appended("[mysqld]\nmax_connections = 77"), "")
	edit("mariadb", mariadb, "my.cnf", appended("[mysqld]\ninventata = 1"), "configurazione di prima")
	active("nyra-mariadb@" + mariadb)
	if got := ask(); got != "77" {
		t.Errorf("max_connections is %s", got)
	}
	permissions := shell("stat -c '%a %U %G' /nyra/etc/redis/" + redis + "/redis.conf")
	edit("redis", redis, "redis.conf", appended("maxmemory 64mb"), "")
	edit("redis", redis, "redis.conf", appended("inventata si"), "configurazione di prima")
	active("nyra-redis@" + redis)
	if got := shell("stat -c '%a %U %G' /nyra/etc/redis/" + redis + "/redis.conf"); got != permissions || !strings.HasPrefix(got, "640 root") {
		t.Errorf("redis.conf contains a password: %s, was %s", got, permissions)
	}
	if got := shell("stat -c '%a %U' /nyra/etc/redis/" + redis + "/redis.conf.previous"); got != "600 root" {
		t.Errorf("so does its copy: %s", got)
	}
	// un servizio fermo non parte da solo; uno in errore sì, appena la configurazione è a posto
	f.ok(t, "operator", "stack.service", object{"app": "redis", "series": redis, "action": "stop"})
	edit("redis", redis, "redis.conf", appended("maxmemory 65mb"), "")
	if state := shell("systemctl is-active nyra-redis@" + redis + " || true"); state != "inactive" {
		t.Errorf("a stopped service should stay stopped: %s", state)
	}
	shell("echo 'rotta si' >> /nyra/etc/redis/" + redis + "/redis.conf; systemctl start nyra-redis@" + redis + " || true; sleep 1")
	edit("redis", redis, "redis.conf", func(old string) string { return strings.Replace(old, "rotta si\n", "", 1) }, "")
	active("nyra-redis@" + redis)

	// -------------------------------------------------------------- siti
	config := func(name, content string) object {
		return object{"domain": "a.test", "name": name, "content": content}
	}
	f.ok(t, "admin", "site.config.write", config("nginx", "location = /prova { default_type text/plain; return 200 ok; }"))
	expect("a.test/prova", 200, "ok")
	f.fails(t, "admin", "site.config.write", config("nginx", "inventata si;"), "custom.conf:1")
	f.fails(t, "admin", "site.config.write", config("nginx", "}\nserver {\n listen 81;"), `unexpected "}"`)
	expect("a.test/prova", 200, "ok")
	f.ok(t, "admin", "site.config.write", config("php", "php_value[memory_limit] = 512M\npm.max_children = 3"))
	expect("a.test/", 200, "512M 128M")
	f.fails(t, "admin", "site.config.write", config("php", "user = root"), "non si può usare")
	f.fails(t, "admin", "site.config.write", config("php", "pm = boh"), "PHP")
	expect("a.test/", 200, "512M 128M")
	f.ok(t, "admin", "site.config.write", config("php", ""))
	expect("a.test/", 200, "300M 128M")

	// ----------------------------------------------------- file del sito
	f.ok(t, "admin", "site.create", object{"domain": "b.test", "kind": "node", "nodeVersion": node, "startCommand": "node server.js"})
	f.ok(t, "admin", "site.ssh.key.add", object{"domain": "a.test", "name": "prova"})
	owner := shell("stat -c %U " + root)
	write("dati.txt", "prima")
	shell("ln -s /etc/shadow " + root + "/fuga; mkfifo " + root + "/pipe; mkdir -m 700 " + root + "/privata; touch " + root + "/privata/x")
	shell("cp /bin/true " + root + "/suid; chmod 4755 " + root + "/suid; chown -hR --reference=" + root + " " + root + "/*; chmod 4755 " + root + "/suid")
	for _, domain := range []string{"a.test", "b.test"} {
		f.succeed(t, "db.backup.create", object{"instanceId": "files@" + domain})
	}
	backupOf := func(domain string) any { return find(object{"b": f.backups(t)}, "b", "series", domain)["id"] }
	first := backupOf("a.test")
	if got := shell("tar -tzf /nyra/backups/files/a.test/*_manual.tar.gz | sort | tr '\\n' ' '"); got != "dati.txt fuga index.html index.php privata/ privata/x suid" {
		t.Errorf("unexpected archive: %s", got)
	}
	write("dati.txt", "dopo")
	write("nuovo.txt", "x")
	f.succeed(t, "db.backup.restore", object{"id": first, "instanceId": "files@a.test"})
	if got := shell("cat " + root + "/dati.txt; echo; ls " + root + " | tr '\\n' ' '"); got != "prima\ndati.txt fuga index.html index.php privata suid" {
		t.Errorf("unexpected files: %s", got)
	}
	if got := shell("stat -c '%a %U %G' " + root + "; stat -c '%a %U %G' " + root + "/suid " + root + "/privata; find " + root + " ! -user " + owner); got !=
		"750 "+owner+" nyra-www\n755 "+owner+" "+owner+"\n700 "+owner+" "+owner {
		t.Errorf("unexpected owners: %s", got)
	}
	if got := shell("cat /nyra/jail/" + owner + root + "/dati.txt; echo; stat -c %U /etc/shadow"); got != "prima\nroot" {
		t.Errorf("the jail should see the restored files: %s", got)
	}
	expect("a.test/", 200, "300M 128M")

	// l'app riparte sulla cartella nuova
	pid := shell("systemctl show -p MainPID --value nyra-app-b.test 2>/dev/null; pgrep -f 'node server.js' | head -1")
	f.succeed(t, "db.backup.restore", object{"id": backupOf("b.test"), "instanceId": "files@b.test"})
	expect("b.test/", 200, "")
	if now := shell("systemctl show -p MainPID --value nyra-app-b.test 2>/dev/null; pgrep -f 'node server.js' | head -1"); now == pid {
		t.Errorf("the app should have been restarted: %s", now)
	}
	// da un sito PHP a uno Node: i file diventano di chi li riceve
	time.Sleep(1100 * time.Millisecond) // il nome di un backup arriva ai secondi
	f.succeed(t, "db.backup.restore", object{"id": first, "instanceId": "files@b.test"})
	if got := shell("find /nyra/www/b.test ! -user $(stat -c %U /nyra/www/b.test); stat -c %U /nyra/www/b.test/dati.txt"); got == owner || strings.Contains(got, "\n") {
		t.Errorf("wrong owners in the other site: %s", got)
	}
	if got := shell("ls -A /nyra/www"); got != "a.test\nb.test" {
		time.Sleep(2 * time.Second) // i file sostituiti si eliminano in background
		if got = shell("ls -A /nyra/www"); got != "a.test\nb.test" {
			t.Errorf("leftovers: %s", got)
		}
	}
}
