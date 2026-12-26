package contract

import (
	"compress/gzip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestBackupsReal salva, ripristina e aggiorna un database vero.
// NYRA_TEST_BACKUPS indica l'app e una versione non recente, più una seconda di
// serie successiva se si vuole provare il passaggio (es.
// "mariadb,10.11.8,11.4.14"). Solo in una macchina usa e getta con systemd, come
// root.
func TestBackupsReal(t *testing.T) {
	wanted := strings.Split(os.Getenv("NYRA_TEST_BACKUPS"), ",")
	if len(wanted) < 2 {
		t.Skip("set NYRA_TEST_BACKUPS in a disposable machine")
	}
	f := startDocker(t)
	app, version := wanted[0], wanted[1]
	series := strings.Join(strings.Split(version, ".")[:2], ".")
	id := app + "@" + series
	shell := func(script string) string {
		t.Helper()
		out, err := exec.Command("sh", "-c", script).CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", script, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	bin := func(series string) string { return "/nyra/server/" + app + "/" + series + "/current/usr/bin/" }
	// run esegue uno script nel database, passandolo dallo stdin
	run := func(series, script string) string {
		t.Helper()
		var cmd *exec.Cmd
		switch app {
		case "mongodb":
			cmd = exec.Command("sh", "-c", bin(series)+`mongosh --quiet --username admin --password "$(cat /nyra/etc/mongodb/`+series+
				`/admin-password)" --authenticationDatabase admin --eval "$SCRIPT"`)
			cmd.Env = append(os.Environ(), "SCRIPT="+script)
		case "redis":
			cmd = exec.Command("sh", "-c", `REDISCLI_AUTH=$(sed -n 's/^requirepass //p' /nyra/etc/redis/`+series+`/redis.conf) `+
				bin(series)+"redis-cli -s /run/nyra-redis-"+series+"/redis.sock "+script)
		default:
			cmd = exec.Command(bin(series)+app, "--no-defaults", "--socket=/run/nyra-"+app+"-"+series+"/"+app+".sock", "-N", "-B",
				"--default-character-set=utf8mb4", "--binary-mode")
			cmd.Stdin = strings.NewReader(script)
		}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", script, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	restore := func(backup object, instance string) object {
		t.Helper()
		started := f.ok(t, "admin", "db.backup.restore", object{"id": backup["id"], "instanceId": instance}).(object)
		return f.waitJob(t, "stack.job", started["jobId"])
	}
	restored := func(backup object, instance string) {
		t.Helper()
		if job := restore(backup, instance); job["state"] != "success" {
			t.Fatalf("restore: %v\n%s", job["error"], job["log"])
		}
	}

	f.succeed(t, "stack.install", object{"app": app, "version": version})

	// il nome del database e il suo contenuto li sceglie chi lo usa
	const name = "-ne`go/zio è"
	const quoted = "`-ne``go/zio è`"
	var fill, change, check, want string
	switch app {
	case "mongodb":
		fill = `const d = db.getSiblingDB("negozio"); d.a.insertMany([{_id: 1, t: "è"}, {_id: 2}]); d.a.createIndex({t: 1}, {unique: false, name: "t1"}); db.getSiblingDB("altro").b.insertOne({_id: 9}).acknowledged`
		change = `const d = db.getSiblingDB("negozio"); d.a.deleteMany({}); d.dopo.insertOne({_id: 1}); db.getSiblingDB("altro").b.insertOne({_id: 10}).acknowledged`
		check = `const d = db.getSiblingDB("negozio"); JSON.stringify([d.a.find().sort({_id: 1}).toArray(), d.a.getIndexes().map(i => i.name), d.getCollectionNames(), db.getSiblingDB("altro").b.countDocuments()])`
		want = `[[{"_id":1,"t":"è"},{"_id":2}],["_id_","t1"],["a"],2]`
	case "redis":
		fill, change, check, want = "SET k 'uno è' && "+"true", "SET k due", "GET k", "uno è"
	default:
		fill = "CREATE DATABASE " + quoted + " CHARACTER SET latin1; USE " + quoted + ";\n" +
			"CREATE TABLE t (id INT PRIMARY KEY, b BLOB, s TEXT CHARACTER SET utf8mb4) ENGINE=InnoDB; INSERT INTO t VALUES (1, 0x00FF0A, '😀 \\\\! touch /tmp/pwned');\n" +
			"CREATE TABLE figlia (id INT, FOREIGN KEY (id) REFERENCES t (id)); INSERT INTO figlia VALUES (1);\n" +
			"CREATE TABLE `x\n\\! touch /tmp/pwned\nz` (id INT);\n" +
			"CREATE TABLE grosso (b LONGBLOB); INSERT INTO grosso VALUES (REPEAT(0x00FF, 5500000));\n" +
			"CREATE VIEW v AS SELECT id FROM t;\n" +
			"CREATE TRIGGER g BEFORE INSERT ON t FOR EACH ROW SET NEW.s = 'trigger';\n" +
			"CREATE FUNCTION f() RETURNS INT DETERMINISTIC RETURN 42;\n" +
			"CREATE EVENT e ON SCHEDULE EVERY 1 YEAR DO DELETE FROM t;\n" +
			"CREATE USER sito@localhost IDENTIFIED BY 'segreta'; GRANT ALL ON " + quoted + ".* TO sito@localhost;\n" +
			"CREATE DATABASE altro; CREATE TABLE altro.b (id INT); INSERT INTO altro.b VALUES (9);\n"
		change = "USE " + quoted + "; DELETE FROM figlia; DELETE FROM t; DELETE FROM grosso; CREATE TABLE dopo (id INT); INSERT INTO altro.b VALUES (10);\n"
		check = "USE " + quoted + "; SELECT CONCAT_WS('|', HEX(b), s, (SELECT COUNT(*) FROM v), f(), @@character_set_database, (SELECT LENGTH(b) FROM grosso)) FROM t;\n" +
			"SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = DATABASE();\n" +
			"SELECT COUNT(*) FROM information_schema.triggers WHERE trigger_schema = DATABASE();\n" +
			"SELECT COUNT(*) FROM information_schema.events WHERE event_schema = DATABASE();\n" +
			"SELECT COUNT(*) FROM altro.b;\n"
		want = "00FF0A|😀 \\\\! touch /tmp/pwned|1|42|latin1|11000000\n5\n1\n1\n2"
	}
	run(series, fill)

	f.succeed(t, "db.backup.create", object{"instanceId": id})
	list := f.backups(t)
	wantCount, database := 2, any(name)
	if app == "redis" {
		wantCount, database = 1, nil
	} else if app == "mongodb" {
		database = "negozio"
	}
	if len(list) != wantCount {
		t.Fatalf("unexpected backups: %v", list)
	}
	var backup object
	for _, item := range list {
		if item.(object)["database"] == database {
			backup = item.(object)
		}
	}
	if backup == nil {
		t.Fatalf("missing backup of %v: %v", database, list)
	}
	if got := shell("find /nyra/backups -perm /077; find /nyra/backups ! -user root; find /nyra/backups -name '*partial*'"); got != "" {
		t.Errorf("unexpected files: %s", got)
	}
	if got := shell("stat -c %a /nyra/backups"); got != "700" {
		t.Errorf("the folder has mode %s", got)
	}

	// torna tutto com'era, e ciò che c'era prima resta in un altro backup
	run(series, change)
	restored(backup, id)
	if got := run(series, check); got != want {
		t.Errorf("after the restore:\n%s\nwant:\n%s", got, want)
	}
	if _, err := os.Stat("/tmp/pwned"); err == nil {
		t.Error("the content of a backup was executed as root")
	}
	if len(f.backups(t)) != wantCount+1 {
		t.Errorf("the replaced data should be saved: %v", f.backups(t))
	}
	if app == "mariadb" || app == "mysql" {
		if got := shell("MYSQL_PWD=segreta " + bin(series) + app + " --no-defaults --protocol=tcp --host=127.0.0.1 --user=sito -N -e 'SELECT COUNT(*) FROM t' --default-character-set=utf8mb4 '--database=" + name + "'"); got != "1" {
			t.Errorf("the site lost its access: %s", got)
		}
		if got := run(series, "SELECT @@global.max_allowed_packet"); got != map[string]string{"mariadb": "16777216", "mysql": "67108864"}[app] {
			t.Errorf("max_allowed_packet was left at %s", got)
		}
		// un database eliminato torna
		run(series, "DROP DATABASE "+quoted+";")
		restored(backup, id)
		if got := run(series, check); got != want {
			t.Errorf("after restoring a dropped database: %s", got)
		}
	}
	if app == "redis" {
		state := "$(stat -c '%U %a' /nyra/data/redis/" + series + "/dump.rdb); ls /nyra/data/redis/" + series
		if got := shell("echo " + state); got != "nyra-redis 600\ndump.rdb" {
			t.Errorf("unexpected data: %s", got)
		}
		// un file che Redis non sa leggere: tornano i dati di prima
		run(series, "SET k attuale")
		broken := "20990101T000000Z_manual.rdb.gz"
		file, err := os.Create(filepath.Join("/nyra/backups/redis", series, broken))
		must(t, err)
		writer := gzip.NewWriter(file)
		writer.Write([]byte("REDIS0011 non è un vero file"))
		must(t, writer.Close())
		must(t, file.Close())
		if job := restore(object{"id": id + "/" + broken}, id); job["state"] != "error" || !strings.Contains(job["error"].(string), "tornano i dati di prima") {
			t.Errorf("the restore should fail: %v", job)
		}
		if got := run(series, "GET k"); got != "attuale" {
			t.Errorf("data lost by a failed restore: %s", got)
		}
		must(t, os.Remove(file.Name()))
		run(series, "CONFIG SET appendonly yes")
		if job := restore(backup, id); job["state"] != "error" || !strings.Contains(job["error"].(string), "appendonly") {
			t.Errorf("with appendonly the restore should be refused: %v", job)
		}
		run(series, "CONFIG SET appendonly no")
		restored(backup, id)
	}

	// l'aggiornamento parte, tocca i dati e poi fallisce: torna tutto com'era
	latest := ""
	for _, item := range f.ok(t, "viewer", "stack.versions", object{"app": app}).(object)["versions"].([]any) {
		if item.(object)["series"] == series {
			latest = item.(object)["version"].(string)
			break
		}
	}
	service := "nyra-" + app + "@" + series
	data := "/nyra/data/" + app + "/" + series
	dropIn := "/etc/systemd/system/" + service + ".service.d"
	shell("mkdir -p " + dropIn + " && printf '[Service]\nExecStartPost=/bin/sh -c \"test $(readlink /nyra/server/" + app + "/" + series +
		"/current) != " + latest + " || { touch " + data + "/toccato; exit 1; }\"\nRestart=no\n' > " + dropIn + "/test.conf && systemctl daemon-reload")
	before := run(series, check)
	started := f.ok(t, "admin", "stack.upgrade", object{"app": app, "version": latest}).(object)
	if job := f.waitJob(t, "stack.job", started["jobId"]); job["state"] != "error" || !strings.Contains(job["log"].(string), "copio i dati") {
		t.Fatalf("the upgrade should fail: %v", job)
	}
	shell("rm -r " + dropIn + " && systemctl daemon-reload")
	if got := f.stack(t, id); got["version"] != version || got["serviceState"] != "active" {
		t.Errorf("unexpected instance after a failed upgrade: %v", got)
	}
	if got := run(series, check); got != before {
		t.Errorf("data changed by a failed upgrade: %s", got)
	}
	if got := shell("ls -d " + data + "/toccato " + data + ".* 2>/dev/null || true"); got != "" {
		t.Errorf("the previous data were not restored: %s", got)
	}

	f.succeed(t, "stack.upgrade", object{"app": app, "version": latest})
	if got := run(series, check); got != before {
		t.Errorf("data changed by the upgrade: %s", got)
	}
	if got := shell("ls -d " + data + ".* 2>/dev/null || true"); got != "" {
		t.Errorf("the copy should be deleted: %s", got)
	}

	// in una serie più recente sì, in una più vecchia no
	if len(wanted) > 2 {
		next := strings.Join(strings.Split(wanted[2], ".")[:2], ".")
		f.succeed(t, "stack.install", object{"app": app, "version": wanted[2]})
		restored(backup, app+"@"+next)
		if app != "redis" {
			want = strings.TrimSuffix(strings.TrimSuffix(want, "2"), "\n")
			run(next, "CREATE DATABASE altro; CREATE TABLE altro.b (id INT);")
			want += "\n0"
		}
		if got := run(next, check); got != want {
			t.Errorf("in %s: %s", next, got)
		}
		f.succeed(t, "db.backup.create", object{"instanceId": app + "@" + next})
		f.fails(t, "admin", "db.backup.restore", object{"id": f.backups(t)[0].(object)["id"], "instanceId": id}, "più vecchio")
	}

	// i backup sopravvivono all'app
	count := len(f.backups(t))
	f.succeed(t, "stack.remove", object{"app": app, "series": series, "deleteData": true})
	if len(f.backups(t)) != count {
		t.Error("removing the app should keep the backups")
	}
	if got := shell("ls -d /tmp/nyra-backup-* 2>/dev/null || true"); got != "" {
		t.Errorf("files left behind: %s", got)
	}
}
