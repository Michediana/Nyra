package contract

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// TestMongoDBReal installa davvero MongoDB sotto /nyra. NYRA_TEST_MONGODB indica
// due versioni di serie diverse (es. "8.0.38,9.0.9"): la prima, non recente,
// viene poi aggiornata. Solo in una macchina usa e getta con systemd, come root.
func TestMongoDBReal(t *testing.T) {
	first, second, ok := strings.Cut(os.Getenv("NYRA_TEST_MONGODB"), ",")
	if !ok {
		t.Skip("set NYRA_TEST_MONGODB in a disposable machine")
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
	a, b := seriesOf(first), seriesOf(second)
	ports := map[string]string{a: "27017", b: "27018"}
	secret := func(series string) string { return "/nyra/etc/mongodb/" + series + "/admin-password" }
	client := func(series string) string {
		return "/nyra/server/mongodb/" + series + "/current/usr/bin/mongosh --quiet --port " + ports[series] + " "
	}
	mongo := func(series, script string) string {
		t.Helper()
		return shell(client(series) + "--username admin --password \"$(cat " + secret(series) + ")\" --authenticationDatabase admin nyra --eval '" + script + "'")
	}
	mongodb := func(extra object) object {
		extra["app"] = "mongodb"
		return extra
	}
	running := func(series, version string) {
		t.Helper()
		instance := f.stack(t, "mongodb@"+series)
		if instance == nil || instance["installed"] != true || instance["serviceState"] != "active" || instance["version"] != version {
			t.Fatalf("mongodb %s should run version %s: %v", series, version, instance)
		}
		if got := mongo(series, "db.version()"); got != version {
			t.Fatalf("the server answers with version %s, want %s", got, version)
		}
	}
	databases := func(series string) object {
		t.Helper()
		return find(f.ok(t, "viewer", "db.instances", object{}), "instances", "appId", "mongodb@"+series)
	}

	// due serie insieme, ognuna con dati, porta e password propri
	f.succeed(t, "stack.install", mongodb(object{"version": first}))
	f.succeed(t, "stack.install", mongodb(object{"version": second}))
	running(a, first)
	running(b, second)
	original := shell("cat " + secret(a))
	if len(original) < 20 || original == shell("cat "+secret(b)) {
		t.Error("passwords should be long and different")
	}
	mongo(a, "db.t.insertOne({ n: 1 }).acknowledged")
	if got := databases(a); got == nil || got["ok"] != true || find(got, "databases", "name", "nyra")["objectCount"] != 1.0 {
		t.Errorf("unexpected databases: %v", got)
	}
	if got := databases(b); got == nil || got["ok"] != true || find(got, "databases", "name", "nyra") != nil {
		t.Errorf("the other series should be empty: %v", got)
	}

	// un'applicazione entra con un utente suo e vede solo il suo database
	mongo(a, `db.createUser({ user: "app", pwd: "secret", roles: ["readWrite"] }).ok`)
	if got := shell(client(a) + "--username app --password secret nyra --eval 'db.t.countDocuments()'"); got != "1" {
		t.Errorf("unexpected answer for an application: %s", got)
	}

	// niente pacchetti di sistema, setuid o porte pubbliche
	if got := shell(packageList + " | grep -c '^ii *mongo' || true"); got != "0" {
		t.Errorf("%s packages were installed in the system", got)
	}
	if got := shell("find /nyra -perm /6000"); got != "" {
		t.Errorf("setuid files: %s", got)
	}
	if got := shell(`awk '$4 == "0A" && $2 ~ /:698[0-9A-F]$/ {print $2}' /proc/net/tcp /proc/net/tcp6 | sort`); got != "0100007F:6989\n0100007F:698A" {
		t.Errorf("unexpected listening addresses: %s", got)
	}
	for _, series := range []string{a, b} {
		if got := shell("ls -A /nyra/data/mongodb/" + series + " | grep -E 'setup|mongodb' || true"); got != "" {
			t.Errorf("setup files left behind: %s", got)
		}
		t.Logf("mongodb %s: %s", series, shell("grep -E '^(Rss|Pss):' /proc/$(systemctl show -P MainPID nyra-mongodb@"+series+")/smaps_rollup"))
	}

	// senza password non si legge nulla e non ci si può creare un utente
	other := "setpriv --reuid=65534 --regid=65534 --clear-groups env HOME=/tmp "
	for _, script := range []string{
		`db.adminCommand("listDatabases")`, "db.t.findOne()", `db.getSiblingDB("admin").createUser({ user: "x", pwd: "y", roles: ["root"] })`,
	} {
		out, err := exec.Command("sh", "-c", other+client(a)+"nyra --eval '"+script+"'").CombinedOutput()
		if err == nil || !strings.Contains(string(out), "requires authentication") {
			t.Errorf("%s should need a password: %v %s", script, err, out)
		}
	}
	if exec.Command("sh", "-c", other+"cat "+secret(a)).Run() == nil {
		t.Error("other users can read the password")
	}
	if exec.Command("sh", "-c", other+"ls /nyra/data/mongodb/"+a).Run() == nil {
		t.Error("other users can read the data")
	}
	if got := shell("stat -c '%a %U %G' " + secret(a)); got != "640 root nyra-mongodb" {
		t.Errorf("unexpected permissions of the password: %s", got)
	}
	if got := shell("journalctl --no-pager | grep -cF " + original + " || true"); got != "0" {
		t.Error("the password is in the system log")
	}

	// un server fermo non nasconde l'altro
	f.ok(t, "operator", "stack.service", mongodb(object{"series": a, "action": "stop"}))
	if x, y := databases(a), databases(b); x["ok"] != false || x["error"] == "" || y["ok"] != true {
		t.Errorf("unexpected answers with a stopped server: %v %v", x, y)
	}
	f.ok(t, "operator", "stack.service", mongodb(object{"series": a, "action": "start"}))
	running(a, first)

	latest := ""
	for _, item := range f.ok(t, "viewer", "stack.versions", object{"app": "mongodb"}).(object)["versions"].([]any) {
		version := item.(object)
		t.Logf("%v %v %v", version["version"], version["support"], version["supportEndsAt"])
		if latest == "" && version["series"] == a {
			latest = version["version"].(string)
		}
	}

	// la versione nuova non parte: si torna alla precedente
	dropIn := "/etc/systemd/system/nyra-mongodb@" + a + ".service.d"
	shell("mkdir -p " + dropIn + " && printf '[Service]\nExecStartPre=/bin/sh -c \"test ! -e /nyra/server/mongodb/" + a + "/current/../" +
		latest + "\"\n' > " + dropIn + "/test.conf && systemctl daemon-reload")
	started := f.ok(t, "admin", "stack.upgrade", mongodb(object{"version": latest})).(object)
	if job := f.waitJob(t, "stack.job", started["jobId"]); job["state"] != "error" {
		t.Fatalf("the upgrade should fail: %v", job)
	}
	if got := shell("readlink /nyra/server/mongodb/" + a + "/current"); got != first {
		t.Errorf("current is %s after a failed upgrade", got)
	}
	shell("rm -r " + dropIn + " && systemctl daemon-reload && systemctl reset-failed nyra-mongodb@" + a + " && systemctl start nyra-mongodb@" + a)
	running(a, first)

	f.succeed(t, "stack.upgrade", mongodb(object{"version": latest}))
	running(a, latest)

	// rimuovere conserva dati e password e non tocca l'altra serie
	f.succeed(t, "stack.remove", mongodb(object{"series": a}))
	running(b, second)
	f.fails(t, "admin", "stack.install", mongodb(object{"version": first}), "più recente")
	f.succeed(t, "stack.install", mongodb(object{"version": latest}))
	running(a, latest)
	if got := mongo(a, "db.t.countDocuments()"); got != "1" || shell("cat "+secret(a)) != original {
		t.Errorf("data or password lost: %s", got)
	}

	for _, series := range []string{a, b} {
		f.succeed(t, "stack.remove", mongodb(object{"series": series, "deleteData": true}))
	}
	if got := shell("find /nyra /tmp/nyra-stack-* -type f ! -name nyra.cil 2>/dev/null; ls /etc/systemd/system /etc/logrotate.d | grep nyra | grep -vE 'nyra-(agent|server).service' || true"); got != "" {
		t.Errorf("files left behind: %s", got)
	}
}
