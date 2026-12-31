package contract

import (
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// TestCronReal prova cron e statistiche con un sito vero. NYRA_TEST_CRON=1, come root,
// dove l'nginx di Nyra c'è già. Il sito di prova viene tolto. Dura circa due minuti.
func TestCronReal(t *testing.T) {
	if os.Getenv("NYRA_TEST_CRON") == "" {
		t.Skip("set NYRA_TEST_CRON in a disposable machine")
	}
	f := startDocker(t)
	const domain, root = "cron.test", "/nyra/www/cron.test"
	shell := func(script string) string {
		t.Helper()
		out, err := exec.Command("bash", "-c", script).CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", script, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	units := func() string { return shell("ls /etc/systemd/system | grep -E 'nyra-site-cron-test.*-cron-' || true") }
	f.ok(t, "admin", "site.create", object{"domain": domain, "kind": "static"})
	t.Cleanup(func() {
		f.ok(t, "admin", "site.delete", object{"domain": domain, "deleteFiles": true})
		if left := units(); left != "" {
			t.Errorf("services left behind: %s", left)
		}
	})
	user := shell("stat -c %U " + root)
	jobs := func(role string) []any {
		return f.ok(t, role, "site.cron.list", object{"domain": domain}).(object)["jobs"].([]any)
	}
	job := func(name string) object {
		t.Helper()
		for _, item := range jobs("admin") {
			if item.(object)["name"] == name {
				return item.(object)
			}
		}
		t.Fatalf("no job %s", name)
		return nil
	}
	save := func(more object) {
		t.Helper()
		out := object{"domain": domain, "schedule": "* * * * *", "enabled": true}
		for key, value := range more {
			out[key] = value
		}
		f.ok(t, "admin", "site.cron.save", out)
	}
	of := func(name string, more object) object {
		out := object{"domain": domain, "id": job(name)["id"]}
		for key, value := range more {
			out[key] = value
		}
		return out
	}
	run := func(name string) object {
		t.Helper()
		f.ok(t, "operator", "site.cron.run", of(name, object{"running": true}))
		for range 100 {
			time.Sleep(200 * time.Millisecond)
			if state := job(name); state["running"] == false && state["lastFinishedAt"] != nil {
				return state
			}
		}
		t.Fatalf("%s does not end: %v", name, job(name))
		return nil
	}

	save(object{"name": "Tick 100%", "command": "id -un >>tick\necho \"$HOME % $$\" 'secret-word'"})
	save(object{"name": "Broken", "command": "echo before; exit 3", "enabled": false})
	save(object{"name": "Slow", "command": "sleep 100", "enabled": false})
	if got := strings.Count(units(), "\n") + 1; got != 4 {
		t.Errorf("unexpected services: %s", units())
	}
	if state := run("Tick 100%"); state["lastSuccess"] != true || state["nextRunAt"] == nil {
		t.Errorf("unexpected state: %v", state)
	}
	if got := shell("sort -u " + root + "/tick"); got != user {
		t.Errorf("runs as %s, not %s", got, user)
	}
	if logs := f.ok(t, "operator", "site.cron.logs", of("Tick 100%", nil)).(object)["logs"].(string); !strings.Contains(logs, "/nyra/data/sites/"+user+" % ") || !strings.Contains(logs, "secret-word") {
		t.Errorf("unexpected log: %s", logs)
	}
	if state := run("Broken"); state["lastSuccess"] != false || state["lastError"] != "3" || state["nextRunAt"] != nil {
		t.Errorf("unexpected state: %v", state)
	}
	// il comando non si deve vedere da altri utenti
	if got := shell("runuser -u nobody -- sh -c 'cat /etc/systemd/system/nyra-" + user + "-cron-*; systemctl show \"nyra-" + user + "-cron-*\"; cat /nyra/panel/sites/" + domain + "/cron/* 2>&1 || true'"); strings.Contains(got, "secret-word") {
		t.Error("another user can read the command")
	}
	if jobs("operator")[0].(object)["command"] != nil {
		t.Error("an operator must not see the command")
	}
	f.ok(t, "operator", "site.cron.run", of("Slow", object{"running": true}))
	time.Sleep(time.Second)
	if job("Slow")["running"] != true {
		t.Error("Slow is not running")
	}
	f.ok(t, "operator", "site.cron.run", of("Slow", object{"running": false}))
	time.Sleep(2 * time.Second)
	if state := job("Slow"); state["running"] != false || state["lastFinishedAt"] == nil {
		t.Errorf("Slow was not stopped: %v", state)
	}

	// da solo, al minuto
	before := shell("wc -l <" + root + "/tick")
	time.Sleep(65 * time.Second)
	if after := shell("wc -l <" + root + "/tick"); after == before {
		t.Errorf("the timer did not start the job: %s", shell("systemctl list-timers --all --no-pager | grep cron-test"))
	}

	f.ok(t, "operator", "site.toggle", object{"domain": domain, "enabled": false})
	if units() != "" {
		t.Errorf("a disabled site keeps its cron: %s", units())
	}
	f.ok(t, "operator", "site.toggle", object{"domain": domain, "enabled": true})
	f.ok(t, "admin", "site.cron.delete", of("Broken", nil))
	if got := units(); strings.Count(got, "\n")+1 != 3 {
		t.Errorf("unexpected services: %s", got)
	}

	// statistiche: il primo avvio della vista riprende il log, il resto arriva da solo
	live := func() object { return f.ok(t, "viewer", "site.stats.live", object{"domain": domain}).(object) }
	get := "curl -s -o /dev/null -H 'Host: " + domain + "' http://127.0.0.1/"
	shell("for i in 1 2 3; do " + get + "; done; " + get + "manca?x=1")
	if got := live(); got["requests"].(float64) != 4 || got["averageMs"] == nil {
		t.Fatalf("unexpected statistics: %v", got)
	}
	save(object{"name": "Busy", "command": "timeout 6 sh -c 'while :; do :; done'", "enabled": false})
	f.ok(t, "operator", "site.cron.run", of("Busy", object{"running": true}))
	shell(get)
	time.Sleep(3 * time.Second)
	got := live()
	usage := got["usage"].([]any)
	if got["requests"].(float64) != 5 || len(usage) == 0 || usage[len(usage)-1].(object)["cpuPercent"].(float64) < 5 {
		t.Errorf("unexpected statistics: %v", got)
	}
	if pages := got["pages"].([]any); len(pages) != 2 || pages[0].(object)["name"] != "/" || pages[1].(object)["name"] != "/manca" {
		t.Errorf("unexpected pages: %v", pages)
	}
	f.ok(t, "viewer", "site.stats.history", object{"domain": domain, "range": "7d"})
}
