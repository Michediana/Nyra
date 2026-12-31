package contract

import (
	"encoding/base64"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// TestRedisReal installa davvero Redis sotto /nyra. NYRA_TEST_REDIS indica due
// versioni di serie diverse, dalla 8.0 la seconda (es. "7.4.10,8.12.2"): la
// prima, non recente, viene poi aggiornata. Solo in una macchina usa e getta
// con systemd, come root.
func TestRedisReal(t *testing.T) {
	first, second, ok := strings.Cut(os.Getenv("NYRA_TEST_REDIS"), ",")
	if !ok {
		t.Skip("set NYRA_TEST_REDIS in a disposable machine")
	}
	f := startDocker(t)
	seriesOf := func(version string) string { return version[:strings.LastIndex(version, ".")] }
	shell := func(script string) string {
		t.Helper()
		out, err := exec.Command("sh", "-c", script).CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", script, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	config := func(series string) string { return "/nyra/etc/redis/" + series + "/redis.conf" }
	password := func(series string) string { return shell("sed -n 's/^requirepass //p' " + config(series)) }
	cli := func(series, command string) string {
		t.Helper()
		return shell("REDISCLI_AUTH='" + password(series) + "' /nyra/server/redis/" + series + "/current/usr/bin/redis-cli -s /run/nyra-redis-" +
			series + "/redis.sock " + command)
	}
	redis := func(extra object) object {
		extra["app"] = "redis"
		return extra
	}
	running := func(series, version string, port float64) {
		t.Helper()
		instance := f.stack(t, "redis@"+series)
		if instance == nil || instance["installed"] != true || instance["serviceState"] != "active" ||
			instance["version"] != version || instance["port"] != port {
			t.Fatalf("redis %s should run version %s on port %v: %v", series, version, port, instance)
		}
		if got := cli(series, "INFO server"); !strings.Contains(got, "redis_version:"+version) {
			t.Fatalf("the server is not version %s: %s", version, got)
		}
	}
	databases := func(series string) object {
		t.Helper()
		return find(f.ok(t, "viewer", "db.instances", object{}), "instances", "appId", "redis@"+series)
	}

	// due serie insieme, ognuna con dati, porta e password propri
	a, b := seriesOf(first), seriesOf(second)
	f.succeed(t, "stack.install", redis(object{"version": first}))
	f.succeed(t, "stack.install", redis(object{"version": second}))
	running(a, first, 6379)
	running(b, second, 6380)
	original := password(a)
	if len(original) < 20 || original == password(b) {
		t.Errorf("passwords should be long and different: %q %q", original, password(b))
	}
	cli(a, "-n 3 SET k v")
	if got := databases(a); got == nil || got["ok"] != true || find(got, "databases", "name", "db3")["objectCount"] != 1.0 {
		t.Errorf("unexpected databases: %v", got)
	}
	if got := databases(b); got == nil || got["ok"] != true || len(got["databases"].([]any)) != 0 {
		t.Errorf("the other series should be empty: %v", got)
	}

	// niente pacchetti di sistema, porte pubbliche o accessi dagli altri utenti
	if got := shell(packageList + " | grep -c '^ii *redis' || true"); got != "0" {
		t.Errorf("%s packages were installed in the system", got)
	}
	if got := shell(`awk '$4 == "0A" && ($2 ~ /:18EB$/ || $2 ~ /:18EC$/) {print $2}' /proc/net/tcp /proc/net/tcp6 | sort`); got != "0100007F:18EB\n0100007F:18EC" {
		t.Errorf("unexpected listening addresses: %s", got)
	}
	other := "setpriv --reuid=65534 --regid=65534 --clear-groups "
	for _, target := range []string{"-p 6379", "-s /run/nyra-redis-" + a + "/redis.sock"} {
		if got := shell(other + "/nyra/server/redis/" + a + "/current/usr/bin/redis-cli " + target + " -n 3 GET k 2>&1"); !strings.Contains(got, "NOAUTH") {
			t.Errorf("no password was required with %s: %s", target, got)
		}
	}
	for _, file := range []string{config(a), "/nyra/data/redis/" + a + "/", "/nyra/logs/redis/" + a + "/"} {
		if err := exec.Command("sh", "-c", other+"ls "+file+"* >/dev/null 2>&1 && "+other+"cat "+file).Run(); err == nil {
			t.Errorf("other users can read %s", file)
		}
	}
	if got := shell("stat -c '%a %U %G' " + config(a)); got != "640 root nyra-redis" {
		t.Errorf("unexpected permissions of the configuration: %s", got)
	}

	// una password cambiata dal file manager resta segreta e il pannello la usa
	edited := strings.Replace(shell("cat "+config(a)), original, `"con spazi e 'apici'"`, 1) + "\n"
	f.ok(t, "admin", "fs.write", object{"path": "/nyra/etc/redis/" + a, "name": "redis.conf",
		"contentBase64": base64.StdEncoding.EncodeToString([]byte(edited))})
	if got := shell("stat -c '%a %U %G' " + config(a)); got != "640 root nyra-redis" {
		t.Errorf("unexpected permissions after an edit: %s", got)
	}
	f.ok(t, "operator", "stack.service", redis(object{"series": a, "action": "restart"}))
	if got := databases(a); got == nil || got["ok"] != true || find(got, "databases", "name", "db3") == nil {
		t.Errorf("unexpected databases with a new password: %v", got)
	}
	shell("sed -i 's/^requirepass .*/requirepass " + original + "/' " + config(a))
	f.ok(t, "operator", "stack.service", redis(object{"series": a, "action": "restart"}))

	// i moduli sono spenti finché non si toglie il commento
	if got := cli(b, "MODULE LIST"); strings.Contains(got, ".so") { // vectorset è integrato
		t.Errorf("modules loaded by default: %s", got)
	}
	memory := func() string {
		return shell("grep -E '^(Rss|Pss|Private_Dirty)' /proc/$(systemctl show -P MainPID nyra-redis@" + b + ")/smaps_rollup")
	}
	before := memory()
	shell("sed -i 's/^# loadmodule/loadmodule/' " + config(b))
	f.ok(t, "operator", "stack.service", redis(object{"series": b, "action": "restart"}))
	if got := cli(b, `JSON.SET j '$' '{"a":1}'`); got != "OK" {
		t.Errorf("the JSON module does not work: %s", got)
	}
	t.Logf("without modules %s, with modules %s", before, memory())

	// l'aggiornamento conserva dati e password
	latest := ""
	for _, item := range f.ok(t, "viewer", "stack.versions", object{"app": "redis"}).(object)["versions"].([]any) {
		if item.(object)["series"] == a {
			latest = item.(object)["version"].(string)
			break
		}
	}
	f.succeed(t, "stack.upgrade", redis(object{"version": latest}))
	running(a, latest, 6379)
	if got := cli(a, "-n 3 GET k"); got != "v" || password(a) != original {
		t.Errorf("data or password lost by the upgrade: %s", got)
	}

	// rimuovere conserva i dati e non tocca l'altra serie
	f.succeed(t, "stack.remove", redis(object{"series": a}))
	running(b, second, 6380)
	f.fails(t, "admin", "stack.install", redis(object{"version": first}), "più recente")
	f.succeed(t, "stack.install", redis(object{"version": latest}))
	running(a, latest, 6379)
	if got := cli(a, "-n 3 GET k"); got != "v" {
		t.Errorf("data lost by the removal: %s", got)
	}

	for _, series := range []string{a, b} {
		f.succeed(t, "stack.remove", redis(object{"series": series, "deleteData": true}))
	}
	if got := shell("find /nyra /tmp/nyra-stack-* -type f ! -name nyra.cil 2>/dev/null; ls /etc/systemd/system /etc/logrotate.d | grep nyra | grep -vE 'nyra-(agent|server).service' || true"); got != "" {
		t.Errorf("files left behind: %s", got)
	}
}
