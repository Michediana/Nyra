package contract

import (
	"strings"
	"testing"
)

func (f filesystem) config(t *testing.T, app, series, name string) object {
	t.Helper()
	got := find(f.ok(t, "admin", "stack.config.read", object{"app": app, "series": series}).(object), "files", "name", name)
	if got == nil {
		t.Fatalf("%s has no %s", app, name)
	}
	return got
}

func TestStackConfigSimulated(t *testing.T) {
	t.Parallel()
	f := filesystem{start(t, "NYRA_PKG_SIMULATE=1", "NYRA_HOME="+t.TempDir()), "\x00"}
	target := object{"app": "mariadb", "series": "10.11"}
	f.fails(t, "operator", "stack.config.read", target, "requires the admin role") // può contenere password
	f.fails(t, "admin", "stack.config.read", object{"app": "redis", "series": "8.12"}, "non è installato")
	first := f.config(t, "mariadb", "10.11", "my.cnf")
	write := func(name, content string, version any) object {
		return object{"app": "mariadb", "series": "10.11", "name": name, "content": content, "version": version}
	}
	f.fails(t, "operator", "stack.config.write", write("my.cnf", "x", ""), "requires the admin role")
	for _, name := range []string{"../my.cnf", "instance.json", "/etc/passwd"} {
		f.fails(t, "admin", "stack.config.write", write(name, "x", ""), "invalid request")
	}
	f.fails(t, "admin", "stack.config.write", write("sites.conf", "x", ""), "non ha un file")
	f.fails(t, "admin", "stack.config.write", write("my.cnf", "x", "vecchia"), "è cambiato")
	f.fails(t, "admin", "stack.config.write", write("my.cnf", " \n", first["version"]), "vuoto")
	f.succeed(t, "stack.config.write", write("my.cnf", "[mysqld]\r\nmax_connections = 50", first["version"]))
	second := f.config(t, "mariadb", "10.11", "my.cnf")
	if second["content"] != "[mysqld]\nmax_connections = 50\n" || second["previous"] != first["content"] || second["version"] == first["version"] {
		t.Errorf("unexpected config: %v", second)
	}
	started := f.ok(t, "admin", "stack.config.write", write("my.cnf", "configurazione-errata", second["version"])).(object)
	if job := f.waitJob(t, "stack.job", started["jobId"]); job["state"] != "error" || !strings.Contains(job["error"].(string), "non è valida") {
		t.Errorf("unexpected job: %v", job)
	}
	if got := f.config(t, "mariadb", "10.11", "my.cnf")["content"]; got != second["content"] {
		t.Errorf("the previous file should be back: %v", got)
	}
}
