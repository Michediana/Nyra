package contract

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestNodeSitesReal installa davvero nginx e Node.js e vi fa girare delle app.
// NYRA_TEST_NODE_SITES indica due versioni di Node.js di serie diverse (es.
// "24.23.0,26.15.1"): la prima, non recente, viene poi aggiornata. Solo in una
// macchina usa e getta con systemd, come root.
func TestNodeSitesReal(t *testing.T) {
	first, second, ok := strings.Cut(os.Getenv("NYRA_TEST_NODE_SITES"), ",")
	if !ok {
		t.Skip("set NYRA_TEST_NODE_SITES in a disposable machine")
	}
	a, _, _ := strings.Cut(first, ".")
	b, _, _ := strings.Cut(second, ".")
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
	get := func(domain, path string) (int, string) {
		t.Helper()
		request, err := http.NewRequest("GET", "http://127.0.0.1"+path, nil)
		must(t, err)
		request.Host, request.Close = domain, true
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			return 0, err.Error()
		}
		defer response.Body.Close()
		body, _ := io.ReadAll(response.Body)
		return response.StatusCode, string(body)
	}
	// await aspetta che l'app risponda in JSON come serve
	await := func(domain string, accept func(object) bool) object {
		t.Helper()
		var status int
		var body string
		for range 150 {
			var got object
			status, body = get(domain, "/")
			if status == 200 && json.Unmarshal([]byte(body), &got) == nil && accept(got) {
				return got
			}
			time.Sleep(200 * time.Millisecond)
		}
		t.Fatalf("%s: got %d %s\n%s", domain, status, body, shell("journalctl --no-pager -n 40 -u 'nyra-site-*'"))
		return nil
	}
	anything := func(object) bool { return true }
	put := func(domain, name, content string) {
		t.Helper()
		f.ok(t, "operator", "fs.write", object{"path": "/nyra/www/" + domain, "name": name, "contentBase64": base64.StdEncoding.EncodeToString([]byte(content))})
	}
	change := func(operation string, payload object) string {
		t.Helper()
		role := "admin"
		if operation == "site.app.restart" {
			role = "operator"
		}
		warning, _ := f.ok(t, role, operation, payload).(object)["warning"].(string)
		return warning
	}
	site := func(domain string) object {
		t.Helper()
		for _, item := range f.ok(t, "viewer", "site.list", object{}).(object)["sites"].([]any) {
			if item.(object)["domain"] == domain {
				return item.(object)
			}
		}
		t.Fatalf("%s is not listed", domain)
		return nil
	}
	refused := func(operation string, payload object, wants ...string) {
		t.Helper()
		warning := change(operation, payload)
		for _, want := range append(wants, "il sito continua con quella di prima") {
			if !strings.Contains(warning, want) {
				t.Errorf("want %q, got %q", want, warning)
			}
		}
	}
	// under chiede di continuo il sito mentre do lo cambia: nessuna richiesta può fallire
	under := func(domain string, do func()) {
		t.Helper()
		var total, failed atomic.Int64
		stop, done := make(chan bool), make(chan bool)
		for range 4 {
			go func() {
				defer func() { done <- true }()
				for {
					select {
					case <-stop:
						return
					default:
						if status, body := get(domain, "/slow"); status != 200 {
							if failed.Add(1) == 1 {
								t.Logf("first failure: %d %s", status, body)
							}
						}
						total.Add(1)
					}
				}
			}()
		}
		do()
		time.Sleep(3 * time.Second) // finché la copia vecchia non si spegne
		close(stop)
		for range 4 {
			<-done
		}
		t.Logf("%s: %d requests, %d failed", domain, total.Load(), failed.Load())
		if failed.Load() > 0 || total.Load() < 20 {
			t.Errorf("%d of %d requests failed during a restart", failed.Load(), total.Load())
		}
	}
	settings := func(domain, series, command string) object {
		return object{"domain": domain, "kind": "node", "nodeVersion": series, "startCommand": command}
	}

	shell("command -v pgrep || (apt-get update && apt-get install -y procps)") // serve solo a questi controlli
	f.succeed(t, "stack.install", object{"app": "nginx", "version": latest("nginx", "", "stable")})
	f.fails(t, "admin", "site.create", settings("a.test", a, "node server.js"), "non è installato")
	f.succeed(t, "stack.install", object{"app": "node", "version": first})
	f.succeed(t, "stack.install", object{"app": "node", "version": second})

	// un sito nuovo risponde subito, con l'app segnaposto
	for domain, series := range map[string]string{"a.test": a, "b.test": b} {
		if warning := change("site.create", settings(domain, series, "node server.js")); warning != "" {
			t.Errorf("%s: %s", domain, warning)
		}
		status, body := get(domain, "/")
		for range 20 { // il reload di nginx è graduale
			if status == 200 {
				break
			}
			time.Sleep(200 * time.Millisecond)
			status, body = get(domain, "/")
		}
		if status != 200 || !strings.Contains(body, "<h1>"+domain+"</h1>") {
			t.Errorf("%s: %d %s", domain, status, body)
		}
	}

	server := `const http = require("http"), fs = require("fs"), os = require("os");
const tries = fn => { try { fn(); return true } catch { return false } };
const app = http.createServer((q, s) => {
  if (q.url === "/exit") process.exit(0);
  if (q.url === "/slow") return setTimeout(() => s.end("ok"), 50);
  if (q.url === "/eat") { const all = []; setInterval(() => all.push(Buffer.alloc(20e6, 1)), 20); return; }
  if (process.env.BROKEN) { s.statusCode = 500; return s.end("broken"); }
  s.end(JSON.stringify({ v: process.version, pid: process.pid, uid: process.getuid(), cwd: process.cwd(), args: process.argv.slice(2),
    env: process.env.NODE_ENV, x: process.env.X, secret: process.env.SECRET, port: process.env.PORT, host: q.headers.host, ip: q.headers["x-real-ip"], npm: process.env.npm_lifecycle_event,
    own: tries(() => fs.writeFileSync("written", "x")), tmp: tries(() => fs.writeFileSync(os.tmpdir() + "/x", "x")),
    home: tries(() => fs.writeFileSync(os.homedir() + "/x", "x")),
    other: tries(() => fs.readdirSync("/nyra/www/OTHER")), node: tries(() => fs.writeFileSync("/nyra/data/node/x", "x")),
    system: tries(() => fs.writeFileSync("/var/tmp/../../etc/x", "x")), panel: tries(() => fs.writeFileSync("/nyra/panel/sites/x", "x")) }));
});
app.on("upgrade", (q, socket) => { socket.write("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n"); socket.on("data", d => socket.write("echo " + d)); });
app.listen(process.env.PORT, process.env.ADDRESS || process.env.HOST);
console.log("started with", process.argv.length, "arguments");`
	put("a.test", "server.js", strings.ReplaceAll(server, "OTHER", "b.test"))
	if _, body := get("a.test", "/"); !strings.Contains(body, "<h1>") {
		t.Errorf("uploading a file should not restart the app: %s", body)
	}
	if warning := change("site.app.restart", object{"domain": "a.test"}); warning != "" {
		t.Error(warning)
	}
	got := await("a.test", func(got object) bool { return true })
	under("a.test", func() {
		if warning := change("site.app.restart", object{"domain": "a.test"}); warning != "" {
			t.Error(warning)
		}
	})
	if now := await("a.test", anything); now["pid"] == got["pid"] || now["port"] == got["port"] {
		t.Errorf("the app was not restarted: %v", now)
	}
	user := site("a.test")["user"].(string)
	want := object{"v": "v" + first, "uid": json.Number(shell("id -u " + user)), "cwd": "/nyra/www/a.test", "env": "production", "host": "a.test",
		"ip": "127.0.0.1", "own": true, "tmp": true, "home": true, "other": false, "node": false, "system": false, "panel": false}
	for key, value := range want {
		if fmt.Sprint(got[key]) != fmt.Sprint(value) {
			t.Errorf("%s: got %v, want %v", key, got[key], value)
		}
	}
	if logs := f.ok(t, "viewer", "site.app.logs", object{"domain": "a.test"}).(object)["logs"].(string); !strings.Contains(logs, "started with 2 arguments") {
		t.Errorf("unexpected logs: %s", logs)
	}

	// un WebSocket passa da nginx
	connection, err := net.Dial("tcp", "127.0.0.1:80")
	must(t, err)
	connection.SetDeadline(time.Now().Add(10 * time.Second))
	fmt.Fprint(connection, "GET /ws HTTP/1.1\r\nHost: a.test\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n")
	reader := bufio.NewReader(connection)
	if response, err := http.ReadResponse(reader, nil); err != nil || response.StatusCode != 101 {
		t.Errorf("no WebSocket: %v %v", response, err)
	} else {
		fmt.Fprint(connection, "hi")
		answer := make([]byte, 7)
		if _, err := io.ReadFull(reader, answer); err != nil || string(answer) != "echo hi" {
			t.Errorf("WebSocket answered %q %v", answer, err)
		}
	}
	connection.Close()

	// il comando arriva alla shell così com'è
	if warning := change("site.update", settings("a.test", a, `X="100%n $((1+1)) \$HOME" node server.js 'a "b"' \\ c`)); warning != "" {
		t.Error(warning)
	}
	got = await("a.test", anything)
	if got["x"] != "100%n 2 $HOME" || toJSON(got["args"]) != toJSON([]string{`a "b"`, `\`, "c"}) {
		t.Errorf("the command was altered: %v %v", got["x"], got["args"])
	}

	// un altro alias non riavvia l'app; una configurazione rifiutata nemmeno
	pid := got["pid"]
	plain := settings("a.test", a, `X="100%n $((1+1)) \$HOME" node server.js 'a "b"' \\ c`)
	plain["aliases"] = []string{"www.a.test"}
	change("site.update", plain)
	if got := await("www.a.test", anything); got["pid"] != pid {
		t.Error("the app was restarted for an alias")
	}
	shell("cp /nyra/etc/nginx/nginx.conf /tmp/saved && echo 'broken' >> /nyra/etc/nginx/nginx.conf")
	f.fails(t, "admin", "site.update", settings("a.test", b, "node server.js"), "nginx -t")
	shell("cat /tmp/saved > /nyra/etc/nginx/nginx.conf")
	if got := await("a.test", anything); got["pid"] != pid {
		t.Error("a rejected change restarted the app")
	}

	// un'app che si ferma, anche senza errore, riparte da sola
	get("a.test", "/exit")
	await("a.test", func(got object) bool { return got["pid"] != pid })

	// una copia nuova che si ferma, dà errore o sbaglia porta non tocca quella accesa
	pid = await("a.test", anything)["pid"]
	under("a.test", func() {
		refused("site.update", settings("a.test", a, "node missing.js"), "si è fermata subito", "Cannot find module")
	})
	if warning := change("site.update", settings("b.test", b, "node ./server.js")); strings.Contains(warning, "si è fermata") && !strings.Contains(warning, "a.test: ") {
		t.Errorf("unexpected warning: %q", warning)
	}
	refused("site.update", settings("a.test", a, "BROKEN=1 node server.js"), "errore 500")
	port := fmt.Sprint(site("a.test")["proxyPort"])
	refused("site.update", settings("a.test", a, "PORT="+port+" node server.js"), "la sua porta è già occupata")
	if got := await("a.test", anything); got["pid"] != pid {
		t.Error("a broken copy replaced the good one")
	}
	if left := shell("ls /etc/systemd/system | grep -c " + user); left != "1" {
		t.Errorf("%s services for one site", left)
	}

	// variabili, limite di memoria, avvio e arresto
	secret := "a \"b\" $HOME `x` \\n %h 'c'\nseconda riga"
	appSettings := func(simple bool, memory any) object {
		return object{"domain": "a.test", "simpleRestart": simple, "memoryMb": memory, "env": []any{object{"name": "SECRET", "value": secret}}}
	}
	change("site.update", settings("a.test", a, "node server.js"))
	if warning := change("site.app.write", appSettings(false, 150)); warning != "" {
		t.Error(warning)
	}
	got = await("a.test", func(got object) bool { return got["secret"] != nil })
	if got["secret"] != secret {
		t.Errorf("the variable was altered: %q", got["secret"])
	}
	if leaked := shell("grep -rl 'seconda riga' /etc/systemd/system /nyra/www /nyra/etc 2>/dev/null || true; su -s /bin/sh " + user + " -c 'cat /nyra/data/sites/a.test/app-env.json /nyra/panel/sites/a.test/app-env.json 2>/dev/null' || true"); leaked != "" {
		t.Errorf("the variable can be read elsewhere: %s", leaked)
	}
	status := func() object { return f.ok(t, "viewer", "site.app.status", object{"domain": "a.test"}).(object) }
	if got := status(); got["state"] != "active" || got["memoryBytes"] == nil || fmt.Sprint(got["memoryMb"]) != "150" || got["startedAt"] == nil {
		t.Errorf("unexpected status: %v", got)
	}
	pid = got["pid"]
	get("a.test", "/eat") // solo lei viene chiusa, e riparte
	await("a.test", func(got object) bool { return got["pid"] != pid })
	if got := status(); fmt.Sprint(got["restarts"]) == "0" {
		t.Errorf("the restart was not counted: %v", got)
	}
	if code, _ := get("b.test", "/"); code != 200 {
		t.Errorf("the memory of one app stopped another: %d", code)
	}
	if warning := change("site.app.write", appSettings(true, nil)); warning != "" {
		t.Error(warning)
	}
	before := await("a.test", anything)
	change("site.app.restart", object{"domain": "a.test"})
	if after := await("a.test", anything); after["pid"] == before["pid"] || after["port"] != before["port"] {
		t.Errorf("the simple restart did not keep the port: %v", after)
	}
	f.ok(t, "operator", "site.app.power", object{"domain": "a.test", "running": false})
	if code, _ := get("a.test", "/"); code != 502 {
		t.Errorf("a stopped app answers %d", code)
	}
	if got := status(); got["state"] != "inactive" || got["stopped"] != true {
		t.Errorf("unexpected status: %v", got)
	}
	f.ok(t, "operator", "site.app.power", object{"domain": "a.test", "running": true})
	await("a.test", anything)
	change("site.app.write", object{"domain": "a.test", "simpleRestart": false, "memoryMb": nil, "env": []any{}})

	// un'app raggiungibile da fuori, una che non risponde e una rotta
	if warning := change("site.update", settings("a.test", a, "ADDRESS=0.0.0.0 node server.js")); !strings.Contains(warning, "anche da fuori") {
		t.Errorf("no warning for an exposed app: %q", warning)
	}
	if warning := change("site.update", settings("a.test", a, "PORT=1 sleep 1000")); !strings.Contains(warning, "si sta ancora preparando") {
		t.Errorf("no warning for a silent app: %q", warning)
	}
	if got := status(); got["restarting"] != true {
		t.Errorf("unexpected status: %v", got)
	}
	// una correzione non aspetta la copia che non risponde
	refused("site.update", settings("a.test", a, "node missing.js"), "Cannot find module")
	// senza una copia accesa da difendere, quella rotta resta e viene riprovata
	f.ok(t, "operator", "site.app.power", object{"domain": "a.test", "running": false})
	if warning := change("site.app.power", object{"domain": "a.test", "running": true}); !strings.Contains(warning, "verrà riprovata") {
		t.Errorf("no warning for a broken app: %q", warning)
	}
	if state := site("a.test")["appState"]; state != "failed" {
		t.Errorf("unexpected state of a broken app: %v", state)
	}
	if got := status(); got["failure"] == nil {
		t.Errorf("no reason for the failure: %v", got)
	}
	put("a.test", "missing.js", strings.ReplaceAll(server, "OTHER", "b.test"))
	await("a.test", anything) // appena il file c'è, parte da sola
	if state := site("a.test")["appState"]; state != "active" {
		t.Errorf("unexpected state: %v", state)
	}

	// dipendenze installate da npm con l'utente del sito
	put("b.test", "server.js", strings.ReplaceAll(server, "OTHER", "a.test"))
	put("b.test", "package.json", `{"name":"b","private":true,"scripts":{"start":"node server.js $(semver 1.2.3)"},"dependencies":{"semver":"7.6.0"}}`)
	if got := toJSON(f.ok(t, "viewer", "site.app.status", object{"domain": "b.test"}).(object)["project"]); !strings.Contains(got, `"start":"npm start"`) || !strings.Contains(got, `"installed":false`) {
		t.Errorf("unexpected project: %s", got)
	}
	job := f.ok(t, "admin", "site.app.prepare", object{"domain": "b.test", "install": true, "build": true, "startCommand": "npm start"}).(object)
	if done := f.waitJob(t, "site.job", job["jobId"]); done["state"] != "success" || !strings.Contains(toJSON(done), "l'app risponde") {
		t.Errorf("unexpected job: %s", toJSON(done))
	}
	await("b.test", func(got object) bool { return got["npm"] == "start" })
	t.Logf("npm: %q", change("site.update", settings("b.test", b, "npm install && npm start")))
	got = await("b.test", func(got object) bool { return got["npm"] == "start" })
	if got["v"] != "v"+second || toJSON(got["args"]) != `["1.2.3"]` || got["other"] != false {
		t.Errorf("unexpected npm app: %v", got)
	}
	if owner := shell("stat -c %U /nyra/www/b.test/node_modules"); owner != site("b.test")["user"] {
		t.Errorf("the dependencies belong to %s", owner)
	}

	// aggiornare Node.js riavvia le app che lo usano, e solo quelle
	pid = got["pid"]
	f.fails(t, "admin", "stack.remove", object{"app": "node", "series": a}, "a.test")
	version := latest("node", a, "")
	f.succeed(t, "stack.upgrade", object{"app": "node", "version": version})
	await("a.test", func(got object) bool { return got["v"] == "v"+version })
	if got := await("b.test", anything); got["pid"] != pid {
		t.Error("the upgrade restarted an app of another series")
	}

	// disabilitare ferma l'app, abilitare la riaccende
	service := shell("cd /etc/systemd/system; for i in $(seq 60); do [ $(ls | grep -c " + user + ") = 1 ] && break; sleep 0.5; done; ls | grep " + user) // la copia vecchia si spegne poco dopo
	if got := shell("systemctl is-enabled " + service); got != "enabled" {
		t.Errorf("the app would not start at boot: %s", got)
	}
	change("site.toggle", object{"domain": "a.test", "enabled": false})
	if got := shell("pgrep -u " + user + " || true; ls /etc/systemd/system/ | grep " + user + " || true"); got != "" {
		t.Errorf("a disabled app is still there: %s", got)
	}
	change("site.toggle", object{"domain": "a.test", "enabled": true})
	await("a.test", anything)

	// da app a sito statico e ritorno
	change("site.update", object{"domain": "a.test", "kind": "static"})
	if got := shell("pgrep -u " + user + " || true"); got != "" {
		t.Errorf("a static site still runs its app: %s", got)
	}
	change("site.update", settings("a.test", b, "node server.js"))
	await("a.test", func(got object) bool { return got["v"] == "v"+second })

	for _, domain := range []string{"a.test", "b.test"} {
		if warning := change("site.delete", object{"domain": domain}); warning != "" {
			t.Error(warning)
		}
	}
	if got := shell("pgrep -a node || true; ls -d /etc/systemd/system/nyra-site-* /etc/systemd/system/*/nyra-site-* /nyra/data/sites/* 2>/dev/null || true"); got != "" {
		t.Errorf("left behind: %s", got)
	}
	shell("ls /nyra/www/a.test/server.js /nyra/www/b.test/package.json")
	f.succeed(t, "stack.remove", object{"app": "node", "series": a})
}
