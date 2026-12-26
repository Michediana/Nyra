package contract

import (
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// TestDatabasesReal crea database e utenti in un server vero. NYRA_TEST_DATABASES
// indica app e versione (es. "mysql,8.4.13"). Solo in una macchina usa e getta
// con systemd, come root.
func TestDatabasesReal(t *testing.T) {
	app, version, ok := strings.Cut(os.Getenv("NYRA_TEST_DATABASES"), ",")
	if !ok {
		t.Skip("set NYRA_TEST_DATABASES in a disposable machine")
	}
	f := startDocker(t)
	series := strings.Join(strings.Split(version, ".")[:2], ".")
	id := app + "@" + series
	bin := "/nyra/server/" + app + "/" + series + "/current/usr/bin/"
	f.succeed(t, "stack.install", object{"app": app, "version": version})
	port := f.dbInstance(t, id)["port"].(float64)
	if len(f.dbInstance(t, id)["users"].([]any)) != 0 {
		t.Errorf("only the users of the sites should be listed: %v", f.dbInstance(t, id))
	}
	shell := func(env, script string) (string, error) {
		cmd := exec.Command("sh", "-c", script)
		cmd.Env = append(os.Environ(), env)
		out, err := cmd.CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	// as prova a scrivere nel database come farebbe un sito
	as := func(user, password, database string) bool {
		t.Helper()
		var out string
		var err error
		if app == "mongodb" {
			out, err = shell("P="+password, bin+`mongosh --quiet --port `+toJSON(port)+` --username '`+user+`' --password "$P" --authenticationDatabase admin '`+
				database+`' --eval 'db.t.insertOne({a: 1}); db.t.createIndex({a: 1}); db.t.countDocuments()'`)
		} else {
			out, err = shell("MYSQL_PWD="+password, bin+app+" --no-defaults --default-character-set=utf8mb4 --protocol=tcp --host=127.0.0.1 --port="+toJSON(port)+
				" --user='"+user+"' --database='"+database+"' -N -e 'CREATE TABLE IF NOT EXISTS t (a INT); INSERT INTO t VALUES (1); SELECT COUNT(*) FROM t'")
		}
		if err != nil && !strings.Contains(out, "denied") && !strings.Contains(out, "not authorized") && !strings.Contains(out, "Authentication failed") {
			t.Errorf("%s in %s: %v %s", user, database, err, out)
		}
		return err == nil
	}
	root := func(script string) string {
		t.Helper()
		var out string
		var err error
		if app == "mongodb" {
			out, err = shell("SCRIPT="+script, bin+`mongosh --quiet --port `+toJSON(port)+` --username admin --password "$(cat /nyra/etc/mongodb/`+series+
				`/admin-password)" --authenticationDatabase admin --eval "$SCRIPT"`)
		} else {
			out, err = shell("SCRIPT="+script, `printf '%s' "$SCRIPT" | `+bin+app+" --no-defaults --socket=/run/nyra-"+app+"-"+series+"/"+app+".sock -N -B")
		}
		if err != nil {
			t.Fatalf("%s: %s", script, out)
		}
		return out
	}

	// nessun altro utente deve vedere le password tra i processi
	seen, stop := make(chan string, 1), make(chan struct{})
	go func() {
		for {
			select {
			case <-stop:
				seen <- ""
				return
			case <-time.After(2 * time.Millisecond):
			}
			if out, _ := exec.Command("sh", "-c", "cat /proc/[0-9]*/cmdline 2>/dev/null | tr '\\0' ' '").Output(); strings.Contains(string(out), "Segret") {
				seen <- string(out)
				return
			}
		}
	}()
	const first, second = `Segreta-'"\;1è $(id)`, `Segret2\' OR '1'='1`
	with := func(extra object) object {
		extra["instanceId"] = id
		return extra
	}
	f.ok(t, "admin", "db.database.create", with(object{"name": "sito_a", "username": "sito_a", "password": first}))
	f.ok(t, "admin", "db.user.create", with(object{"username": "sito-b", "password": second, "databases": []string{}}))
	f.ok(t, "admin", "db.database.create", with(object{"name": "sitoXa", "username": "sito-b"}))
	close(stop)
	if out := <-seen; out != "" {
		t.Errorf("a password is visible: %s", out)
	}

	check := func(want map[string]bool) {
		t.Helper()
		for key, allowed := range want {
			fields := strings.Split(key, " ")
			password := map[string]string{"sito_a": first, "sito-b": second}[fields[0]]
			if got := as(fields[0], password, fields[1]); got != allowed {
				t.Errorf("%s: access %v, want %v", key, got, allowed)
			}
		}
	}
	// "_" non deve valere come carattere qualunque
	check(map[string]bool{"sito_a sito_a": true, "sito_a sitoXa": false, "sito-b sitoXa": true, "sito-b sito_a": false})
	if as("sito_a", "sbagliata1", "sito_a") {
		t.Error("a wrong password was accepted")
	}
	if got := find(f.dbInstance(t, id), "databases", "name", "sito_a"); got == nil || got["system"] != false {
		t.Errorf("the new database should be listed: %v", got)
	}
	f.fails(t, "admin", "db.database.create", with(object{"name": "sito_a"}), "esiste già")
	f.fails(t, "admin", "db.user.create", with(object{"username": "sito_a", "password": first, "databases": []string{}}), "esiste già")

	// spostare l'accesso, poi cambiare la sola password
	f.ok(t, "admin", "db.user.update", with(object{"username": "sito-b", "databases": []string{"sito_a"}}))
	check(map[string]bool{"sito-b sitoXa": false, "sito-b sito_a": true})
	f.ok(t, "admin", "db.user.update", with(object{"username": "sito-b", "password": "Segret3-nuova"}))
	if as("sito-b", second, "sito_a") || !as("sito-b", "Segret3-nuova", "sito_a") {
		t.Error("the password was not changed")
	}
	if got := f.access(t, id, "sito-b"); got != "sito_a" {
		t.Errorf("unexpected access: %s", got)
	}

	// utenti creati a mano: un accesso in sola lettura non diventa in scrittura
	if app == "mongodb" {
		root(`db = db.getSiblingDB("admin"); db.createUser({user: "lettore", pwd: "Lettore-12", roles: [{role: "read", db: "sito_a"}]}); db.createUser({user: "capo", pwd: "Capo-1234", roles: [{role: "readWriteAnyDatabase", db: "admin"}]}); db.getSiblingDB("sito_a").createUser({user: "vecchio", pwd: "x", roles: ["readWrite"]})`)
	} else {
		root("CREATE USER lettore@localhost IDENTIFIED BY 'Lettore-12'; GRANT SELECT ON `sito\\_a`.* TO lettore@localhost WITH GRANT OPTION; " +
			"CREATE USER capo@localhost IDENTIFIED BY 'Capo-1234'; GRANT ALL ON *.* TO capo@localhost; CREATE USER vecchio@'10.0.0.%' IDENTIFIED BY 'x'")
	}
	users := f.dbInstance(t, id)
	if u := find(users, "users", "name", "capo"); u == nil || u["allDatabases"] != true {
		t.Errorf("unexpected user: %v", u)
	}
	if u := find(users, "users", "name", "vecchio"); u == nil || u["managed"] != false {
		t.Errorf("unexpected user: %v", u)
	}
	f.fails(t, "admin", "db.user.delete", with(object{"username": "vecchio"}), "non si può modificare")
	f.fails(t, "admin", "db.user.update", with(object{"username": "capo", "databases": []string{}}), "tutti i database")
	f.ok(t, "admin", "db.user.update", with(object{"username": "lettore", "databases": []string{"sito_a", "sitoXa"}}))
	if as("lettore", "Lettore-12", "sito_a") || !as("lettore", "Lettore-12", "sitoXa") {
		t.Error("the read-only access should be kept as it was")
	}
	f.ok(t, "admin", "db.user.update", with(object{"username": "lettore", "databases": []string{"sitoXa"}}))
	if got := f.access(t, id, "lettore"); got != "sitoXa" {
		t.Errorf("unexpected access: %s", got)
	}

	// eliminato e ripristinato: i dati tornano, gli accessi no
	f.succeed(t, "db.database.delete", with(object{"name": "sito_a"}))
	if find(f.dbInstance(t, id), "databases", "name", "sito_a") != nil || f.access(t, id, "sito_a") != "" || f.access(t, id, "sito-b") != "" {
		t.Errorf("something of the database remains: %v", f.dbInstance(t, id))
	}
	f.succeed(t, "db.backup.restore", object{"id": f.backups(t)[0].(object)["id"], "instanceId": id})
	if as("sito_a", first, "sito_a") {
		t.Error("a restored database should not be accessible to its old users")
	}
	f.ok(t, "admin", "db.user.update", with(object{"username": "sito_a", "databases": []string{"sito_a"}}))
	if !as("sito_a", first, "sito_a") {
		t.Error("the access should be back")
	}

	f.ok(t, "admin", "db.user.delete", with(object{"username": "sito_a"}))
	if as("sito_a", first, "sito_a") || f.access(t, id, "sito_a") != "-" {
		t.Error("the user should be gone")
	}
	out, _ := shell("", "ls -d /tmp/nyra-mongo-* /tmp/nyra-backup-* 2>/dev/null; grep -rl Segret "+f.audit+" /nyra/logs 2>/dev/null; journalctl --no-pager | grep Segret")
	if out != "" {
		t.Errorf("files or passwords left behind: %s", out)
	}
}
