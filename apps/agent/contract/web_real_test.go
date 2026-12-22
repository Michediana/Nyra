package contract

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// TestWebReal installa davvero nginx, Apache, OpenLiteSpeed e due PHP sotto
// /nyra e interroga i siti. NYRA_TEST_WEB indica una versione di nginx non
// recente, poi aggiornata, e le due serie di PHP (es. "1.28.3,8.3,8.4"). Solo
// in una macchina usa e getta con systemd, come root.
func TestWebReal(t *testing.T) {
	settings := strings.Split(os.Getenv("NYRA_TEST_WEB"), ",")
	if len(settings) != 3 {
		t.Skip("set NYRA_TEST_WEB in a disposable machine")
	}
	oldNginx, phpA, phpB := settings[0], settings[1], settings[2]
	f := startDocker(t)
	shell := func(script string) string {
		t.Helper()
		out, err := exec.Command("sh", "-c", script).CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", script, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	latest := func(app, series, support string) string {
		t.Helper()
		for _, item := range f.ok(t, "viewer", "stack.versions", object{"app": app}).(object)["versions"].([]any) {
			version := item.(object)
			if (series == "" || version["series"] == series) && (support == "" || version["support"] == support) {
				return version["version"].(string)
			}
		}
		t.Fatalf("no version of %s %s", app, series)
		return ""
	}
	client := &http.Client{
		Timeout:       10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
			Dial: func(_, address string) (net.Conn, error) {
				_, port, _ := net.SplitHostPort(address)
				return net.Dial("tcp", "127.0.0.1:"+port)
			},
			DisableKeepAlives: true, // ogni richiesta deve vedere la configurazione nuova
		},
	}
	get := func(url string) (int, string, http.Header) {
		t.Helper()
		request, err := http.NewRequest("GET", url, nil)
		must(t, err)
		request.Header.Set("X-Forwarded-For", "6.6.6.6") // il visitatore può mentire
		response, err := client.Do(request)
		if err != nil {
			return 0, err.Error(), nil
		}
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		must(t, err)
		return response.StatusCode, string(body), response.Header
	}
	// il reload è graduale: per un attimo risponde ancora la configurazione vecchia
	page := func(url string, want object) {
		t.Helper()
		var status int
		var body string
		for range 30 {
			var got object
			status, body, _ = get(url)
			if json.Unmarshal([]byte(body), &got) == nil {
				matches := true
				for key, value := range want {
					matches = matches && got[key] == value
				}
				if matches {
					return
				}
			}
			time.Sleep(200 * time.Millisecond)
		}
		t.Fatalf("%s: want %v, got %d %s\n%s", url, want, status, body, shell("tail -n 8 /nyra/logs/*/*.log /nyra/logs/php/*/*.log 2>/dev/null; systemctl --no-pager status 'nyra-*' 2>&1 | tail -60"))
	}

	f.succeed(t, "stack.install", object{"app": "nginx", "version": oldNginx})
	f.fails(t, "admin", "stack.install", object{"app": "nginx", "version": latest("nginx", "", "stable")}, "già installato")
	f.fails(t, "admin", "site.create", object{"domain": "x.test", "kind": "php", "phpVersion": phpA}, "non è installato")
	f.fails(t, "admin", "site.create", object{"domain": "x.test", "kind": "static", "engine": "apache"}, "non è installato")
	for _, series := range []string{phpA, phpB} {
		f.succeed(t, "stack.install", object{"app": "php", "version": latest("php", series, "")})
	}
	for _, app := range []string{"apache", "openlitespeed"} {
		f.succeed(t, "stack.install", object{"app": app, "version": latest(app, "", "")})
	}
	for _, id := range []string{"nginx", "apache", "openlitespeed", "php@" + phpA, "php@" + phpB} {
		if got := f.stack(t, id); got == nil || got["serviceState"] != "active" {
			t.Fatalf("%s is not running: %v\n%s", id, got, shell("journalctl --no-pager -n 40 -u 'nyra-*'"))
		}
	}
	if got := shell("dpkg -l | grep -cE '^ii +(nginx|apache2|openlitespeed|php|mariadb)' || true"); got != "0" {
		t.Errorf("%s packages were installed in the system", got)
	}
	for _, series := range []string{phpA, phpB} {
		release := "/nyra/server/php/" + series + "/current"
		modules := shell("PHP_INI_SCAN_DIR=" + release + "/nyra/conf.d " + release + "/usr/bin/php" + series + " -c /nyra/etc/php/" + series + "/php.ini -m 2>&1")
		for _, name := range []string{"mysqli", "pdo_pgsql", "gd", "intl", "mbstring", "redis", "zip", "Zend OPcache", "curl", "dom"} {
			if !strings.Contains(modules, "\n"+name+"\n") {
				t.Errorf("PHP %s lacks %s", series, name)
			}
		}
		if strings.Contains(modules, "Warning") {
			t.Errorf("PHP %s: %s", series, modules)
		}
	}

	script := `<?php file_put_contents(__DIR__."/written", "x"); session_start();
echo json_encode(["v"=>PHP_MAJOR_VERSION.".".PHP_MINOR_VERSION, "uri"=>$_SERVER["REQUEST_URI"], "ip"=>$_SERVER["REMOTE_ADDR"],
"https"=>$_SERVER["HTTPS"]??"off", "written"=>is_file(__DIR__."/written"), "session"=>session_id()!=="", "server"=>strtolower(explode("/",$_SERVER["SERVER_SOFTWARE"])[0])]);`
	rules := "RewriteEngine On\nRewriteCond %{REQUEST_FILENAME} !-f\nRewriteCond %{REQUEST_FILENAME} !-d\nRewriteRule . /index.php [L]\n"
	sites := map[string][2]string{"n.test": {"nginx", phpA}, "a.test": {"apache", phpB}, "o.test": {"openlitespeed", phpA}, "o2.test": {"openlitespeed", phpB}}
	software := map[string]string{"nginx": "nginx", "apache": "apache", "openlitespeed": "litespeed"}
	for domain, site := range sites {
		root := "/nyra/www/" + domain
		must(t, os.MkdirAll(root, 0o755))
		must(t, os.WriteFile(root+"/index.php", []byte(script), 0o644))
		must(t, os.WriteFile(root+"/.htaccess", []byte(rules), 0o644))
		must(t, os.WriteFile(root+"/a.css", []byte("css"), 0o644))
		shell("chown -R nyra-www: " + root)
		warning := f.ok(t, "admin", "site.create", object{"domain": domain, "kind": "php", "engine": site[0], "phpVersion": site[1],
			"aliases": []string{"www." + domain}}).(object)["warning"]
		if warning != nil {
			t.Errorf("%s: %v", domain, warning)
		}
	}
	for domain, site := range sites {
		for _, path := range []string{"/", "/pretty/page?x=1"} {
			page("http://www."+domain+path, object{"v": site[1], "uri": path, "ip": "127.0.0.1", "https": "off",
				"written": true, "session": true, "server": software[site[0]]})
		}
		if status, body, _ := get("http://" + domain + "/a.css"); status != 200 || body != "css" {
			t.Errorf("%s static file: %d %s", domain, status, body)
		}
	}
	for _, domain := range []string{"a.test", "o.test"} {
		if status, _, _ := get("http://" + domain + "/.htaccess"); status != 403 {
			t.Errorf("%s exposes .htaccess: %d", domain, status)
		}
		// il redirect di una cartella non deve rivelare la porta interna
		shell("mkdir -p /nyra/www/" + domain + "/dir && touch /nyra/www/" + domain + "/dir/index.html")
	}
	if status, _, _ := get("http://unknown.test/"); status != 404 {
		t.Errorf("an unknown domain got %d", status)
	}

	// i siti statici passano dagli stessi server
	for _, engine := range []string{"nginx", "apache", "openlitespeed"} {
		f.ok(t, "admin", "site.create", object{"domain": "s." + engine, "kind": "static", "engine": engine})
		for range 30 {
			if _, body, _ := get("http://s." + engine + "/"); strings.Contains(body, "<h1>s."+engine+"</h1>") {
				break
			}
			time.Sleep(200 * time.Millisecond)
		}
		if status, body, _ := get("http://s." + engine + "/"); status != 200 || !strings.Contains(body, "Il sito è attivo") {
			t.Errorf("static site on %s: %d %s", engine, status, body)
		}
	}

	// HTTPS: i server dietro nginx devono saperlo
	certificate(t, "/etc/ssl/nyra-test")
	for domain, site := range sites {
		f.ok(t, "admin", "site.update", object{"domain": domain, "kind": "php", "engine": site[0], "phpVersion": site[1],
			"ssl": object{"mode": "manual", "certPath": "/etc/ssl/nyra-test.crt", "keyPath": "/etc/ssl/nyra-test.key"}})
		page("https://"+domain+"/", object{"https": "on", "ip": "127.0.0.1", "v": site[1]})
		if status, _, header := get("http://" + domain + "/x"); status != 301 || header.Get("Location") != "https://"+domain+"/x" {
			t.Errorf("%s: no redirect to HTTPS: %d %v", domain, status, header)
		}
	}
	for _, domain := range []string{"a.test", "o.test"} {
		if _, _, header := get("https://" + domain + "/dir"); header.Get("Location") != "https://"+domain+"/dir/" {
			t.Errorf("%s: wrong directory redirect: %v", domain, header.Get("Location"))
		}
	}

	// un sito passa da un server e da un PHP all'altro
	for _, choice := range [][2]string{{"apache", phpA}, {"openlitespeed", phpB}, {"nginx", phpB}} {
		f.ok(t, "admin", "site.update", object{"domain": "n.test", "kind": "php", "engine": choice[0], "phpVersion": choice[1]})
		page("http://n.test/", object{"v": choice[1], "server": software[choice[0]]})
	}
	if got := shell("grep -l n.test /nyra/etc/*/sites.conf || true"); got != "" {
		t.Errorf("n.test is still configured in %s", got)
	}

	// una configurazione non valida non ferma i siti né resta a metà
	for app, file := range map[string]string{"apache": "/nyra/etc/apache/httpd.conf", "openlitespeed": "/nyra/etc/openlitespeed/httpd_config.conf"} {
		before := shell("cat /nyra/etc/" + app + "/sites.conf")
		shell("cp " + file + " /tmp/saved && printf '\\nvirtualhost broken {\\n' >> " + file)
		f.fails(t, "admin", "site.update", object{"domain": "n.test", "kind": "php", "engine": app, "phpVersion": phpB}, "non è valida")
		shell("cat /tmp/saved > " + file)
		if got := shell("cat /nyra/etc/" + app + "/sites.conf"); got != before {
			t.Errorf("%s was not restored:\n%s", app, got)
		}
		page("http://n.test/", object{"server": "nginx"})
	}

	// i programmi usati dai siti non si tolgono; aggiornando nginx restano attivi
	f.fails(t, "admin", "stack.remove", object{"app": "apache", "series": "2.4"}, "a.test")
	f.fails(t, "admin", "stack.remove", object{"app": "php", "series": phpA}, "o.test")
	f.succeed(t, "stack.upgrade", object{"app": "nginx", "version": latest("nginx", "", "stable")})
	if got := f.stack(t, "nginx"); got["version"] != latest("nginx", "", "stable") || got["serviceState"] != "active" {
		t.Errorf("unexpected nginx after the upgrade: %v", got)
	}
	f.ok(t, "operator", "stack.service", object{"app": "openlitespeed", "series": "1.9", "action": "restart"})
	f.ok(t, "operator", "stack.service", object{"app": "apache", "series": "2.4", "action": "restart"})
	for domain, site := range sites {
		if domain != "n.test" {
			page("https://"+domain+"/", object{"v": site[1], "server": software[site[0]]})
		}
	}

	shell("apt-get install -y procps iproute2") // servono solo a questi controlli
	if got := shell("ss -Hltn | awk '{print $4}' | grep -vE '^(127\\.|\\[::1\\])' | grep -vE ':(80|443)$' || true"); got != "" {
		t.Errorf("unexpected public ports: %s", got)
	}
	if got := shell("ps -eo user:20,args | grep -E 'php-fpm|apache2|lshttpd - #|nginx: worker' | grep -vE '^nyra-www|grep' || true"); got != "" {
		t.Errorf("unexpected users: %s", got)
	}

	for _, item := range f.ok(t, "viewer", "site.list", object{}).(object)["sites"].([]any) {
		f.ok(t, "admin", "site.delete", object{"domain": item.(object)["domain"]})
	}
	for _, item := range f.ok(t, "viewer", "stack.list", object{}).(object)["instances"].([]any) {
		instance := item.(object)
		f.succeed(t, "stack.remove", object{"app": instance["app"], "series": instance["series"], "deleteData": true})
	}
	if got := shell("find /nyra -path /nyra/www -prune -o -type f -print; ls /etc/systemd/system | grep nyra || true; pgrep -af '[p]hp-fpm|[a]pache2|[o]penlitespeed|[n]ginx' || true"); got != "" {
		t.Errorf("left behind: %s", got)
	}
}

// certificate scrive un certificato autofirmato in path.crt e path.key.
func certificate(t *testing.T, path string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	must(t, err)
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	must(t, err)
	private, err := x509.MarshalPKCS8PrivateKey(key)
	must(t, err)
	must(t, os.WriteFile(path+".crt", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644))
	must(t, os.WriteFile(path+".key", pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: private}), 0o600))
}
