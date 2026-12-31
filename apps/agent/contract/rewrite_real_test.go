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

// TestRewriteReal prova cartella pubblica e regole di riscrittura con i server
// veri. NYRA_TEST_REWRITE=1, solo come root in una macchina usa e getta.
func TestRewriteReal(t *testing.T) {
	if os.Getenv("NYRA_TEST_REWRITE") != "1" {
		t.Skip("set NYRA_TEST_REWRITE=1 in a disposable machine")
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
		version := f.ok(t, "viewer", "stack.versions", object{"app": app}).(object)["versions"].([]any)[0].(object)
		f.succeed(t, "stack.install", object{"app": app, "version": version["version"]})
		return version["series"].(string)
	}
	client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{
		DisableKeepAlives: true,
		Dial:              func(string, string) (net.Conn, error) { return net.Dial("tcp", "127.0.0.1:80") },
	}}
	get := func(url string) (int, string) {
		response, err := client.Get("http://" + url)
		if err != nil {
			return 0, err.Error()
		}
		defer response.Body.Close()
		body, _ := io.ReadAll(response.Body)
		return response.StatusCode, strings.TrimSpace(string(body))
	}
	// il reload è graduale: per un attimo risponde ancora la configurazione vecchia
	expect := func(url string, status int, body string) {
		t.Helper()
		var gotStatus int
		var got string
		for range 25 {
			if gotStatus, got = get(url); gotStatus == status && (body == "" || got == body) {
				return
			}
			time.Sleep(200 * time.Millisecond)
		}
		t.Errorf("%s: want %d %q, got %d %q", url, status, body, gotStatus, got)
	}
	hides := func(url, secret string) {
		t.Helper()
		if status, body := get(url); strings.Contains(body, secret) || status == 0 {
			t.Errorf("%s exposes the file: %d %s", url, status, body)
		}
	}

	for _, app := range []string{"nginx", "apache", "openlitespeed"} {
		install(app)
	}
	php := install("php")
	f.ok(t, "admin", "site.create", object{"domain": "other.test", "kind": "static"})
	shell("mkdir /nyra/www/other.test/private && echo SECRET | tee /nyra/www/other.test/private/s.txt /nyra/www/other.test/s.txt")
	shell("chown -R --reference=/nyra/www/other.test /nyra/www/other.test/*")

	const script = `<?php echo "front ", $_SERVER["REQUEST_URI"], " ", basename(__DIR__), " ", $_GET["x"] ?? "";`
	const htaccess = "RewriteEngine On\nRewriteCond %{REQUEST_FILENAME} !-f\nRewriteCond %{REQUEST_FILENAME} !-d\nRewriteRule ^ index.php [L]\n"
	for _, engine := range []string{"nginx", "apache"} {
		domain, settings := engine+".test", object{"domain": engine + ".test", "kind": "php", "phpVersion": php, "engine": engine, "publicDir": "public"}
		root := "/nyra/www/" + domain
		own := "chown -hR --reference=" + root + " " + root + "/*"
		f.ok(t, "admin", "site.create", settings)
		expect(domain+"/", 200, "")
		if status, body := get(domain + "/"); status != 200 || !strings.Contains(body, "Il sito è attivo") {
			t.Errorf("%s: placeholder: %d %s", domain, status, body)
		}
		must(t, os.WriteFile(root+"/public/index.php", []byte(script), 0o644))
		must(t, os.WriteFile(root+"/public/.htaccess", []byte(htaccess), 0o644))
		must(t, os.WriteFile(root+"/public/a.css", []byte("css"), 0o644))
		must(t, os.WriteFile(root+"/public/.env", []byte("SECRET"), 0o644))
		must(t, os.WriteFile(root+"/.env", []byte("SECRET"), 0o644))
		must(t, os.WriteFile(root+"/composer.json", []byte("SECRET"), 0o644))
		shell("rm " + root + "/public/index.html; ln -s ../../other.test/private " + root + "/public/link; ln -s ../../other.test/s.txt " + root + "/public/link.txt; " + own + "; chown --reference=" + root + " " + root + "/.env " + root + "/public/.[eh]*")
		expect(domain+"/", 200, "front / public")
		expect(domain+"/blog/post?x=1", 200, "front /blog/post?x=1 public 1")
		expect(domain+"/a.css", 200, "css")
		expect(domain+"/.env", 403, "")
		for _, path := range []string{"/composer.json", "/../.env", "/..%2f.env", "/%2e%2e/composer.json", "/link/s.txt", "/link.txt"} {
			hides(domain+path, "SECRET")
		}

		// i rilasci con un collegamento
		shell("mkdir -p " + root + "/releases/1 && cp -r " + root + "/public " + root + "/releases/1/public && ln -s releases/1 " + root + "/current && " + own)
		settings["publicDir"] = "current/public"
		f.ok(t, "admin", "site.update", settings)
		expect(domain+"/a.css", 200, "css")
		expect(domain+"/x/y", 200, "front /x/y public")

		// il sito fa puntare la sua cartella pubblica a un altro sito
		for _, target := range []string{"../other.test", "/nyra/www/other.test", "/etc"} {
			shell("rm -r " + root + "/current; mkdir -p " + root + "/current; ln -s " + map[bool]string{true: "../" + target, false: target}[strings.HasPrefix(target, "..")] + " " + root + "/current/public; " + own)
			f.fails(t, "admin", "site.update", settings, "fuori dal sito")
			for _, path := range []string{"/s.txt", "/private/s.txt"} {
				hides(domain+path, "SECRET")
			}
			if engine == "nginx" { // Apache gira come il sito, che /etc/passwd lo legge già da PHP
				hides(domain+"/passwd", "root:")
			}
		}
		// anche dopo che il server l'ha riletta
		shell("rm " + root + "/current/public && ln -s ../../other.test " + root + "/current/public && " + own)
		if engine != "nginx" && !(engine == "apache" && onRHEL()) {
			f.ok(t, "operator", "stack.service", object{"app": engine, "series": f.stack(t, engine)["series"], "action": "restart"})
		}
		f.ok(t, "admin", "site.update", object{"domain": "other.test", "kind": "static"})
		time.Sleep(2 * time.Second)
		hides(domain+"/s.txt", "SECRET")

		// senza la cartella pubblica gli altri siti continuano a funzionare
		shell("rm -r " + root + "/current")
		f.ok(t, "admin", "site.create", object{"domain": engine + "2.test", "kind": "static", "engine": engine})
		expect(engine+"2.test/", 200, "")
		settings["publicDir"] = "public"
		f.ok(t, "admin", "site.update", settings)
		expect(domain+"/a.css", 200, "css")
	}

	// OpenLiteSpeed non controlla la cartella radice: niente cartella pubblica
	for _, item := range f.ok(t, "viewer", "stack.versions", object{"app": "lsphp"}).(object)["versions"].([]any) {
		if version := item.(object); version["series"] == php {
			f.succeed(t, "stack.install", object{"app": "lsphp", "version": version["version"]})
		}
	}
	lite := object{"domain": "lite.test", "kind": "php", "phpVersion": php, "engine": "openlitespeed", "publicDir": "public"}
	f.fails(t, "admin", "site.create", lite, "OpenLiteSpeed")
	delete(lite, "publicDir")
	f.ok(t, "admin", "site.create", lite)
	expect("lite.test/", 200, "")
	expect("lite.test/.env", 403, "")

	site := func(domain, kind, rewrite string, files map[string]string) {
		t.Helper()
		settings := object{"domain": domain, "kind": kind, "rewrite": rewrite}
		if kind == "php" {
			settings["phpVersion"] = php
		}
		root := "/nyra/www/" + domain
		for name, content := range files {
			shell("mkdir -p $(dirname " + root + "/" + name + ")")
			must(t, os.WriteFile(root+"/"+name, []byte(content), 0o644))
		}
		f.ok(t, "admin", "site.create", settings)
	}
	const name = `<?php echo basename(__DIR__), "/", basename(__FILE__), " ", $_SERVER["REQUEST_URI"], " ", $_GET["url"] ?? "";`
	site("wp.test", "php", "wordpress", map[string]string{"index.php": name, "wp-admin/index.php": name, "wp-content/uploads/2026/x.php": name, "wp-content/uploads/a.jpg": "jpg"})
	expect("wp.test/2026/post/", 200, "wp.test/index.php /2026/post/")
	expect("wp.test/wp-admin/", 200, "wp-admin/index.php /wp-admin/")
	expect("wp.test/wp-content/uploads/a.jpg", 200, "jpg")
	expect("wp.test/wp-content/uploads/2026/x.php", 403, "")

	site("ps.test", "php", "prestashop", map[string]string{
		"index.php": name, "admin12ab/index.php": name, "admin12ab/ajax.php": name, "admin12ab/t.css": "css", "webservice/dispatcher.php": name,
		"img/p/7/7.jpg": "p7", "img/p/1/2/123-x.txt": "", "img/p/1/2/3/123-home_default.webp": "p123", "img/p/1/2/3/4/5/6/7/8/12345678.jpg": "p8",
		"img/c/4-cat.jpg": "c4", "img/x.php": name, "app/config/parameters.php": name, "modules/a/vendor/x.php": name, "modules/a/a.js": "js", "x.log": "SECRET",
	})
	expect("ps.test/7/scarpa.jpg", 200, "p7")
	expect("ps.test/123-home_default/scarpa-rossa.webp", 200, "p123")
	expect("ps.test/12345678/x.jpg", 200, "p8")
	expect("ps.test/c/4-cat/scarpe.jpg", 200, "c4")
	expect("ps.test/12-scarpe?page=2", 200, "ps.test/index.php /12-scarpe?page=2")
	expect("ps.test/api/products/1", 200, "webservice/dispatcher.php /api/products/1 products/1")
	expect("ps.test/admin12ab/", 200, "admin12ab/index.php /admin12ab/")
	expect("ps.test/admin12ab/index.php/sell/orders/?a=1", 200, "admin12ab/index.php /admin12ab/index.php/sell/orders/?a=1")
	expect("ps.test/admin12ab/ajax.php", 200, "admin12ab/ajax.php /admin12ab/ajax.php")
	expect("ps.test/admin12ab/t.css", 200, "css")
	expect("ps.test/modules/a/a.js", 200, "js")
	for _, path := range []string{"img/x.php", "app/config/parameters.php", "modules/a/vendor/x.php", "x.log"} {
		expect("ps.test/"+path, 403, "")
	}

	site("none.test", "php", "none", map[string]string{"index.php": name})
	expect("none.test/", 200, "none.test/index.php /")
	expect("none.test/x", 404, "")
	site("spa.test", "static", "spa", map[string]string{"index.html": "app", "a.js": "js"})
	expect("spa.test/utenti/3", 200, "app")
	expect("spa.test/a.js", 200, "js")
	site("html.test", "static", "html", map[string]string{"index.html": "home", "contatti.html": "contatti", "blog/index.html": "blog", ".well-known/x.json": "{}"})
	expect("html.test/contatti", 200, "contatti")
	expect("html.test/blog/", 200, "blog")
	expect("html.test/x", 404, "")
	expect("html.test/.well-known/x.json", 200, "{}")
}
