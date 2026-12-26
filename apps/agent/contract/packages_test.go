package contract

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func app(t *testing.T, f filesystem, id string) object {
	t.Helper()
	return find(f.ok(t, "viewer", "pkg.status", object{}), "apps", "id", id)
}

func TestPackagesSimulated(t *testing.T) {
	t.Parallel()
	f := filesystem{start(t, "NYRA_PKG_SIMULATE=1"), ""}
	f.root = "\x00" // nessun percorso reale da nascondere negli errori
	status := f.ok(t, "viewer", "pkg.status", object{}).(object)
	if status["supported"] != true || !strings.Contains(status["platformMessage"].(string), "simulata") || len(status["apps"].([]any)) != 15 {
		t.Fatalf("unexpected status: %v", status)
	}
	want := object{"id": "nginx", "available": true, "installed": true, "installedVersion": "1.24.0-2",
		"candidateVersion": "1.26.1-1", "updateAvailable": true, "serviceState": "active"}
	if got := toJSON(app(t, f, "nginx")); got != toJSON(want) {
		t.Errorf("unexpected nginx: %s", got)
	}
	want = object{"id": "redis", "available": true, "installed": false, "installedVersion": nil,
		"candidateVersion": "7.4.2-1", "updateAvailable": false, "serviceState": nil}
	if got := toJSON(app(t, f, "redis")); got != toJSON(want) {
		t.Errorf("unexpected redis: %s", got)
	}
	f.fails(t, "operator", "pkg.service.restart", object{"appId": "redis"}, "non è installata")

	started := f.ok(t, "admin", "pkg.apply", object{"appId": "redis", "action": "install"}).(object)
	f.fails(t, "admin", "pkg.apply", object{"appId": "nginx", "action": "remove"}, "già in corso")
	job := f.waitJob(t, "pkg.job", started["jobId"])
	if job["state"] != "success" || job["appId"] != "redis" || job["action"] != "install" || job["id"] != started["jobId"] {
		t.Errorf("unexpected job: %v", job)
	}
	if app(t, f, "redis")["installed"] != true {
		t.Error("redis should be installed")
	}
	f.ok(t, "operator", "pkg.service.restart", object{"appId": "redis"})

	wantDB := `{"instances":[{"appId":"mariadb11.4","databases":[{"name":"information_schema","objectCount":79,"sizeBytes":0,"system":true},` +
		`{"name":"mysql","objectCount":31,"sizeBytes":2490368,"system":true},{"name":"wordpress","objectCount":12,"sizeBytes":18874368,"system":false}],` +
		`"engine":"mariadb","error":null,"managed":false,"name":"MariaDB 11.4 LTS","ok":true,"port":null,"serviceState":"active","users":[],"version":"1:11.4.5+maria~deb12"},` +
		`{"appId":"redis","databases":[{"name":"db0","objectCount":128,"sizeBytes":null,"system":false}],"engine":"redis","error":null,` +
		`"managed":false,"name":"Redis","ok":true,"port":null,"serviceState":"active","users":[],"version":"7.4.2-1"}`
	got := toJSON(f.ok(t, "viewer", "db.instances", object{}))
	if !strings.HasPrefix(got, wantDB) || !strings.Contains(got, `"appId":"mariadb@10.11"`) {
		t.Errorf("unexpected instances: %s", got)
	}
	f.fails(t, "admin", "pkg.apply", object{"appId": "bash", "action": "install"}, "invalid request")
	f.fails(t, "admin", "pkg.apply", object{"appId": "redis", "action": "purge"}, "invalid request")
}

func TestPackageRoles(t *testing.T) {
	t.Parallel()
	f := startDocker(t, "NYRA_PKG_SIMULATE=1")
	f.fails(t, "operator", "pkg.apply", object{"appId": "redis", "action": "install"}, "requires the admin role")
	f.fails(t, "viewer", "pkg.service.restart", object{"appId": "nginx"}, "requires the operator role")
	f.fails(t, "viewer", "docker.compose.read", object{"name": "a"}, "requires the operator role")
}

// Eliminare un progetto toglie il file compose ma non i dati accanto.
func TestComposeDeleteKeepsData(t *testing.T) {
	t.Parallel()
	f := startDocker(t)
	const project = "nyra-test-data"
	write := object{"name": project, "content": "services: {}"}
	f.ok(t, "admin", "docker.compose.write", write)
	must(t, os.WriteFile(filepath.Join(f.root, "compose", project, "db.sqlite"), []byte("dati"), 0o644))
	f.ok(t, "admin", "docker.compose.delete", object{"name": project})
	f.content(t, "compose/"+project+"/db.sqlite", "dati")
	if got := f.ok(t, "viewer", "docker.compose.list", object{}).(object)["projects"].([]any); len(got) != 0 {
		t.Errorf("the project is still listed: %v", got)
	}

	must(t, os.Remove(filepath.Join(f.root, "compose", project, "db.sqlite")))
	f.ok(t, "admin", "docker.compose.write", write)
	f.ok(t, "admin", "docker.compose.delete", object{"name": project})
	if _, err := os.Stat(filepath.Join(f.root, "compose", project)); !os.IsNotExist(err) {
		t.Errorf("an empty folder should be removed: %v", err)
	}
}

// seeds crea un database riconoscibile per ogni engine.
var seeds = map[string][]string{
	"mariadb": {"mariadb", "--default-character-set=utf8mb4", "-e", "CREATE DATABASE nyra; CREATE TABLE nyra.t (id INT); INSERT INTO nyra.t VALUES (1); CREATE DATABASE `è vuoto`"},
	"mysql":   {"mysql", "--default-character-set=utf8mb4", "-e", "CREATE DATABASE nyra; CREATE TABLE nyra.t (id INT); INSERT INTO nyra.t VALUES (1); CREATE DATABASE `è vuoto`"},
	"redis":   {"redis-cli", "-n", "3", "SET", "k", "v"},
	"mongodb": {"mongosh", "--quiet", "--eval", `db.getSiblingDB("nyra").c.insertOne({a: 1})`},
}

// TestPackagesReal installa e rimuove davvero le app in NYRA_TEST_PACKAGES
// (es. "redis,mariadb11.4"). Solo in una macchina usa e getta, come root.
func TestPackagesReal(t *testing.T) {
	list := os.Getenv("NYRA_TEST_PACKAGES")
	if list == "" {
		t.Skip("set NYRA_TEST_PACKAGES in a disposable machine")
	}
	f := startDocker(t)
	run := func(t *testing.T, id, action string) object {
		t.Helper()
		started := f.ok(t, "admin", "pkg.apply", object{"appId": id, "action": action}).(object)
		for deadline := time.Now().Add(8 * time.Minute); time.Now().Before(deadline); time.Sleep(time.Second) {
			job := f.ok(t, "viewer", "pkg.job", object{"jobId": started["jobId"]}).(object)
			if job["state"] == "running" {
				continue
			}
			return job
		}
		t.Fatalf("%s %s: timeout", action, id)
		return nil
	}
	apply := func(t *testing.T, id, action string) {
		t.Helper()
		if job := run(t, id, action); job["state"] != "success" {
			log := job["log"].(string)
			t.Fatalf("%s %s: %v\n%s", action, id, job["error"], log[max(0, len(log)-2500):])
		}
	}
	if strings.Contains(list, "broken") {
		// repository irraggiungibile: l'installazione fallisce senza lasciare tracce
		hosts, err := os.OpenFile("/etc/hosts", os.O_APPEND|os.O_WRONLY, 0)
		must(t, err)
		_, err = hosts.WriteString("127.0.0.1 repo.mongodb.org\n")
		must(t, err)
		hosts.Close()
		if job := run(t, "mongodb8.0", "install"); job["state"] != "error" {
			t.Errorf("unexpected job: %v", job)
		}
		if _, err := os.Stat("/etc/apt/sources.list.d/nyra-mongodb-org.list"); !os.IsNotExist(err) {
			t.Errorf("broken repository left behind: %v", err)
		}
		if status := app(t, f, "mongodb7.0"); status["available"] != false {
			t.Errorf("mongodb7.0 is not published for this distribution: %v", status)
		}
		f.fails(t, "admin", "pkg.apply", object{"appId": "mongodb7.0", "action": "install"}, "non è disponibile")
		list = strings.TrimPrefix(list, "broken,")
	}
	for _, id := range strings.Split(list, ",") {
		t.Run(id, func(t *testing.T) {
			begin := time.Now()
			if before := app(t, f, id); before["installed"] != false || before["available"] != true || before["serviceState"] != nil {
				t.Fatalf("unexpected status before: %v", before)
			}
			apply(t, id, "install")
			installed := app(t, f, id)
			t.Logf("%s in %s: %v", id, time.Since(begin).Round(time.Second), installed)
			if installed["installed"] != true || installed["installedVersion"] == nil || installed["updateAvailable"] != false {
				t.Fatalf("unexpected status after: %v", installed)
			}
			f.ok(t, "operator", "pkg.service.restart", object{"appId": id})
			time.Sleep(3 * time.Second)
			if state := app(t, f, id)["serviceState"]; state != "active" {
				t.Errorf("service is %v", state)
			}

			engine := strings.TrimRight(id, "0123456789.")
			if seed, ok := seeds[engine]; ok {
				if out, err := exec.Command(seed[0], seed[1:]...).CombinedOutput(); err != nil {
					t.Fatalf("seed: %v\n%s", err, out)
				}
				instance := find(f.ok(t, "viewer", "db.instances", object{}), "instances", "appId", id)
				t.Logf("%s", toJSON(instance))
				if instance == nil || instance["ok"] != true || instance["engine"] != engine {
					t.Fatalf("unexpected instance: %v", instance)
				}
				name := "nyra"
				if engine == "redis" {
					name = "db3"
				}
				if db := find(instance, "databases", "name", name); db == nil || db["objectCount"] != 1.0 {
					t.Errorf("unexpected database: %v", db)
				}
				if engine == "mysql" || engine == "mariadb" {
					if db := find(instance, "databases", "name", "è vuoto"); db == nil || db["objectCount"] != 0.0 {
						t.Errorf("unexpected empty database: %v", db)
					}
				}
			}
			f.ok(t, "operator", "service.restart", object{"service": serviceOf[id]})

			apply(t, id, "upgrade")
			apply(t, id, "remove")
			if after := app(t, f, id); after["installed"] != false || after["serviceState"] != nil {
				t.Errorf("unexpected status after removal: %v", after)
			}
			if left, _ := filepath.Glob("/tmp/nyra-repository-*"); len(left) != 0 {
				t.Errorf("temporary files left behind: %v", left)
			}
		})
	}
}

var serviceOf = map[string]string{
	"nginx": "nginx", "apache": "apache2", "openlitespeed": "lsws", "php8.4": "php8.4-fpm", "php8.1": "php8.1-fpm",
	"redis": "redis-server", "mariadb11.4": "mariadb", "mariadb10.11": "mariadb", "mysql8.4": "mysql", "mysql8.0": "mysql",
	"mongodb8.0": "mongod", "mongodb7.0": "mongod",
}
