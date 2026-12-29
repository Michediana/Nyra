package contract

import (
	"fmt"
	"testing"
	"time"
)

func (f filesystem) stack(t *testing.T, id string) object {
	t.Helper()
	return find(f.ok(t, "viewer", "stack.list", object{}), "instances", "id", id)
}

// waitCheck aspetta la ricerca di aggiornamenti e restituisce stack.list.
func (f filesystem) waitCheck(t *testing.T) object {
	t.Helper()
	for range 1200 {
		list := f.ok(t, "viewer", "stack.list", object{}).(object)
		if list["checking"] == false && list["checkedAt"] != nil {
			return list
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("the update check never ended")
	return nil
}

// succeed avvia un'operazione e ne aspetta la fine.
func (f filesystem) succeed(t *testing.T, operation string, payload object) {
	t.Helper()
	started := f.ok(t, "admin", operation, payload).(object)
	if job := f.waitJob(t, "stack.job", started["jobId"]); job["state"] != "success" {
		t.Fatalf("%s: %v\n%s", operation, job["error"], job["log"])
	}
}

func TestStackSimulated(t *testing.T) {
	t.Parallel()
	f := filesystem{start(t, "NYRA_PKG_SIMULATE=1"), ""}
	f.root = "\x00" // nessun percorso reale da nascondere negli errori

	// il controllo degli aggiornamenti parte da solo
	f.waitCheck(t)
	if got := f.stack(t, "mariadb@10.11"); got["update"] != "10.11.20" || got["support"] != "lts" || got["supportEndsAt"] != "2028-02-16" {
		t.Errorf("the update should be reported: %v", got)
	}
	f.fails(t, "viewer", "stack.check", object{}, "requires the operator role")
	f.ok(t, "operator", "stack.check", object{})
	if got := f.waitCheck(t); len(got["checkFailed"].([]any)) != 0 {
		t.Errorf("the check should succeed: %v", got)
	}

	versions := f.ok(t, "viewer", "stack.versions", object{"app": "mariadb"}).(object)["versions"].([]any)
	if first := versions[0].(object); first["version"] != "13.2.1" || first["prerelease"] != true {
		t.Errorf("versions should start from the newest: %v", first)
	}

	mariadb := func(extra object) object {
		extra["app"] = "mariadb"
		return extra
	}
	f.fails(t, "operator", "stack.install", mariadb(object{"version": "11.4.13"}), "requires the admin role")
	f.fails(t, "viewer", "stack.service", mariadb(object{"series": "10.11", "action": "stop"}), "requires the operator role")
	f.fails(t, "admin", "stack.install", mariadb(object{"version": "11.4.99"}), "non è pubblicato")
	f.fails(t, "admin", "stack.install", mariadb(object{"version": "../../etc"}), "invalid request")
	f.fails(t, "admin", "stack.install", object{"app": "bash", "version": "1.0"}, "invalid request")
	f.fails(t, "admin", "stack.remove", mariadb(object{"series": "11.4/../.."}), "invalid request")
	f.fails(t, "admin", "stack.install", mariadb(object{"version": "10.11.20"}), "già installato")
	f.fails(t, "admin", "stack.upgrade", mariadb(object{"version": "10.11.19"}), "già alla versione")
	f.fails(t, "admin", "stack.upgrade", mariadb(object{"version": "11.4.14"}), "non è installato")

	// due serie insieme, ognuna con la sua porta
	f.succeed(t, "stack.install", mariadb(object{"version": "11.4.14"}))
	old, added := f.stack(t, "mariadb@10.11"), f.stack(t, "mariadb@11.4")
	if old["serviceState"] != "active" || added["serviceState"] != "active" || old["port"] == added["port"] {
		t.Errorf("both series should run on different ports: %v %v", old, added)
	}

	f.ok(t, "operator", "stack.service", mariadb(object{"series": "11.4", "action": "stop"}))
	if got := f.stack(t, "mariadb@11.4"); got["serviceState"] != "inactive" {
		t.Errorf("the service should be stopped: %v", got)
	}
	status := f.ok(t, "viewer", "stack.status", mariadb(object{"series": "10.11"})).(object)
	if status["service"] != "nyra-mariadb@10.11.service" || status["autostart"] != true || len(status["sites"].([]any)) != 0 {
		t.Errorf("unexpected status: %v", status)
	}
	f.ok(t, "operator", "stack.logs", mariadb(object{"series": "10.11", "source": "error"}))
	f.fails(t, "viewer", "stack.logs", mariadb(object{"series": "10.11", "source": "error"}), "requires the operator role")
	f.fails(t, "operator", "stack.logs", mariadb(object{"series": "10.11", "source": "../passwd"}), "invalid request")
	f.fails(t, "viewer", "stack.status", mariadb(object{"series": "10.6"}), "non è installato")
	f.succeed(t, "stack.upgrade", mariadb(object{"version": "10.11.20"}))
	if got := f.stack(t, "mariadb@10.11"); got["version"] != "10.11.20" || got["update"] != nil {
		t.Errorf("unexpected version: %v", got)
	}

	// i dati conservati non si possono riusare con una versione più vecchia
	f.succeed(t, "stack.remove", mariadb(object{"series": "11.4"}))
	if got := f.stack(t, "mariadb@11.4"); got["installed"] != false || got["serviceState"] != nil || got["update"] != nil || got["support"] != nil {
		t.Errorf("only the data should remain: %v", got)
	}
	f.fails(t, "admin", "stack.remove", mariadb(object{"series": "11.4"}), "non è installato")
	f.fails(t, "admin", "stack.install", mariadb(object{"version": "11.4.13"}), "più recente")
	f.succeed(t, "stack.remove", mariadb(object{"series": "11.4", "deleteData": true}))
	if got := f.stack(t, "mariadb@11.4"); got != nil {
		t.Errorf("nothing should remain: %v", got)
	}

	// Redis: più serie insieme, ma mai dati più nuovi del programma
	redis := func(extra object) object {
		extra["app"] = "redis"
		return extra
	}
	for _, version := range []string{"8.12.2", "7.4.12"} {
		f.succeed(t, "stack.install", redis(object{"version": version}))
	}
	if a, b := f.stack(t, "redis@8.12"), f.stack(t, "redis@7.4"); a["port"] != 6379.0 || b["port"] != 6380.0 {
		t.Errorf("both Redis versions should run on their own port: %v %v", a, b)
	}
	f.succeed(t, "stack.remove", redis(object{"series": "8.12"}))
	f.fails(t, "admin", "stack.install", redis(object{"version": "8.12.1"}), "più recente")

	// MySQL e MariaDB insieme; una revisione ("8.4.13.1") è un aggiornamento
	mysql := func(extra object) object {
		extra["app"] = "mysql"
		return extra
	}
	f.succeed(t, "stack.install", mysql(object{"version": "8.4.13"}))
	if got := f.stack(t, "mysql@8.4"); got["port"] == f.stack(t, "mariadb@10.11")["port"] {
		t.Errorf("MySQL and MariaDB should run on different ports: %v", got)
	}
	f.succeed(t, "stack.upgrade", mysql(object{"version": "8.4.13.1"}))
	f.fails(t, "admin", "stack.upgrade", mysql(object{"version": "8.4.13"}), "già alla versione")

	// Node.js non è un servizio e la sua serie è il solo primo numero
	node := func(extra object) object {
		extra["app"] = "node"
		return extra
	}
	f.succeed(t, "stack.install", node(object{"version": "24.23.0"}))
	f.succeed(t, "stack.install", node(object{"version": "26.15.1"}))
	if got := f.stack(t, "node@24"); got["name"] != "Node.js 24" || got["serviceState"] != nil || got["port"] != 0.0 || got["installed"] != true {
		t.Errorf("unexpected Node.js: %v", got)
	}
	f.fails(t, "operator", "stack.service", node(object{"series": "24", "action": "start"}), "non è un servizio")
	f.fails(t, "viewer", "stack.status", node(object{"series": "24"}), "non è un servizio")
	f.succeed(t, "stack.upgrade", node(object{"version": "24.24.0"}))
	f.succeed(t, "stack.remove", node(object{"series": "26", "deleteData": true}))

	// un web server ha una sola versione, che si aggiorna anche tra serie diverse
	nginx := func(extra object) object {
		extra["app"] = "nginx"
		return extra
	}
	f.succeed(t, "stack.install", nginx(object{"version": "1.28.3"}))
	if got := f.stack(t, "nginx"); got["update"] != "1.30.9" || got["support"] != "eol" {
		t.Errorf("the next stable series should be offered: %v", got)
	}
	f.fails(t, "admin", "stack.install", nginx(object{"version": "1.30.9"}), "già installato")
	f.succeed(t, "stack.upgrade", nginx(object{"version": "1.30.9"}))
	if got := f.stack(t, "nginx"); got["version"] != "1.30.9" || got["series"] != "1.30" || got["port"] != 80.0 {
		t.Errorf("unexpected nginx: %v", got)
	}
	f.succeed(t, "stack.remove", nginx(object{"series": "1.30"}))
	f.succeed(t, "stack.install", nginx(object{"version": "1.30.8"})) // non ha dati legati alla versione

	for _, version := range []string{"8.4.29", "8.3.38"} {
		f.succeed(t, "stack.install", object{"app": "php", "version": version})
	}
	if a, b := f.stack(t, "php@8.4"), f.stack(t, "php@8.3"); a["serviceState"] != "active" || b["serviceState"] != "active" {
		t.Errorf("both PHP versions should run: %v %v", a, b)
	}

	// le estensioni di una versione di PHP
	extensions := func(extra object) object {
		extra["app"], extra["series"] = "php", "8.4"
		return extra
	}
	offered := f.ok(t, "viewer", "stack.extensions", extensions(object{}))
	if got := find(offered, "extensions", "name", "imagick"); got["enabled"] != false || got["unavailable"] != nil || got["description"] == "" {
		t.Errorf("imagick should be offered: %v", got)
	}
	if got := find(offered, "extensions", "name", "apcu"); got["unavailable"] == nil {
		t.Errorf("apcu shares its memory between sites: %v", got)
	}
	if got := find(offered, "extensions", "name", "curl"); got != nil {
		t.Errorf("curl is always included: %v", got)
	}
	f.fails(t, "operator", "stack.extensions.write", extensions(object{"extensions": []string{"imagick"}}), "requires the admin role")
	f.fails(t, "admin", "stack.extensions.write", extensions(object{"extensions": []string{"apcu"}}), "condivisa")
	f.fails(t, "admin", "stack.extensions.write", extensions(object{"extensions": []string{"curl"}}), "non è pubblicata")
	f.fails(t, "admin", "stack.extensions.write", extensions(object{"extensions": []string{"../x"}}), "invalid request")
	f.fails(t, "admin", "stack.extensions.write", extensions(object{"extensions": []string{}}), "sono già queste")
	f.fails(t, "viewer", "stack.extensions", mariadb(object{"series": "10.11"}), "non ha estensioni")
	f.succeed(t, "stack.extensions.write", extensions(object{"extensions": []string{"xdebug", "imagick", "imagick"}}))
	if got := f.stack(t, "php@8.4"); fmt.Sprint(got["extensions"]) != "[imagick xdebug]" || got["version"] != "8.4.29" {
		t.Errorf("unexpected extensions: %v", got)
	}
	if got := f.stack(t, "php@8.3"); len(got["extensions"].([]any)) != 0 {
		t.Errorf("other versions should not change: %v", got)
	}
}
