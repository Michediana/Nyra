package contract

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// TestStackReal installa davvero MariaDB sotto /nyra. NYRA_TEST_STACK indica due
// versioni di serie diverse (es. "10.11.8,11.4.14"): la prima viene poi
// aggiornata. Solo in una macchina usa e getta con systemd, come root.
func TestStackReal(t *testing.T) {
	first, second, ok := strings.Cut(os.Getenv("NYRA_TEST_STACK"), ",")
	if !ok {
		t.Skip("set NYRA_TEST_STACK in a disposable machine")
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
	sql := func(series, query string) string {
		t.Helper()
		return shell("/nyra/server/mariadb/" + series + "/current/usr/bin/mariadb --defaults-file=/nyra/etc/mariadb/" +
			series + "/my.cnf -N -B -e '" + query + "'")
	}
	mariadb := func(extra object) object {
		extra["app"] = "mariadb"
		return extra
	}
	failed := func(operation string, payload object) string {
		t.Helper()
		started := f.ok(t, "admin", operation, payload).(object)
		job := f.waitJob(t, "stack.job", started["jobId"])
		if job["state"] != "error" {
			t.Fatalf("%s should fail: %v", operation, job)
		}
		return job["log"].(string)
	}
	running := func(series, version string) {
		t.Helper()
		instance := f.stack(t, "mariadb@"+series)
		if instance == nil || instance["installed"] != true || instance["serviceState"] != "active" || instance["version"] != version {
			t.Fatalf("mariadb %s should run version %s: %v", series, version, instance)
		}
		if got := sql(series, "SELECT VERSION()"); !strings.HasPrefix(got, version+"-") {
			t.Fatalf("the server answers with version %s, want %s", got, version)
		}
	}

	// due serie insieme, ognuna con i propri dati
	a, b := seriesOf(first), seriesOf(second)
	f.succeed(t, "stack.install", mariadb(object{"version": first}))
	f.succeed(t, "stack.install", mariadb(object{"version": second}))
	running(a, first)
	running(b, second)
	sql(a, "CREATE DATABASE nyra; CREATE TABLE nyra.t (id INT); INSERT INTO nyra.t VALUES (1)")
	for id, want := range map[string]bool{"mariadb@" + a: true, "mariadb@" + b: false} {
		instance := find(f.ok(t, "viewer", "db.instances", object{}), "instances", "appId", id)
		if instance == nil || instance["ok"] != true || (find(instance, "databases", "name", "nyra") != nil) != want {
			t.Errorf("unexpected databases for %s: %v", id, instance)
		}
	}

	// niente pacchetti di sistema, setuid, porte pubbliche o accessi anonimi
	if got := shell(packageList + " | grep -c '^ii *mariadb' || true"); got != "0" {
		t.Errorf("%s packages were installed in the system", got)
	}
	if got := shell("find /nyra -perm /6000"); got != "" {
		t.Errorf("setuid files: %s", got)
	}
	if got := sql(a, `SELECT @@bind_address`); got != "127.0.0.1" {
		t.Errorf("listening on %s", got)
	}
	if got := sql(a, `SELECT COUNT(*) FROM mysql.global_priv WHERE User=""`); got != "0" {
		t.Errorf("%s anonymous users", got)
	}
	if out, err := exec.Command("setpriv", "--reuid=65534", "--clear-groups", "/nyra/server/mariadb/"+a+"/current/usr/bin/mariadb",
		"--no-defaults", "--socket=/run/nyra-mariadb-"+a+"/mariadb.sock", "--user=root", "-e", "SELECT 1").CombinedOutput(); err == nil ||
		!strings.Contains(string(out), "Access denied") {
		t.Errorf("other users should not enter as root: %v %s", err, out)
	}

	latest := ""
	for _, item := range f.ok(t, "viewer", "stack.versions", object{"app": "mariadb"}).(object)["versions"].([]any) {
		if item.(object)["series"] == a {
			latest = item.(object)["version"].(string)
			break
		}
	}

	// un server irraggiungibile non ferma la versione attiva
	shell("cp /etc/hosts /tmp/hosts && echo 127.0.0.1 archive.mariadb.org >> /etc/hosts; sleep 6") // l'agent lo ricorda per 5 secondi
	failed("stack.upgrade", mariadb(object{"version": latest}))
	shell("cat /tmp/hosts > /etc/hosts; sleep 6") // l'agent lo ricorda per 5 secondi
	running(a, first)

	// la versione nuova non parte: si torna alla precedente
	dropIn := "/etc/systemd/system/nyra-mariadb@" + a + ".service.d"
	shell("mkdir -p " + dropIn + " && printf '[Service]\nExecStartPre=/bin/sh -c \"test ! -e /nyra/server/mariadb/" + a + "/current/../" +
		latest + "\"\n' > " + dropIn + "/test.conf && systemctl daemon-reload")
	failed("stack.upgrade", mariadb(object{"version": latest}))
	if got := shell("readlink /nyra/server/mariadb/" + a + "/current"); got != first {
		t.Errorf("current is %s after a failed upgrade", got)
	}
	shell("rm -r " + dropIn + " && systemctl daemon-reload && systemctl reset-failed nyra-mariadb@" + a + " && systemctl start nyra-mariadb@" + a)
	running(a, first)

	f.succeed(t, "stack.upgrade", mariadb(object{"version": latest}))
	running(a, latest)
	if got := sql(a, "SELECT COUNT(*) FROM nyra.t"); got != "1" {
		t.Errorf("data lost by the upgrade: %s", got)
	}

	// rimuovere conserva i dati e non tocca l'altra serie
	f.succeed(t, "stack.remove", mariadb(object{"series": a}))
	if got := f.stack(t, "mariadb@"+a); got["installed"] != false {
		t.Errorf("unexpected status after removal: %v", got)
	}
	running(b, second)
	f.succeed(t, "stack.install", mariadb(object{"version": latest}))
	running(a, latest)
	if got := sql(a, "SELECT COUNT(*) FROM nyra.t"); got != "1" {
		t.Errorf("data lost by the removal: %s", got)
	}

	for _, series := range []string{a, b} {
		f.succeed(t, "stack.remove", mariadb(object{"series": series, "deleteData": true}))
	}
	if got := shell("find /nyra /tmp/nyra-stack-* -type f ! -name nyra.cil 2>/dev/null; ls /etc/systemd/system | grep nyra | grep -vE 'nyra-(agent|server).service' || true"); got != "" {
		t.Errorf("files left behind: %s", got)
	}
}
