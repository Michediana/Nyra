package contract

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/exec"
	"regexp"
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
		f.succeed(t, "stack.install", object{"app": "lsphp", "version": latest("lsphp", series, "")})
	}
	for _, app := range []string{"apache", "openlitespeed"} {
		f.succeed(t, "stack.install", object{"app": app, "version": latest(app, "", "")})
	}
	// su RHEL ogni sito ha il suo Apache, e non c'è un servizio comune
	ownApache := onRHEL()
	services := []string{"nginx", "openlitespeed", "php@" + phpA, "php@" + phpB}
	if !ownApache {
		services = append(services, "apache")
	}
	for _, id := range services {
		if got := f.stack(t, id); got == nil || got["serviceState"] != "active" {
			t.Fatalf("%s is not running: %v\n%s", id, got, shell("journalctl --no-pager -n 40 -u 'nyra-*'"))
		}
	}
	if got := shell(packageList + " | grep -cE '^ii +(nginx|apache2|openlitespeed|php|mariadb)' || true"); got != "0" {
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

	isolation(t, f, shell, get)

	// le verifiche di Let's Encrypt, qualunque sia il server del sito
	shell("mkdir -p /nyra/panel/acme/.well-known/acme-challenge && echo -n proof > /nyra/panel/acme/.well-known/acme-challenge/token")
	for domain := range sites {
		if status, body, _ := get("http://" + domain + "/.well-known/acme-challenge/token"); body != "proof" {
			t.Errorf("%s does not answer the ACME challenge: %d %s", domain, status, body)
		}
	}
	shell("rm -r /nyra/panel/acme/.well-known")

	// i siti statici passano dagli stessi server
	for _, engine := range []string{"nginx", "apache", "openlitespeed"} {
		f.ok(t, "admin", "site.create", object{"domain": "s." + engine, "kind": "static", "engine": engine})
		// una sola risposta buona basta: subito dopo un reload la richiesta
		// seguente può ancora finire a un processo di nginx che sta chiudendo
		var status int
		var body string
		for range 30 {
			if status, body, _ = get("http://s." + engine + "/"); strings.Contains(body, "<h1>s."+engine+"</h1>") {
				break
			}
			time.Sleep(200 * time.Millisecond)
		}
		if status != 200 || !strings.Contains(body, "Il sito è attivo") {
			t.Errorf("static site on %s: %d %s", engine, status, body)
		}
	}

	// OpenLiteSpeed ignora un reload mentre ne sta già facendo uno: modifiche
	// ravvicinate non devono perdersi
	for i := range 3 {
		domain := fmt.Sprintf("burst%d.test", i)
		f.ok(t, "admin", "site.create", object{"domain": domain, "kind": "static", "engine": "openlitespeed"})
		if got := shell("curl -s -o /dev/null -w '%{http_code}' -H 'Host: " + domain + "' http://127.0.0.1:8088/index.html"); got != "200" {
			t.Errorf("%s is not active right after its creation: %s", domain, got)
		}
	}

	// ogni processo di OpenLiteSpeed ha le sue connessioni a PHP: se restassero
	// aperte, alcuni terrebbero tutti i processi di PHP e gli altri aspetterebbero
	// all'infinito
	must(t, os.WriteFile("/nyra/www/o.test/slow.php", []byte("<?php usleep(50000);"), 0o644))
	// un salvataggio non deve interrompere una richiesta: verrebbe rieseguita
	must(t, os.WriteFile("/nyra/www/o.test/once.php", []byte(`<?php file_put_contents(__DIR__."/runs", "x", FILE_APPEND); sleep(3); echo "done";`), 0o644))
	must(t, os.WriteFile("/nyra/www/o.test/limit.php", []byte(`<?php echo PHP_SAPI, ini_get("memory_limit");`), 0o644))
	running := make(chan string)
	go func() {
		out, _ := exec.Command("curl", "-s", "-H", "Host: o.test", "http://127.0.0.1:8088/once.php").Output()
		running <- string(out)
	}()
	time.Sleep(time.Second)
	f.ok(t, "admin", "site.config.write", object{"domain": "o.test", "name": "php", "content": "php_value[memory_limit] = 77M"})
	if _, body, _ := get("http://o.test/limit.php"); body != "litespeed77M" {
		t.Errorf("the new limits are not active: %s", body)
	}
	if got := <-running + shell("cat /nyra/www/o.test/runs"); got != "donex" {
		t.Errorf("the request in progress was interrupted or repeated: %s", got)
	}

	// con le visite che continuano, i processi vecchi non devono rispondere ancora
	must(t, os.WriteFile("/nyra/www/o.test/busy.php", []byte(`<?php usleep(30000); echo ini_get("memory_limit");`), 0o644))
	visits := make(chan string)
	go func() {
		out, _ := exec.Command("sh", "-c", `seq 600 | xargs -P8 -I{} sh -c 'echo "$(curl -s -m 10 -w " %{http_code}" -H "Host: o.test" http://127.0.0.1:8088/busy.php)"'`).Output()
		visits <- string(out)
	}()
	time.Sleep(500 * time.Millisecond)
	f.ok(t, "admin", "site.config.write", object{"domain": "o.test", "name": "php", "content": "php_value[memory_limit] = 78M"})
	time.Sleep(200 * time.Millisecond)
	for range 20 {
		if _, body, _ := get("http://o.test/busy.php"); body != "78M" {
			t.Errorf("an old PHP process still answers: %s", body)
			break
		}
	}
	answers := <-visits
	if old, updated := strings.Count(answers, "77M 200\n"), strings.Count(answers, "78M 200\n"); old == 0 || updated == 0 || old+updated != 600 {
		t.Errorf("visits during the change: %d old, %d new, of 600; the others: %q", old, updated,
			strings.NewReplacer("77M 200\n", "", "78M 200\n", "").Replace(answers))
	}

	load := "seq 200 | xargs -P20 -I{} curl -s -o /dev/null -m 5 -w '%{http_code}\\n' -H 'Host: o.test' http://127.0.0.1:8088/slow.php | grep -vc '^200$' || true"
	if got := shell(load); got != "0" {
		t.Errorf("%s of 200 parallel PHP requests got stuck in OpenLiteSpeed", got)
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
		generated := "/nyra/etc/" + app + "/sites.conf"
		if app == "apache" && ownApache {
			generated = "/nyra/etc/apache/sites/*/httpd.conf"
		}
		before := shell("cat " + generated)
		shell("cp " + file + " /tmp/saved && printf '\\nvirtualhost broken {\\n' >> " + file)
		f.fails(t, "admin", "site.update", object{"domain": "n.test", "kind": "php", "engine": app, "phpVersion": phpB}, "non è valida")
		shell("cat /tmp/saved > " + file)
		if got := shell("cat " + generated); got != before {
			t.Errorf("%s was not restored:\n%s", app, got)
		}
		page("http://n.test/", object{"server": "nginx"})
	}

	// i programmi usati dai siti non si tolgono; aggiornando nginx restano attivi
	f.fails(t, "admin", "stack.remove", object{"app": "apache", "series": "2.4"}, "a.test")
	f.fails(t, "admin", "stack.remove", object{"app": "lsphp", "series": phpA}, "o.test")
	f.succeed(t, "stack.upgrade", object{"app": "nginx", "version": latest("nginx", "", "stable")})
	if got := f.stack(t, "nginx"); got["version"] != latest("nginx", "", "stable") || got["serviceState"] != "active" {
		t.Errorf("unexpected nginx after the upgrade: %v", got)
	}
	f.ok(t, "operator", "stack.service", object{"app": "openlitespeed", "series": "1.9", "action": "restart"})
	if ownApache {
		f.fails(t, "operator", "stack.service", object{"app": "apache", "series": "2.4", "action": "restart"}, "non è un servizio")
	} else {
		f.ok(t, "operator", "stack.service", object{"app": "apache", "series": "2.4", "action": "restart"})
	}
	for domain, site := range sites {
		if domain != "n.test" {
			page("https://"+domain+"/", object{"v": site[1], "server": software[site[0]]})
		}
	}

	shell(installTools("procps iproute2", "procps-ng iproute")) // servono solo a questi controlli
	// 111 e 5355 sono di rpcbind e systemd-resolved, che alcuni sistemi hanno già
	if got := shell("ss -Hltn | awk '{print $4}' | grep -vE '^(127\\.|\\[::1\\])' | grep -vE ':(22|80|111|443|5355)$' || true"); got != "" {
		t.Errorf("unexpected public ports: %s", got)
	}
	if got := shell(`ps -eo user:40,args | awk '/php-fpm: pool/ && $1 != $4 && $4 != "nyra-empty" || /lshttpd - #|nginx: worker/ && $1 != "nyra-www"' | grep -v awk || true`); got != "" {
		t.Errorf("unexpected users: %s", got)
	}

	// i log ruotano e i programmi continuano a scriverci
	shell("for i in /etc/logrotate.d/nyra-*; do logrotate -f $i || exit 1; done")
	get("https://a.test/after-rotation")
	if got := shell("ls /nyra/panel/sites/a.test/logs; ls /nyra/logs/*/*.1 /nyra/logs/php/*/*.1; grep -c after-rotation /nyra/panel/sites/a.test/logs/access.log"); !strings.Contains(got, "access.log.1") ||
		!strings.HasSuffix(got, "\n1") {
		t.Errorf("logs were not rotated: %s", got)
	}

	for _, item := range f.ok(t, "viewer", "site.list", object{}).(object)["sites"].([]any) {
		f.ok(t, "admin", "site.delete", object{"domain": item.(object)["domain"]})
	}
	for _, item := range f.ok(t, "viewer", "stack.list", object{}).(object)["instances"].([]any) {
		instance := item.(object)
		f.succeed(t, "stack.remove", object{"app": instance["app"], "series": instance["series"], "deleteData": true})
	}
	// Composer è una copia unica, che resta anche senza PHP
	if got := shell("find /nyra -path /nyra/www -prune -o -path /nyra/server/composer -prune -o -type f ! -name nyra.cil -print; ls -d /etc/systemd/system/nyra[-@]* /etc/logrotate.d/nyra* /nyra/data/sites/* 2>/dev/null | grep -vE 'nyra-(agent|server).service' || true; pgrep -af '[p]hp-fpm|[a]pache2|[o]penlitespeed|[n]ginx' || true"); got != "" {
		t.Errorf("left behind: %s", got)
	}
}

// isolation prova ad arrivare da ogni sito ai file, alle sessioni e al PHP di
// un altro, e controlla che il sito possa modificare ciò che si carica.
func isolation(t *testing.T, f filesystem, shell func(string) string, get func(string) (int, string, http.Header)) {
	t.Helper()
	users := map[string]string{}
	for _, item := range f.ok(t, "viewer", "site.list", object{}).(object)["sites"].([]any) {
		users[item.(object)["domain"].(string)] = item.(object)["user"].(string)
	}
	socketOf := func(user string) string {
		return shell("ls /run/nyra-php-*/" + user + ".sock /run/nyra-lsphp/" + user + ".sock 2>/dev/null || true")
	}
	put := func(folder, name, content string) {
		t.Helper()
		f.ok(t, "operator", "fs.write", object{"path": folder, "name": name, "contentBase64": base64.StdEncoding.EncodeToString([]byte(content))})
	}
	probe := `<?php $secret = fn($p) => str_contains((string)@file_get_contents($p), "TOPSECRET");
@symlink("/nyra/www/VICTIM/secret.txt", __DIR__."/link.txt"); @symlink("/nyra/www/VICTIM", __DIR__."/linkdir");
file_put_contents(__DIR__."/uploaded.txt", "changed");
echo json_encode(["file"=>$secret("/nyra/www/VICTIM/secret.txt"), "list"=>(bool)@scandir("/nyra/www/VICTIM"),
"write"=>(bool)@file_put_contents("/nyra/www/VICTIM/evil", "x"), "sessions"=>(bool)@scandir("/nyra/data/sites/USER/sessions"),
"names"=>(bool)@scandir("/nyra/data/sites"), "socket"=>(bool)@stream_socket_client("unix://SOCKET"),
"own"=>$secret(__DIR__."/secret.txt"), "linked"=>is_link(__DIR__."/link.txt"),
"uploaded"=>file_get_contents(__DIR__."/uploaded.txt"), "tmp"=>is_writable(sys_get_temp_dir()) && str_contains(sys_get_temp_dir(), "/nyra/data/sites/")]);`
	victims := map[string]string{"n.test": "a.test", "a.test": "n.test", "o.test": "n.test", "o2.test": "o.test"}
	for domain := range victims {
		put("/nyra/www/"+domain, "secret.txt", "TOPSECRET")
	}
	for domain, victim := range victims {
		root := "/nyra/www/" + domain
		code := strings.NewReplacer("VICTIM", victim, "USER", users[victim], "SOCKET", socketOf(users[victim])).Replace(probe)
		put(root, "probe.php", code)
		put(root, "uploaded.txt", "original")
		f.ok(t, "operator", "fs.mkdir", object{"path": root, "name": "folder"})
		if got := shell("stat -c %U " + root + "/uploaded.txt " + root + "/folder | sort -u"); got != users[domain] {
			t.Errorf("%s: new files belong to %s", domain, got)
		}
		// copiare un symlink che esce dal sito copia il collegamento, non il file
		shell("ln -sfn /etc/hostname " + root + "/outside")
		f.ok(t, "operator", "fs.copy", object{"source": root + "/outside", "destinationDir": root + "/folder"})
		if got := shell("stat -c %U " + root + "/folder/outside /etc/hostname | xargs"); got != users[domain]+" root" {
			t.Errorf("%s: unexpected owners after copying a symlink: %s", domain, got)
		}
		_, body, _ := get("http://" + domain + "/probe.php")
		if want := `{"file":false,"list":false,"write":false,"sessions":false,"names":false,"socket":false,"own":true,"linked":true,"uploaded":"changed","tmp":true}`; body != want {
			t.Errorf("%s reaches %s:\n%s", domain, victim, body)
		}
		for _, path := range []string{"/link.txt", "/linkdir/secret.txt"} {
			if status, body, _ := get("http://" + domain + path); strings.Contains(body, "TOPSECRET") {
				t.Errorf("%s serves a file of %s through %s: %d", domain, victim, path, status)
			}
		}
	}
	// OpenLiteSpeed gira con un utente comune: un .htaccess non deve poter
	// eseguire nulla a suo nome, né usare il PHP di un altro sito. La vittima
	// esegue solo ciò che può leggere, quindi l'attaccante apre le sue cartelle.
	if !strings.HasPrefix(socketOf(users["o2.test"]), "/run/nyra-lsphp/") {
		t.Fatalf("unexpected socket: %q", socketOf(users["o2.test"]))
	}
	target := users["o2.test"]
	rules := []string{
		"", "SetHandler fcgi:" + target, "SetHandler " + target, "AddHandler fcgi:" + target + " .inc .php", "AddHandler " + target + " .inc .php",
		"SetHandler lsapi:" + target, "AddHandler lsapi:" + target + " .inc .php", "RewriteEngine On\nRewriteRule x\\. - [H=lsapi:" + target + "]",
		"scripthandler {\n add lsapi:" + target + " inc\n}", "context / {\n type lsapi\n handler " + target + "\n}",
		"SetHandler \"proxy:unix:" + socketOf(target) + "|lsapi://localhost\"", "RewriteEngine On\nRewriteRule x\\. lsapi://" + target + "/steal/x.php [P]",
		"AddType application/x-httpd-" + target + " .inc .php", "ForceType application/x-httpd-" + target,
		"RewriteEngine On\nRewriteRule x\\. - [H=fcgi:" + target + "]", "RewriteEngine On\nRewriteRule x\\. - [H=" + target + "]",
		"RewriteEngine On\nRewriteRule x\\. http://" + target + "/steal/x.php [P]", "RewriteEngine On\nRewriteRule x\\. fcgi://" + target + "/steal/x.php [P]",
		"scripthandler {\n add fcgi:" + target + " inc\n}", "context / {\n type fcgi\n handler " + target + "\n}",
		"Options +ExecCGI\nAddHandler cgi-script .cgi .inc", "Options +ExecCGI\nSetHandler cgi-script", "RewriteEngine On\nRewriteRule x\\. - [H=cgi-script]",
		"AddType application/x-httpd-cgi .cgi .inc", "Options +Includes\nAddType text/html .shtml\nAddHandler server-parsed .shtml .html",
		"Options +Includes\nAddOutputFilter INCLUDES .shtml .html", "AddType application/x-httpd-shtml .shtml .html", "XBitHack on",
	}
	files := map[string]string{"x.inc": "<?php echo 'UID='.posix_geteuid().'.';", "x.php": "<?php echo 'UID='.posix_geteuid().'.';",
		"x.cgi": "#!/bin/sh\necho 'Content-Type: text/plain'\necho\necho UID=$(id -u).\n"}
	for _, name := range []string{"x.shtml", "x.html"} {
		files[name] = `[<!--#exec cmd="echo UID=$(id -u)." -->][<!--#include virtual="/secret.txt" -->]`
	}
	for i, rule := range rules {
		dir := fmt.Sprintf("/nyra/www/o.test/steal%d", i)
		must(t, os.MkdirAll(dir, 0o755))
		must(t, os.WriteFile(dir+"/.htaccess", []byte(rule+"\n"), 0o644))
		for name, content := range files {
			must(t, os.WriteFile(dir+"/"+name, []byte(content), 0o755))
		}
	}
	shell("chmod 755 /nyra/www/o.test; chown -R " + users["o.test"] + ": /nyra/www/o.test/steal*; systemctl reload nyra-openlitespeed; sleep 1")
	own := "UID=" + shell("id -u "+users["o.test"]) + "."
	if _, body, _ := get("http://o.test/steal0/x.php"); body != own {
		t.Errorf("the attacker's own PHP does not work: %s", body)
	}
	for i, rule := range rules {
		for name := range files {
			_, body, _ := get(fmt.Sprintf("http://o.test/steal%d/%s", i, name))
			if got := regexp.MustCompile(`UID=\d+\.`).FindString(body); got != "" && got != own {
				t.Errorf("%q with %s runs code as another user: %s", rule, name, got)
			}
			if strings.Contains(body, "[TOPSECRET]") {
				t.Logf("%q enables SSI", rule)
			}
		}
	}
	shell("chmod 750 /nyra/www/o.test")
	// un .htaccess che passa lo script al PHP di un altro sito
	must(t, os.MkdirAll("/nyra/www/a.test/steal", 0o755))
	must(t, os.WriteFile("/nyra/www/a.test/steal/.htaccess", []byte("SetHandler \"proxy:unix:"+socketOf(users["n.test"])+"|fcgi://localhost\"\n"), 0o644))
	must(t, os.WriteFile("/nyra/www/a.test/steal/x.txt", []byte("<?php echo 'STO'.'LEN';"), 0o644))
	if status, body, _ := get("http://a.test/steal/x.txt"); status < 500 {
		t.Errorf("an .htaccess reaches the PHP of another site: %d %s", status, body)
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
