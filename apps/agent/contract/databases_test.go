package contract

import (
	"strings"
	"testing"
)

func (f filesystem) dbInstance(t *testing.T, id string) object {
	t.Helper()
	return find(f.ok(t, "viewer", "db.instances", object{}), "instances", "appId", id)
}

// access elenca i database di un utente, "-" se l'utente non c'è.
func (f filesystem) access(t *testing.T, id, name string) string {
	t.Helper()
	u := find(f.dbInstance(t, id), "users", "name", name)
	if u == nil {
		return "-"
	}
	out := []string{}
	for _, item := range u["databases"].([]any) {
		out = append(out, item.(string))
	}
	return strings.Join(out, ",")
}

func TestDatabasesSimulated(t *testing.T) {
	t.Parallel()
	f := filesystem{start(t, "NYRA_PKG_SIMULATE=1", "NYRA_HOME="+t.TempDir()), "\x00"}
	const id = "mariadb@10.11"
	with := func(extra object) object {
		if extra["instanceId"] == nil {
			extra["instanceId"] = id
		}
		return extra
	}
	const password = "Segreta-'\"\\;1è"
	create := func(name, username string) object {
		return with(object{"name": name, "username": username, "password": password})
	}

	f.fails(t, "operator", "db.database.create", create("blog", "blog"), "requires the admin role")
	for _, bad := range []object{
		create("", "blog"), create("a b", "blog"), create("a`b", "blog"), create("../x", "blog"), create("-x", "blog"),
		create("blog\n", "blog"), create(strings.Repeat("a", 64), "blog"),
		create("blog", "a'b"), create("blog", ""), create("blog", strings.Repeat("a", 33)), create("blog", "a\n"),
		with(object{"name": "blog", "password": password}),
		with(object{"name": "blog", "instanceId": "redis@8.12"}),
		with(object{"name": "blog", "instanceId": "mariadb@10.11; id"}),
	} {
		f.fails(t, "admin", "db.database.create", bad, "invalid request")
	}
	// una password rifiutata non deve finire nell'errore, che viene registrato
	for _, bad := range []string{"cor-ta", "con\na capo-segreta", strings.Repeat("segreta", 30)} {
		got := f.call(t, "admin", "db.user.create", with(object{"username": "u", "password": bad, "databases": []string{}}))
		message, _ := got["error"].(string)
		if got["ok"] != false || !strings.Contains(message, "invalid request") || strings.Contains(message, "segreta") || strings.Contains(message, "cor-ta") {
			t.Errorf("unexpected answer for a bad password: %v", got)
		}
	}

	f.fails(t, "admin", "db.database.create", create("Mysql", "blog"), "riservato")
	f.fails(t, "admin", "db.database.create", create("NEGOZIO", "blog"), "esiste già")
	f.fails(t, "admin", "db.database.create", create("blog", "root"), "riservato")
	f.fails(t, "admin", "db.database.create", create("blog", "wordpress"), "esiste già")
	f.fails(t, "admin", "db.database.create", with(object{"name": "blog", "username": "nessuno"}), "non esiste")
	if find(f.dbInstance(t, id), "databases", "name", "blog") != nil {
		t.Error("a refused request should not create anything")
	}
	f.ok(t, "admin", "db.database.create", create("blog", "blog"))
	f.ok(t, "admin", "db.database.create", with(object{"name": "blog2", "username": "blog"}))
	f.ok(t, "admin", "db.database.create", with(object{"name": "solo"}))
	if got := f.access(t, id, "blog"); got != "blog,blog2" {
		t.Errorf("unexpected access: %s", got)
	}

	f.fails(t, "admin", "db.user.create", with(object{"username": "altro", "password": password, "databases": []string{"nope"}}), "non esiste")
	f.ok(t, "admin", "db.user.create", with(object{"username": "altro", "password": password, "databases": []string{"solo"}}))
	f.ok(t, "admin", "db.user.update", with(object{"username": "altro", "databases": []string{}}))
	if got := f.access(t, id, "altro"); got != "" {
		t.Errorf("the access should be removed: %s", got)
	}
	f.fails(t, "admin", "db.user.update", with(object{"username": "root", "password": password}), "non si può modificare")
	f.fails(t, "operator", "db.user.delete", with(object{"username": "altro"}), "requires the admin role")
	f.ok(t, "admin", "db.user.delete", with(object{"username": "altro"}))
	if got := f.access(t, id, "altro"); got != "-" {
		t.Errorf("the user should be gone: %s", got)
	}

	// eliminare un database lo salva e toglie gli accessi
	f.fails(t, "admin", "db.database.delete", with(object{"name": "mysql"}), "non esiste")
	f.succeed(t, "db.database.delete", with(object{"name": "blog"}))
	if got := f.access(t, id, "blog"); got != "blog2" {
		t.Errorf("unexpected access: %s", got)
	}
	if list := f.backups(t); len(list) != 1 || list[0].(object)["origin"] != "delete" || list[0].(object)["database"] != "blog" {
		t.Errorf("the database should be saved first: %v", list)
	}
	f.succeed(t, "db.database.delete", with(object{"name": "blog2", "backup": false}))
	if list := f.backups(t); len(list) != 1 {
		t.Errorf("no backup was requested: %v", list)
	}
}
