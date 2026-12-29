package contract

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// installFrankenPHP toglie FrankenPHP alla fine solo se non c'era già.
func installFrankenPHP(t *testing.T, f filesystem, series string) {
	t.Helper()
	if _, err := os.Stat("/nyra/server/frankenphp/" + series + "/current"); os.IsNotExist(err) {
		version := ""
		for _, item := range f.ok(t, "viewer", "stack.versions", object{"app": "frankenphp"}).(object)["versions"].([]any) {
			if item.(object)["series"] == series {
				version = item.(object)["version"].(string)
			}
		}
		f.succeed(t, "stack.install", object{"app": "frankenphp", "version": version})
		t.Cleanup(func() {
			f.succeed(t, "stack.remove", object{"app": "frankenphp", "series": series, "deleteData": true})
		})
	}
}

// TestFrankenPHPReal installa FrankenPHP e prova un sito vero, in modalità
// classica e worker. NYRA_TEST_FRANKENPHP indica la serie di PHP ("8.5"). Come
// root, dove l'nginx di Nyra c'è già. Il sito di prova viene tolto; FrankenPHP
// solo se l'ha installato il test.
func TestFrankenPHPReal(t *testing.T) {
	series := os.Getenv("NYRA_TEST_FRANKENPHP")
	if series == "" {
		t.Skip("set NYRA_TEST_FRANKENPHP in a disposable machine")
	}
	f := startDocker(t)
	shell := func(script string) string {
		t.Helper()
		out, err := exec.Command("bash", "-c", script).CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", script, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	const domain, root = "frankenphp.test", "/nyra/www/frankenphp.test"
	installFrankenPHP(t, f, series)
	settings := func(worker string) object {
		return object{"domain": domain, "kind": "php", "phpVersion": series, "engine": "frankenphp", "publicDir": "public", "worker": worker}
	}
	if warning := f.ok(t, "admin", "site.create", settings("none")).(object)["warning"]; warning != nil {
		t.Fatalf("unexpected warning: %v", warning)
	}
	t.Cleanup(func() { f.ok(t, "admin", "site.delete", object{"domain": domain, "deleteFiles": true}) })
	user := shell("stat -c %U " + root)
	write := func(name, content string) {
		t.Helper()
		path := filepath.Join(root, name)
		must(t, os.WriteFile(path, []byte(content), 0o644))
		shell("chown " + user + ": " + path)
	}
	get := func(path string, args ...string) string {
		t.Helper()
		return shell(fmt.Sprintf("curl -s -m 20 -w '|%%{http_code}' -H 'Host: %s' %s 'http://127.0.0.1%s'", domain, strings.Join(args, " "), path))
	}
	reloaded := func() { // il reload di nginx è graduale: per un attimo il sito non c'è
		t.Helper()
		for range 30 {
			if !strings.Contains(get("/a.txt"), "|404") {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatal("nginx does not serve the site")
	}
	expect := func(got string, parts ...string) {
		t.Helper()
		for _, part := range parts {
			if !strings.Contains(got, part) {
				t.Errorf("%q is missing in %s", part, got)
			}
		}
	}
	info := `<?php $s = $_SERVER; echo implode(";", [$s["REQUEST_URI"], $s["SCRIPT_NAME"], $s["REMOTE_ADDR"], "https=" . $s["HTTPS"],
	$s["SERVER_PORT"], $s["DOCUMENT_ROOT"], posix_getpwuid(posix_geteuid())["name"], ini_get("memory_limit"), PHP_VERSION, session_save_path(),
	"post=" . strlen($_POST["a"] ?? "")]);`
	write("public/index.php", info)
	write("public/.env", "SECRET")
	write("public/a.txt", "static")
	shell("rm -f " + root + "/public/index.html")
	reloaded()

	// come con PHP-FPM, e il visitatore non può fingere un altro indirizzo
	expect(get("/un/percorso%20strano?x=1", "-H 'X-Nyra-Addr: 6.6.6.6' -H 'X-Nyra-Https: on'"), "/un/percorso%20strano?x=1;/index.php;127.0.0.1;https=;80;"+
		root+"/public;"+user+";128M;"+series+".", "/nyra/data/sites/"+user+"/sessions", "|200")
	expect(get("/", "-d a="+strings.Repeat("x", 100000)), "post=100000")
	expect(get("/a.txt"), "static|200")
	expect(get("/.env"), "|403")
	expect(get("/manca.php"), "|404")

	extensions := shell("sed -n 's/.*extension=//p' /nyra/server/frankenphp/" + series + "/current/nyra/conf.d/*.ini | wc -l")
	write("public/check.php", `<?php foreach (["mysqli", "pdo_mysql", "pdo_pgsql", "gd", "intl", "zip", "redis", "curl", "mbstring", "fileinfo", "Zend OPcache"] as $e) if (!extension_loaded($e)) echo "MISSING $e ";
	echo (new NumberFormatter("it", 1))->format(1234.5), @file_get_contents("https://www.php.net/robots.txt") ? " tls" : " notls";
	echo array_values(array_filter(glob("/nyra/www/*"), "is_readable")) == ["`+root+`"] ? " isolated" : " OPEN"; echo " php=", trim(shell_exec("curl --version 2>&1 | head -1"));`)
	got := get("/check.php")
	expect(got, " tls isolated php=curl ", "|200")
	if strings.Contains(got, "MISSING") || strings.Contains(got, "no version information") {
		t.Errorf("unexpected environment (%s extensions): %s", extensions, got)
	}
	write("public/fatal.php", `<?php throw new Exception("rotto-davvero");`)
	expect(get("/fatal.php"), "|500")
	time.Sleep(300 * time.Millisecond)
	logs := f.ok(t, "viewer", "site.logs", object{"domain": domain, "source": "engine"}).(object)["logs"].(string)
	expect(logs, "rotto-davvero")
	if strings.Contains(logs, "\x1b") || strings.Contains(logs, "blob data") {
		t.Errorf("the log is not readable: %q", logs)
	}

	// un riavvio non perde richieste: quella in corso finisce, le nuove aspettano
	write("public/slow.php", `<?php sleep(2); echo "finita", ini_get("memory_limit");`)
	slow, during := make(chan string), make(chan string)
	request := func(path string, done chan string) {
		out, _ := exec.Command("curl", "-s", "-m", "20", "-w", "|%{http_code}", "-H", "Host: "+domain, "http://127.0.0.1"+path).CombinedOutput()
		done <- string(out)
	}
	go request("/slow.php", slow)
	time.Sleep(500 * time.Millisecond)
	go func() { time.Sleep(700 * time.Millisecond); request("/", during) }()
	f.ok(t, "admin", "site.php.write", object{"domain": domain, "settings": object{"memoryMb": 300, "executionSeconds": nil,
		"uploadMb": nil, "inputVars": nil, "processes": 3, "displayErrors": nil}})
	expect(<-slow, "finita128M|200")
	expect(<-during, ";300M;", "|200")

	// i thread arrivano al limite scelto, non oltre
	write("public/one.php", `<?php sleep(1);`)
	started := time.Now()
	shell("for i in 1 2 3 4 5 6; do curl -s -m 20 -H 'Host: " + domain + "' http://127.0.0.1/one.php & done; wait")
	if elapsed := time.Since(started).Seconds(); elapsed < 1.9 || elapsed > 3.8 {
		t.Errorf("6 requests of one second on 3 threads took %.1f s", elapsed)
	}

	// worker: aspetta il suo script, poi tiene l'app in memoria
	expect(fmt.Sprint(f.ok(t, "admin", "site.update", settings("laravel")).(object)["warning"]), "octane:install")
	expect(get("/"), "|200")
	worker := `<?php $n = 0; while (frankenphp_handle_request(function () use (&$n) { echo "n=", ++$n, " V1 ", $_SERVER["REQUEST_URI"], " ", $_SERVER["REMOTE_ADDR"]; })) {}`
	write("public/frankenphp-worker.php", worker)
	restart := func() any {
		t.Helper()
		return f.ok(t, "operator", "site.app.restart", object{"domain": domain}).(object)["warning"]
	}
	if warning := restart(); warning != nil {
		t.Errorf("unexpected warning: %v", warning)
	}
	counted := ""
	for range 6 {
		counted += get("/x?y=1")
	}
	expect(counted, "V1 /x?y=1 127.0.0.1|200", "n=2 ")
	write("public/frankenphp-worker.php", strings.ReplaceAll(worker, "V1", "V2"))
	expect(get("/"), "V1") // resta in memoria finché non si riavvia
	restart()
	expect(get("/"), "V2")
	write("public/frankenphp-worker.php", `<?php throw new Exception("avvio-rotto");`)
	expect(fmt.Sprint(restart()), "non è partito", "avvio-rotto")
	write("public/frankenphp-worker.php", worker)
	restart()
	expect(get("/"), "V1")

	// spento non resta niente, e PHP-FPM non c'entra
	unit := "nyra-frankenphp-" + user
	f.ok(t, "operator", "site.toggle", object{"domain": domain, "enabled": false})
	if got := shell("systemctl list-units --all --no-legend '" + unit + "*' | wc -l; ls /run/nyra-frankenphp /etc/systemd/system | grep -c '" + user + "' || true"); got != "0\n0" {
		t.Errorf("something survives: %s", got)
	}
	f.ok(t, "operator", "site.toggle", object{"domain": domain, "enabled": true})
	reloaded()
	expect(get("/"), "V1")
	f.fails(t, "admin", "stack.remove", object{"app": "frankenphp", "series": series}, domain)
}

// TestFrankenPHPApps pubblica con Git Laravel con Octane e la demo di Symfony, e le
// prova in modalità worker. Scarica da GitHub e Packagist: serve anche
// NYRA_TEST_FRANKENPHP_APPS=1.
func TestFrankenPHPApps(t *testing.T) {
	series := os.Getenv("NYRA_TEST_FRANKENPHP")
	if series == "" || os.Getenv("NYRA_TEST_FRANKENPHP_APPS") != "1" {
		t.Skip("set NYRA_TEST_FRANKENPHP and NYRA_TEST_FRANKENPHP_APPS=1 in a disposable machine")
	}
	f := startDocker(t)
	installFrankenPHP(t, f, series)
	const composer = `php -v | head -1
curl -fsSL https://getcomposer.org/download/latest-stable/composer.phar -o /tmp/composer.phar
composer() { php /tmp/composer.phar --no-interaction --no-progress "$@"; }
`
	for _, app := range []struct{ worker, url, branch, path, want, script string }{
		{"laravel", "https://github.com/laravel/laravel.git", "", "/", "Laravel", composer + `composer require laravel/octane
[ -f .env ] || { cp .env.example .env; php artisan key:generate --force; }
touch database/database.sqlite; php artisan migrate --force
[ -f public/frankenphp-worker.php ] || php artisan octane:install --server=frankenphp
php artisan config:cache`},
		{"symfony", "https://github.com/symfony/demo.git", "main", "/en/blog/", "Symfony Demo", composer + "APP_ENV=prod composer install --no-dev --optimize-autoloader\necho APP_ENV=prod >.env.local"},
	} {
		t.Run(app.worker, func(t *testing.T) {
			domain := app.worker + "-app.test"
			f.ok(t, "admin", "site.create", object{"domain": domain, "kind": "php", "phpVersion": series, "engine": "frankenphp", "publicDir": "public", "worker": app.worker})
			t.Cleanup(func() { f.ok(t, "admin", "site.delete", object{"domain": domain, "deleteFiles": true}) })
			branch := app.branch
			if branch == "" {
				branch = f.ok(t, "admin", "site.git.refs", object{"url": app.url}).(object)["defaultBranch"].(string)
			}
			g := gitServer{filesystem: f, t: t}
			job := g.expect(g.save(object{"domain": domain, "url": app.url, "branch": branch, "deploy": true, "script": app.script})["jobId"], "success", "Riavvio l'app")
			log := job["log"].(string)
			t.Log(log[max(0, len(log)-1500):])
			if _, err := os.Stat("/nyra/www/" + domain + "/frankenphp"); err == nil {
				t.Error("Octane downloaded its own FrankenPHP")
			}
			if strings.Contains(log, "attenzione") {
				t.Error("the app did not start")
			}
			get := func() string {
				return g.shell(fmt.Sprintf("curl -s -m 20 -w '|%%{http_code} %%{time_total}' -H 'Host: %s' http://127.0.0.1%s", domain, app.path))
			}
			for range 5 {
				got := get()
				if !strings.Contains(got, app.want) || !strings.Contains(got, "|200") {
					t.Fatalf("unexpected page: %s\n%v", got, f.ok(t, "viewer", "site.logs", object{"domain": domain, "source": "engine"}))
				}
				t.Log(got[strings.LastIndex(got, "|"):])
			}
			if got := g.shell("curl -s -o /dev/null -D - -H 'Host: " + domain + "' http://127.0.0.1" + app.path); !strings.Contains(strings.ToLower(got), "content-type: text/html") {
				t.Errorf("unexpected headers: %s", got)
			}
		})
	}
}
