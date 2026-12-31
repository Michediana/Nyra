package contract

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// TestMySQLReal installa davvero MySQL sotto /nyra. NYRA_TEST_MYSQL indica due
// versioni di serie diverse (es. "8.4.11,26.10.0.1"): la prima, non recente,
// viene poi aggiornata. Solo in una macchina usa e getta con systemd, come root.
func TestMySQLReal(t *testing.T) {
	first, second, ok := strings.Cut(os.Getenv("NYRA_TEST_MYSQL"), ",")
	if !ok {
		t.Skip("set NYRA_TEST_MYSQL in a disposable machine")
	}
	f := startDocker(t)
	seriesOf := func(version string) string { return strings.Join(strings.Split(version, ".")[:2], ".") }
	shell := func(script string) string {
		t.Helper()
		out, err := exec.Command("sh", "-c", script).CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", script, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	client := func(series string) string { return "/nyra/server/mysql/" + series + "/current/usr/bin/mysql" }
	sql := func(series, query string) string {
		t.Helper()
		return shell(client(series) + " --defaults-file=/nyra/etc/mysql/" + series + `/my.cnf -N -B -e "` + query + `"`)
	}
	mysql := func(extra object) object {
		extra["app"] = "mysql"
		return extra
	}
	running := func(series, version string, port float64) {
		t.Helper()
		instance := f.stack(t, "mysql@"+series)
		if instance == nil || instance["installed"] != true || instance["serviceState"] != "active" ||
			instance["version"] != version || instance["port"] != port {
			t.Fatalf("mysql %s should run version %s on port %v: %v", series, version, port, instance)
		}
		// il server chiama 8.4.13 anche la 8.4.13.1
		if got := sql(series, "SELECT VERSION()"); !strings.HasPrefix(version+".", got+".") {
			t.Fatalf("the server answers with version %s, want %s", got, version)
		}
	}

	// due serie insieme, ognuna con i propri dati
	a, b := seriesOf(first), seriesOf(second)
	f.succeed(t, "stack.install", mysql(object{"version": first}))
	f.succeed(t, "stack.install", mysql(object{"version": second}))
	running(a, first, 3306)
	running(b, second, 3307)
	sql(a, "CREATE DATABASE nyra; CREATE TABLE nyra.t (id INT); INSERT INTO nyra.t VALUES (1)")
	for id, want := range map[string]bool{"mysql@" + a: true, "mysql@" + b: false} {
		instance := find(f.ok(t, "viewer", "db.instances", object{}), "instances", "appId", id)
		if instance == nil || instance["ok"] != true || (find(instance, "databases", "name", "nyra") != nil) != want {
			t.Errorf("unexpected databases for %s: %v", id, instance)
		}
	}

	// un'applicazione entra dalla rete locale con la propria password
	sql(a, "CREATE USER app@localhost IDENTIFIED BY 'secret'; GRANT ALL ON nyra.* TO app@localhost")
	tcp := client(a) + " --no-defaults --host=127.0.0.1 --port=3306 -N "
	if got := shell("MYSQL_PWD=secret " + tcp + "--user=app -e 'SELECT id FROM nyra.t'"); got != "1" {
		t.Errorf("unexpected answer over TCP: %s", got)
	}

	// niente pacchetti di sistema, setuid, porte pubbliche o accessi come root
	if got := shell(packageList + " | grep -c '^ii *mysql' || true"); got != "0" {
		t.Errorf("%s packages were installed in the system", got)
	}
	if got := shell("find /nyra -perm /6000"); got != "" {
		t.Errorf("setuid files: %s", got)
	}
	for _, series := range []string{a, b} {
		pid := shell("systemctl show -P MainPID nyra-mysql@" + series)
		listening := shell(`for l in $(ls -l /proc/` + pid + `/fd | sed -n 's/.*socket:\[\(.*\)\]/\1/p'); do awk -v l=$l '$4 == "0A" && $10 == l {print $2}' /proc/net/tcp /proc/net/tcp6; done`)
		if want := map[string]string{a: "0100007F:0CEA", b: "0100007F:0CEB"}[series]; listening != want {
			t.Errorf("mysql %s listens on %q, want %s", series, listening, want)
		}
		if got := sql(series, "SELECT GROUP_CONCAT(plugin) FROM mysql.user WHERE user='root' OR authentication_string=''"); got != "auth_socket" {
			t.Errorf("mysql %s: unexpected accounts: %s", series, got)
		}
		t.Logf("mysql %s: %s", series, shell("grep -E '^(Rss|Pss):' /proc/"+pid+"/smaps_rollup"))
	}
	other := "setpriv --reuid=65534 --regid=65534 --clear-groups "
	for _, command := range []string{
		other + client(a) + " --no-defaults --socket=/run/nyra-mysql-" + a + "/mysql.sock --user=root -e 'SELECT 1'",
		tcp + "--user=root -e 'SELECT 1'",
	} {
		if out, err := exec.Command("sh", "-c", command).CombinedOutput(); err == nil || !strings.Contains(string(out), "Access denied") {
			t.Errorf("root should enter only from the socket as system root: %v %s", err, out)
		}
	}
	if err := exec.Command("sh", "-c", other+"ls /nyra/data/mysql/"+a).Run(); err == nil {
		t.Error("other users can read the data")
	}

	latest := ""
	for _, item := range f.ok(t, "viewer", "stack.versions", object{"app": "mysql"}).(object)["versions"].([]any) {
		version := item.(object)
		t.Logf("%v %v", version["version"], version["support"])
		if latest == "" && version["series"] == a {
			latest = version["version"].(string)
		}
	}

	// la versione nuova non parte: si torna alla precedente
	dropIn := "/etc/systemd/system/nyra-mysql@" + a + ".service.d"
	shell("mkdir -p " + dropIn + " && printf '[Service]\nExecStartPre=/bin/sh -c \"test ! -e /nyra/server/mysql/" + a + "/current/../" +
		latest + "\"\n' > " + dropIn + "/test.conf && systemctl daemon-reload")
	started := f.ok(t, "admin", "stack.upgrade", mysql(object{"version": latest})).(object)
	if job := f.waitJob(t, "stack.job", started["jobId"]); job["state"] != "error" {
		t.Fatalf("the upgrade should fail: %v", job)
	}
	if got := shell("readlink /nyra/server/mysql/" + a + "/current"); got != first {
		t.Errorf("current is %s after a failed upgrade", got)
	}
	shell("rm -r " + dropIn + " && systemctl daemon-reload && systemctl reset-failed nyra-mysql@" + a + " && systemctl start nyra-mysql@" + a)
	running(a, first, 3306)

	f.succeed(t, "stack.upgrade", mysql(object{"version": latest}))
	running(a, latest, 3306)
	if got := sql(a, "SELECT COUNT(*) FROM nyra.t"); got != "1" {
		t.Errorf("data lost by the upgrade: %s", got)
	}

	// rimuovere conserva i dati e non tocca l'altra serie
	f.succeed(t, "stack.remove", mysql(object{"series": a}))
	running(b, second, 3307)
	f.fails(t, "admin", "stack.install", mysql(object{"version": first}), "più recente")
	f.succeed(t, "stack.install", mysql(object{"version": latest}))
	running(a, latest, 3306)
	if got := sql(a, "SELECT COUNT(*) FROM nyra.t"); got != "1" {
		t.Errorf("data lost by the removal: %s", got)
	}

	for _, series := range []string{a, b} {
		f.succeed(t, "stack.remove", mysql(object{"series": series, "deleteData": true}))
	}
	if got := shell("find /nyra /tmp/nyra-stack-* -type f ! -name nyra.cil 2>/dev/null; ls /etc/systemd/system /etc/logrotate.d | grep nyra | grep -vE 'nyra-(agent|server).service' || true"); got != "" {
		t.Errorf("files left behind: %s", got)
	}
}
