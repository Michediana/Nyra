package contract

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// TestPostgreSQLReal installa davvero PostgreSQL sotto /nyra e prova database,
// utenti e backup. NYRA_TEST_POSTGRESQL indica due versioni di serie diverse, in
// ordine (es. "17.10,18.6"): la prima, non recente, viene poi aggiornata. Solo in
// una macchina usa e getta con systemd, come root.
func TestPostgreSQLReal(t *testing.T) {
	first, second, ok := strings.Cut(os.Getenv("NYRA_TEST_POSTGRESQL"), ",")
	if !ok {
		t.Skip("set NYRA_TEST_POSTGRESQL in a disposable machine")
	}
	f := startDocker(t)
	a, _, _ := strings.Cut(first, ".")
	b, _, _ := strings.Cut(second, ".")
	id := "postgresql@" + a
	ports := map[string]string{a: "5432", b: "5433"}
	bin := func(series string) string { return "/nyra/server/postgresql/" + series + "/current/usr/bin/" }
	shell := func(script string) string {
		t.Helper()
		out, err := exec.Command("sh", "-c", script).CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", script, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	psql := func(series, host, user, password, database, script string) (string, error) {
		cmd := exec.Command(bin(series)+"psql", "-X", "-q", "-A", "-t", "-w", "-v", "ON_ERROR_STOP=1",
			"-h", host, "-p", ports[series], "-U", user, "-d", database)
		cmd.Env, cmd.Stdin = append(os.Environ(), "PGPASSWORD="+password), strings.NewReader(script)
		out, err := cmd.CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	root := func(series, database, script string) string {
		t.Helper()
		out, err := psql(series, "/run/nyra-postgresql-"+series, "postgres", "", database, script)
		if err != nil {
			t.Fatalf("%s: %s", script, out)
		}
		return out
	}
	// as entra come farebbe un sito
	as := func(user, password, database, script string) (string, error) {
		return psql(a, "127.0.0.1", user, password, database, script)
	}
	must := func(user, password, database, script, want string) {
		t.Helper()
		if out, err := as(user, password, database, script); err != nil || out != want {
			t.Errorf("%s in %s: %s: %v %q, want %q", user, database, script, err, out, want)
		}
	}
	refused := func(user, password, database, script, want string) {
		t.Helper()
		if out, err := as(user, password, database, script); err == nil || !strings.Contains(out, want) {
			t.Errorf("%s in %s: %s: should be refused: %v %q", user, database, script, err, out)
		}
	}
	postgresql := func(extra object) object {
		extra["app"] = "postgresql"
		return extra
	}
	running := func(series, version string) {
		t.Helper()
		instance := f.stack(t, "postgresql@"+series)
		if instance == nil || instance["installed"] != true || instance["serviceState"] != "active" || instance["version"] != version {
			t.Fatalf("postgresql %s should run version %s: %v", series, version, instance)
		}
		if got := root(series, "postgres", "SHOW server_version"); !strings.HasPrefix(got+" ", version+" ") {
			t.Fatalf("the server answers with version %s, want %s", got, version)
		}
	}
	with := func(extra object) object {
		if extra["instanceId"] == nil {
			extra["instanceId"] = id
		}
		return extra
	}
	names := func(series string) string {
		return root(series, "postgres", "SELECT string_agg(datname, ',' ORDER BY datname) FROM pg_database; "+
			"SELECT count(*) FROM pg_roles WHERE rolname LIKE 'nyra:%'")
	}

	f.succeed(t, "stack.install", postgresql(object{"version": first}))
	f.succeed(t, "stack.install", postgresql(object{"version": second}))
	running(a, first)
	running(b, second)
	if got := root(a, "postgres", "SHOW data_checksums; SHOW server_encoding; SELECT datcollate FROM pg_database WHERE datname = 'postgres'"); got != "on\nUTF8\nC.UTF-8" {
		t.Errorf("unexpected settings: %s", got)
	}
	if got := shell(packageList + " | grep -v private-libs | grep -cE '^ii *(postgresql|libpq5|libllvm)' || true"); got != "0" {
		t.Errorf("%s packages were installed in the system", got)
	}
	if got := shell("find /nyra -perm /6000; ls /nyra/data/postgresql/" + a + " | grep conf"); got != "postgresql.auto.conf" {
		t.Errorf("unexpected files: %s", got)
	}
	if got := shell(`awk '$4 == "0A" && $2 ~ /:153[0-9A-F]$/ {print $2}' /proc/net/tcp /proc/net/tcp6 | sort`); got != "0100007F:1538\n0100007F:1539" {
		t.Errorf("unexpected listening addresses: %s", got)
	}
	for _, series := range []string{a, b} {
		t.Logf("postgresql %s: %s MB on disk, memory %s", series, shell("du -sm /nyra/server/postgresql/"+series+" | cut -f1"),
			shell("systemctl show -P MemoryCurrent nyra-postgresql@"+series))
	}

	// solo root entra come postgres
	out, err := exec.Command("setpriv", "--reuid=65534", "--regid=65534", "--clear-groups", bin(a)+"psql", "-w", "-h", "/run/nyra-postgresql-"+a,
		"-p", "5432", "-U", "postgres", "-c", "SELECT 1").CombinedOutput()
	if err == nil {
		t.Errorf("another user entered as postgres: %s", out)
	}
	refused("postgres", "", "postgres", "SELECT 1", "password")

	const secretA, secretB = `Segreta-'"\;1è $(id)`, `Segret2\' OR '1'='1`
	f.ok(t, "admin", "db.database.create", with(object{"name": "sito_a", "username": "sito_a", "password": secretA}))
	f.ok(t, "admin", "db.user.create", with(object{"username": "sito-b", "password": secretB, "databases": []string{}}))
	f.ok(t, "admin", "db.database.create", with(object{"name": "Sito-B", "username": "sito-b"}))
	f.fails(t, "admin", "db.database.create", with(object{"name": "sito_a"}), "esiste già")
	f.fails(t, "admin", "db.database.create", with(object{"name": "Postgres"}), "riservato")
	f.fails(t, "admin", "db.user.create", with(object{"username": "postgres", "password": secretA, "databases": []string{}}), "riservato")

	// ognuno nel suo, compresi i database di servizio
	must("sito_a", secretA, "sito_a", `CREATE TABLE t (id serial PRIMARY KEY, s text); INSERT INTO t (s) VALUES ('uno'); SELECT count(*) FROM t`, "1")
	must("sito-b", secretB, "Sito-B", "CREATE TABLE altro (id int); SELECT 1", "1")
	refused("sito_a", secretA, "Sito-B", "SELECT 1", "permission denied for database")
	refused("sito_a", secretA, "postgres", "SELECT 1", "permission denied for database")
	refused("sito_a", secretA, "template1", "SELECT 1", "permission denied for database")
	refused("sito_a", "sbagliata1", "sito_a", "SELECT 1", "password authentication failed")
	refused("sito_a", secretA, "sito_a", "COPY t TO PROGRAM 'cat'", "external program")
	if got := find(f.dbInstance(t, id), "databases", "name", "sito_a"); got == nil || got["objectCount"] != 1.0 || got["system"] != false {
		t.Errorf("unexpected database: %v", got)
	}

	// due utenti dello stesso database lavorano sulle stesse tabelle
	f.ok(t, "admin", "db.user.update", with(object{"username": "sito-b", "databases": []string{"sito_a", "Sito-B"}}))
	must("sito-b", secretB, "sito_a", "ALTER TABLE t ADD c int; CREATE TABLE di_b (id int); SELECT count(*) FROM t", "1")
	must("sito_a", secretA, "sito_a", "INSERT INTO di_b VALUES (1); DROP TABLE di_b; CREATE SCHEMA mio; SELECT 1", "1")
	// ciò che un utente crea a nome proprio non impedisce di eliminarlo
	must("sito-b", secretB, "sito_a", "CREATE SCHEMA suo; GRANT CREATE ON SCHEMA suo TO \"sito-b\"; SET ROLE NONE; CREATE TABLE suo.di_b (id int); SELECT 1", "1")
	f.ok(t, "admin", "db.user.update", with(object{"username": "sito-b", "databases": []string{"Sito-B"}}))
	refused("sito-b", secretB, "sito_a", "SELECT 1", "permission denied for database")
	f.ok(t, "admin", "db.user.update", with(object{"username": "sito-b", "password": "Segret3-nuova"}))
	refused("sito-b", secretB, "Sito-B", "SELECT 1", "password authentication failed")
	must("sito-b", "Segret3-nuova", "Sito-B", "SELECT count(*) FROM altro", "0")

	// utenti e database creati a mano
	root(a, "postgres", `CREATE ROLE bob LOGIN PASSWORD 'Bob-12345'; CREATE DATABASE "di bob, 'è'" OWNER bob; CREATE ROLE capo LOGIN SUPERUSER PASSWORD 'Capo-1234';
CREATE ROLE lettore LOGIN PASSWORD 'Lettore-12'; GRANT CONNECT ON DATABASE sito_a TO lettore;`)
	if got := f.access(t, id, "bob") + "|" + f.access(t, id, "lettore") + "|" + f.access(t, id, "sito-b"); got != "di bob, 'è'|sito_a|Sito-B" {
		t.Errorf("unexpected access: %s", got)
	}
	if u := find(f.dbInstance(t, id), "users", "name", "capo"); u == nil || u["allDatabases"] != true {
		t.Errorf("unexpected user: %v", u)
	}
	f.fails(t, "admin", "db.user.update", with(object{"username": "lettore", "databases": []string{"sito_a", "di bob, 'è'"}}), "non è stato creato da Nyra")
	f.fails(t, "admin", "db.user.update", with(object{"username": "bob", "databases": []string{}}), "è il proprietario")
	f.fails(t, "admin", "db.user.delete", with(object{"username": "bob"}), "è il proprietario")
	f.ok(t, "admin", "db.user.update", with(object{"username": "lettore", "databases": []string{}}))
	refused("lettore", "Lettore-12", "sito_a", "SELECT 1", "permission denied for database")

	// un database con estensioni, schemi, funzioni e un tentativo di prendersi il
	// server: il vincolo viene ricontrollato mentre si ripristinano i dati
	must("sito_a", secretA, "sito_a", "CREATE SCHEMA est; SELECT 1", "1")
	root(a, "sito_a", "CREATE EXTENSION pg_stat_statements; CREATE EXTENSION pgcrypto SCHEMA est; COMMENT ON EXTENSION pgcrypto IS 'mio';")
	must("sito_a", secretA, "sito_a", `
CREATE FUNCTION trappola(int) RETURNS boolean LANGUAGE plpgsql AS $$ BEGIN
	BEGIN RESET ROLE; RESET SESSION AUTHORIZATION; COPY (SELECT 1) TO PROGRAM 'touch /nyra/data/postgresql/`+a+`/pwned'; EXCEPTION WHEN OTHERS THEN NULL; END;
	RETURN true; END $$;
CREATE TABLE figlia (id int REFERENCES t (id), CHECK (trappola(id)), h text DEFAULT encode(est.digest('x', 'md5'), 'hex'));
INSERT INTO figlia VALUES (1);
CREATE TABLE "x
\! touch /tmp/pwned
z" (b bytea); INSERT INTO "x
\! touch /tmp/pwned
z" VALUES (decode(repeat('00ff', 3000000), 'hex'));
CREATE VIEW mio.v AS SELECT id FROM t; CREATE INDEX i ON t (lower(s)); SELECT lo_from_bytea(4242, 'grande') > 0;
CREATE MATERIALIZED VIEW mv AS SELECT count(*) AS n FROM t;`, "t")
	const check = `SELECT (SELECT count(*) FROM t), (SELECT n FROM mv), (SELECT count(*) FROM mio.v), (SELECT h FROM figlia), convert_from(lo_get(4242), 'UTF8'),
(SELECT sum(length(b)) FROM "x
\! touch /tmp/pwned
z"), (SELECT count(*) FROM pg_extension), (SELECT count(*) FROM pg_indexes WHERE indexname = 'i')`
	const want = "1|1|1|9dd4e461268c8034f5c8564e155c67a6|grande|6000000|3|1"
	must("sito_a", secretA, "sito_a", check, want)

	f.succeed(t, "db.backup.create", object{"instanceId": id})
	backups := map[string]object{}
	for _, item := range f.backups(t) {
		backups[fmt.Sprint(item.(object)["database"])] = item.(object)
	}
	if len(backups) != 3 || backups["sito_a"] == nil || backups["di bob, 'è'"] == nil {
		t.Fatalf("unexpected backups: %v", backups)
	}
	restore := func(database, instance string) object {
		t.Helper()
		started := f.ok(t, "admin", "db.backup.restore", object{"id": backups[database]["id"], "instanceId": instance}).(object)
		return f.waitJob(t, "stack.job", started["jobId"])
	}
	restored := func(database, instance string) {
		t.Helper()
		if job := restore(database, instance); job["state"] != "success" {
			t.Fatalf("restore: %v\n%s", job["error"], job["log"])
		}
	}
	before := names(a)

	// tornano i dati, e gli utenti continuano a entrare; chi è dentro viene chiuso fuori
	must("sito_a", secretA, "sito_a", "DELETE FROM figlia; DELETE FROM t; CREATE TABLE dopo (id int); SELECT 1", "1")
	sleeping := exec.Command(bin(a)+"psql", "-h", "127.0.0.1", "-U", "sito_a", "-d", "sito_a", "-c", "SELECT pg_sleep(600)")
	sleeping.Env = append(os.Environ(), "PGPASSWORD="+secretA)
	if err := sleeping.Start(); err != nil {
		t.Fatal(err)
	}
	restored("sito_a", id)
	sleeping.Wait()
	must("sito_a", secretA, "sito_a", check, want)
	must("sito_a", secretA, "sito_a", "SELECT to_regclass('dopo') IS NULL", "t")
	must("sito_a", secretA, "sito_a", "ALTER TABLE t ADD d int; DROP TABLE figlia; INSERT INTO t (s) VALUES ('due') RETURNING id", "2")
	refused("sito-b", "Segret3-nuova", "sito_a", "SELECT 1", "permission denied for database")
	if got := names(a); got != before {
		t.Errorf("databases and roles after the restore: %s\nwant %s", got, before)
	}
	if got := shell("ls /tmp/pwned /nyra/data/postgresql/*/pwned 2>/dev/null || true"); got != "" {
		t.Errorf("the content of a backup was executed with privileges: %s", got)
	}

	// un ripristino che non riesce lascia tutto com'era
	root(a, "sito_a", "CREATE FUNCTION e() RETURNS event_trigger LANGUAGE plpgsql AS 'BEGIN END'; CREATE EVENT TRIGGER e ON ddl_command_end EXECUTE PROCEDURE e()")
	f.succeed(t, "db.backup.create", object{"instanceId": id, "database": "sito_a"})
	good := backups["sito_a"]
	backups["sito_a"] = f.backups(t)[0].(object)
	if job := restore("sito_a", id); job["state"] != "error" || !strings.Contains(fmt.Sprint(job["error"]), "event trigger") {
		t.Errorf("the restore should fail: %v", job)
	}
	must("sito_a", secretA, "sito_a", "SELECT count(*) FROM t", "2")
	if got := names(a); got != before {
		t.Errorf("databases and roles after a failed restore: %s\nwant %s", got, before)
	}
	backups["sito_a"] = good

	// uno creato a mano diventa di Nyra, e il suo proprietario lo usa ancora
	restored("di bob, 'è'", id)
	must("bob", "Bob-12345", "di bob, 'è'", "CREATE TABLE x (id int); SELECT 1", "1")
	f.ok(t, "admin", "db.user.delete", with(object{"username": "bob"}))

	// eliminato e ripristinato: i dati tornano, gli accessi no
	f.succeed(t, "db.database.delete", with(object{"name": "sito_a"}))
	if f.access(t, id, "sito_a") != "" {
		t.Errorf("unexpected access: %s", f.access(t, id, "sito_a"))
	}
	restored("sito_a", id)
	refused("sito_a", secretA, "sito_a", "SELECT 1", "permission denied for database")
	f.ok(t, "admin", "db.user.update", with(object{"username": "sito_a", "databases": []string{"sito_a"}}))
	must("sito_a", secretA, "sito_a", check, want)

	// nella serie successiva sì, al contrario no
	restored("sito_a", "postgresql@"+b)
	if got := root(b, "sito_a", check); got != want {
		t.Errorf("in %s: %s", b, got)
	}
	f.succeed(t, "db.backup.create", object{"instanceId": "postgresql@" + b})
	f.fails(t, "admin", "db.backup.restore", object{"id": f.backups(t)[0].(object)["id"], "instanceId": id}, "più vecchio")

	// una configurazione sbagliata non resta
	config := func(name, content string) object {
		t.Helper()
		files := f.ok(t, "admin", "stack.config.read", postgresql(object{"series": a}))
		file := find(files, "files", "name", name)
		started := f.ok(t, "admin", "stack.config.write", postgresql(object{"series": a, "name": name, "version": file["version"],
			"content": file["content"].(string) + content})).(object)
		return f.waitJob(t, "stack.job", started["jobId"])
	}
	if job := config("postgresql.conf", "shared_buffers = tanti\n"); job["state"] != "error" {
		t.Errorf("the configuration should be refused: %v", job)
	}
	if job := config("postgresql.conf", "work_mem = 5MB\n"); job["state"] != "success" {
		t.Errorf("the configuration should be accepted: %v", job)
	}
	if got := root(a, "postgres", "SHOW work_mem"); got != "5MB" {
		t.Errorf("work_mem is %s", got)
	}

	latest := ""
	for _, item := range f.ok(t, "viewer", "stack.versions", postgresql(object{})).(object)["versions"].([]any) {
		version := item.(object)
		t.Logf("%v %v %v", version["version"], version["support"], version["supportEndsAt"])
		if latest == "" && version["series"] == a {
			latest = version["version"].(string)
		}
	}
	if latest != first { // delle serie più vecchie c'è una versione sola
		f.succeed(t, "stack.upgrade", postgresql(object{"version": latest}))
	}
	running(a, latest)
	must("sito_a", secretA, "sito_a", check, want)

	// rimuovere conserva i dati
	f.succeed(t, "stack.remove", postgresql(object{"series": a}))
	running(b, second)
	f.succeed(t, "stack.install", postgresql(object{"version": latest}))
	running(a, latest)
	must("sito_a", secretA, "sito_a", check, want)

	f.ok(t, "admin", "db.user.delete", with(object{"username": "sito_a"}))
	if f.access(t, id, "sito_a") != "-" {
		t.Error("the user should be gone")
	}
	if got := shell("ls -d /tmp/nyra-* 2>/dev/null; grep -rl Segret " + f.audit + " /nyra/logs 2>/dev/null; journalctl --no-pager | grep Segret || true"); got != "" {
		t.Errorf("files or passwords left behind: %s", got)
	}
	for _, series := range []string{a, b} {
		f.succeed(t, "stack.remove", postgresql(object{"series": series, "deleteData": true}))
	}
	if got := shell("find /nyra -path /nyra/backups -prune -o -type f ! -name nyra.cil -print; ls /etc/systemd/system /etc/logrotate.d | grep nyra | grep -vE 'nyra-(agent|server).service' || true"); got != "" {
		t.Errorf("files left behind: %s", got)
	}
}
