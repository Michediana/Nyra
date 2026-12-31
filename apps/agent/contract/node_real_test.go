package contract

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// TestNodeReal installa davvero Node.js sotto /nyra. NYRA_TEST_NODE indica due
// versioni di serie diverse (es. "24.23.0,26.15.1"): la prima, non recente,
// viene poi aggiornata. Solo in una macchina usa e getta con systemd, come root.
func TestNodeReal(t *testing.T) {
	first, second, ok := strings.Cut(os.Getenv("NYRA_TEST_NODE"), ",")
	if !ok {
		t.Skip("set NYRA_TEST_NODE in a disposable machine")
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
	// with esegue un comando con il PATH indicato nel README
	with := func(series, command string) string {
		t.Helper()
		return shell("export PATH=/nyra/data/node/" + series + "/bin:/nyra/server/node/" + series + "/current/bin:/usr/bin:/bin; " + command)
	}
	node := func(extra object) object {
		extra["app"] = "node"
		return extra
	}
	a, _, _ := strings.Cut(first, ".")
	b, _, _ := strings.Cut(second, ".")
	running := func(series, version string) {
		t.Helper()
		instance := f.stack(t, "node@"+series)
		if instance == nil || instance["installed"] != true || instance["serviceState"] != nil || instance["version"] != version {
			t.Fatalf("node %s should be version %s: %v", series, version, instance)
		}
		if got := with(series, "node --version"); got != "v"+version {
			t.Fatalf("node answers with version %s, want %s", got, version)
		}
	}

	f.succeed(t, "stack.install", node(object{"version": first}))
	f.succeed(t, "stack.install", node(object{"version": second}))
	running(a, first)
	running(b, second)
	f.fails(t, "operator", "stack.service", node(object{"series": a, "action": "start"}), "non è un servizio")
	if got := shell("find /nyra -perm /6000; find /nyra/server/node ! -user root"); got != "" {
		t.Errorf("unexpected owners or setuid files: %s", got)
	}
	if got := shell("ls /etc/systemd/system /etc/logrotate.d | grep nyra; getent passwd nyra-node; ls -d /nyra/logs/node || true"); strings.Contains(got, "nyra-node") {
		t.Errorf("a runtime needs no service: %s", got)
	}

	// un'app con un utente senza privilegi, che npm non lascia scrivere qui
	other := "setpriv --reuid=65534 --regid=65534 --clear-groups env HOME=/tmp/other "
	shell("mkdir -p /tmp/other && chown 65534:65534 /tmp/other")
	if got := with(a, other+`node -e 'require("https").get("https://registry.npmjs.org/semver/7.6.0", r => { console.log(r.statusCode); r.destroy() })'`); got != "200" {
		t.Errorf("HTTPS does not work: %s", got)
	}
	with(a, "npm install --global --silent semver@7.6.0")
	if got := with(a, other+"semver 1.2.3"); got != "1.2.3" {
		t.Errorf("the global package does not work: %s", got)
	}
	if got := with(b, "command -v semver || echo none"); got != "none" {
		t.Errorf("series share global packages: %s", got)
	}
	if out, err := exec.Command("sh", "-c", "export PATH=/nyra/server/node/"+a+"/current/bin:/usr/bin:/bin; "+other+
		"npm install --global semver@7.5.0").CombinedOutput(); err == nil || !strings.Contains(string(out), "EACCES") {
		t.Errorf("other users should not install global packages: %v %s", err, out)
	}

	latest := ""
	for _, item := range f.ok(t, "viewer", "stack.versions", object{"app": "node"}).(object)["versions"].([]any) {
		version := item.(object)
		if latest == "" && version["series"] == a {
			latest = version["version"].(string)
		}
		if strings.HasSuffix(version["version"].(string), ".0.0") {
			t.Logf("%v %v %v %v", version["version"], version["support"], version["releasedAt"], version["supportEndsAt"])
		}
	}

	f.ok(t, "operator", "stack.check", object{})
	f.waitCheck(t)
	if got := f.stack(t, "node@"+a); got["update"] != latest || got["support"] == nil {
		t.Errorf("the update to %s should be reported: %v", latest, got)
	}

	// un'app già avviata sopravvive all'aggiornamento, che conserva i pacchetti
	app := exec.Command("/nyra/server/node/"+a+"/current/bin/node", "-e", "setInterval(() => {}, 1000)")
	if err := app.Start(); err != nil {
		t.Fatal(err)
	}
	f.succeed(t, "stack.upgrade", node(object{"version": latest}))
	running(a, latest)
	if got := with(a, "semver 1.2.3; npm prefix --global"); got != "1.2.3\n/nyra/data/node/"+a {
		t.Errorf("global packages lost by the upgrade: %s", got)
	}
	if got := shell("ls /nyra/server/node/" + a); got != latest+"\ncurrent" {
		t.Errorf("old versions left behind: %s", got)
	}
	if err := app.Process.Kill(); err != nil {
		t.Errorf("the running app was stopped by the upgrade: %v", err)
	}
	app.Wait()

	// rimuovere conserva i pacchetti globali, ma solo se ce ne sono
	f.succeed(t, "stack.remove", node(object{"series": b}))
	if got := f.stack(t, "node@"+b); got != nil {
		t.Errorf("nothing should remain without global packages: %v", got)
	}
	f.succeed(t, "stack.remove", node(object{"series": a}))
	if got := f.stack(t, "node@"+a); got["installed"] != false {
		t.Errorf("the global packages should remain: %v", got)
	}
	f.succeed(t, "stack.install", node(object{"version": first})) // qui un ritorno indietro è innocuo
	running(a, first)
	if got := with(a, "semver 1.2.3"); got != "1.2.3" {
		t.Errorf("global packages lost by the removal: %s", got)
	}
	f.succeed(t, "stack.remove", node(object{"series": a, "deleteData": true}))
	if got := shell("find /nyra /tmp/nyra-stack-* -type f ! -name nyra.cil 2>/dev/null || true"); got != "" {
		t.Errorf("files left behind: %s", got)
	}
}
