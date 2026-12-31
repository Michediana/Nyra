package contract

import (
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
	"time"
)

// TestLaravelReal pubblica un progetto Laravel vero e prova tutta la scheda.
// NYRA_TEST_LARAVEL indica la serie di PHP ("8.5"), già installata. Come root, dove
// l'nginx di Nyra c'è già. Il sito di prova viene tolto. Dura circa due minuti.
func TestLaravelReal(t *testing.T) {
	series := os.Getenv("NYRA_TEST_LARAVEL")
	if series == "" {
		t.Skip("set NYRA_TEST_LARAVEL in a disposable machine")
	}
	f := startDocker(t)
	const domain, root = "laravel.test", "/nyra/www/laravel.test"
	try := func(script string) (string, error) {
		out, err := exec.Command("bash", "-c", script).CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	shell := func(script string) string {
		t.Helper()
		out, err := try(script)
		if err != nil {
			t.Fatalf("%s: %v\n%s", script, err, out)
		}
		return out
	}
	eventually := func(what string, seconds int, done func() bool) {
		t.Helper()
		for deadline := time.Now().Add(time.Duration(seconds) * time.Second); !done(); time.Sleep(500 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("%s did not happen in %d s\n%s", what, seconds, shell("journalctl --no-pager -n 40 -t laravel -t systemd; cat "+root+"/storage/logs/*.log 2>/dev/null | head -c 3000"))
			}
		}
	}
	site := object{"domain": domain, "kind": "php", "phpVersion": series}
	f.ok(t, "admin", "site.create", site)
	t.Cleanup(func() {
		f.ok(t, "admin", "site.delete", object{"domain": domain, "deleteFiles": true})
		if left, _ := try("ls /etc/systemd/system | grep -E 'nyra-site-laravel-test.*(queue|schedule)'"); left != "" {
			t.Errorf("services left behind: %s", left)
		}
	})
	user := shell("stat -c %U " + root)
	of := func(more object) object {
		out := object{"domain": domain}
		for key, value := range more {
			out[key] = value
		}
		return out
	}
	state := func() object { return f.ok(t, "operator", "site.laravel.get", of(nil)).(object) }
	// il risultato di un comando lo vede solo un admin
	wait := func(id any) object {
		t.Helper()
		for range 600 {
			if job := f.ok(t, "admin", "site.laravel.job", object{"jobId": id}).(object); job["state"] != "running" {
				return job
			}
			time.Sleep(200 * time.Millisecond)
		}
		t.Fatal("the command does not end")
		return nil
	}
	artisan := func(command, want string) string {
		t.Helper()
		job := wait(f.ok(t, "admin", "site.laravel.run", of(object{"task": "artisan", "command": command})).(object)["jobId"])
		if job["state"] != want {
			t.Fatalf("artisan %s: %v\n%s", command, job["error"], job["log"])
		}
		return job["log"].(string)
	}
	status := func() string {
		return shell("curl -s -m 20 -o /dev/null -w '%{http_code}' -H 'Host: " + domain + "' http://127.0.0.1/")
	}

	if got := state(); got["path"] != nil {
		t.Fatalf("an empty site has no Laravel: %v", got)
	}
	shell("rm -f " + root + "/index.html; curl -fsSL https://github.com/laravel/laravel/archive/refs/heads/12.x.tar.gz | tar -xz --strip-components=1 -C " + root)
	// un job che dice con quale versione del codice gira, uno lento, uno che fallisce
	jobClass := func(name, body string) {
		must(t, os.MkdirAll(root+"/app/Jobs", 0o755))
		must(t, os.WriteFile(root+"/app/Jobs/"+name+".php", []byte("<?php\nnamespace App\\Jobs;\nuse Illuminate\\Contracts\\Queue\\ShouldQueue;\nuse Illuminate\\Foundation\\Queue\\Queueable;\nclass "+name+" implements ShouldQueue {\n use Queueable;\n public function handle(): void { "+body+" }\n}\n"), 0o644))
	}
	jobClass("Mark", `file_put_contents(storage_path("mark"), "one ".get_current_user()." ".posix_geteuid()."\n", FILE_APPEND);`)
	jobClass("Slow", `sleep(6); file_put_contents(storage_path("slow"), "done");`)
	jobClass("Broken", `throw new \RuntimeException("broken on purpose");`)
	must(t, os.WriteFile(root+"/routes/console.php", []byte(`<?php
use Illuminate\Support\Facades\{Artisan, Schedule};
Artisan::command('nyra:push {job}', function (string $job) { dispatch(new ("App\\Jobs\\$job")); });
Artisan::command('nyra:back', function () { sleep(4); file_put_contents(storage_path('back'), 'done'); });
Schedule::call(fn () => file_put_contents(storage_path('tick'), date('H:i')."\n", FILE_APPEND))->everyMinute()->name('tick');
Schedule::command('nyra:back')->everyMinute()->runInBackground();
`), 0o644))
	shell("chown -R " + user + ": " + root)

	if got := state(); got["path"] != "" || got["version"] != nil || got["env"].(object)["exists"] != false {
		t.Fatalf("without dependencies: %v", got)
	}
	site["publicDir"] = "public"
	f.ok(t, "admin", "site.update", site)
	job := f.waitJob(t, "site.composer.job", f.ok(t, "admin", "site.composer.run", of(object{"action": "install"})).(object)["jobId"])
	if job["state"] != "success" {
		t.Fatalf("composer: %v", job["log"])
	}

	// .env: dall'esempio, con i valori sbagliati rifiutati senza ripeterli
	env := func() object { return f.ok(t, "admin", "site.laravel.env.read", of(nil)).(object) }
	first := env()
	content := first["content"].(string)
	if first["exists"] != false || !strings.Contains(content, "APP_KEY=") {
		t.Fatalf("the example is missing: %v", first)
	}
	write := func(content string, revision any) object { return of(object{"content": content, "revision": revision}) }
	f.ok(t, "admin", "site.laravel.env.write", write(content, first["revision"]))
	f.fails(t, "admin", "site.laravel.env.write", write(content, first["revision"]), "è cambiato")
	artisan("key:generate --force", "success")
	artisan("migrate --force", "success")
	now := env()
	f.fails(t, "admin", "site.laravel.env.write", write("DB_PASSWORD=top secret\n", now["revision"]), "non è valido")
	if shell("grep -c 'top secret' /nyra/panel/*.log /var/log/nyra/audit.log 2>/dev/null | grep -v ':0' || true") != "" {
		t.Error("the password is in the logs")
	}
	if env()["revision"] != now["revision"] {
		t.Error("an invalid .env was saved")
	}
	if got := shell("stat -c '%U %a' " + root + "/.env"); got != user+" 600" {
		t.Errorf(".env belongs to %s", got)
	}
	if status() != "200" {
		t.Fatalf("the site answers %s", status())
	}

	// con la configurazione in cache le modifiche devono valere lo stesso
	artisan("optimize", "success")
	now = env()
	tricky := `it's "quoted" $HOME ` + "`id`"
	changed := regexp.MustCompile(`(?m)^APP_NAME=.*$`).ReplaceAllLiteralString(now["content"].(string), `APP_NAME=Changed`) + "\n# " + tricky + "\n"
	if got := f.ok(t, "admin", "site.laravel.env.write", write(changed, now["revision"])).(object); got["warning"] != nil {
		t.Errorf("warning: %v", got)
	}
	if env()["content"] != changed {
		t.Error("the content changed while saving")
	}
	if got := artisan("config:show app.name", "success"); !strings.Contains(got, "Changed") {
		t.Errorf("the cache is stale: %s", got)
	}

	if got := state(); got["configCached"] != true || got["version"] == nil || got["env"].(object)["key"] != true || got["assets"] == nil {
		t.Errorf("state: %v", got)
	}

	// manutenzione
	f.ok(t, "operator", "site.laravel.maintenance", of(object{"enabled": true}))
	maintenance := state()["maintenance"].(object)
	if maintenance["enabled"] != true || maintenance["secret"] == nil || status() != "503" {
		t.Errorf("maintenance: %v, the site answers %s", maintenance, status())
	}
	if got := f.ok(t, "viewer", "site.laravel.get", of(nil)).(object)["maintenance"].(object); got["secret"] != nil {
		t.Error("a viewer sees the secret")
	}
	secret := maintenance["secret"].(string)
	if got := shell("curl -s -m 20 -o /dev/null -w '%{http_code}' -L -c /tmp/nyra-jar -b /tmp/nyra-jar -H 'Host: " + domain + "' http://127.0.0.1/" + secret + " ; rm -f /tmp/nyra-jar"); got[:1] == "5" {
		t.Errorf("the secret does not open the site: %s", got)
	}
	f.ok(t, "operator", "site.laravel.maintenance", of(object{"enabled": false}))
	if status() != "200" {
		t.Errorf("after maintenance the site answers %s", status())
	}

	// comandi
	commands := f.ok(t, "admin", "site.laravel.commands", of(nil)).(object)["commands"].([]any)
	if len(commands) < 50 {
		t.Errorf("only %d commands", len(commands))
	}
	artisan("nope:nope", "error")
	started := f.ok(t, "admin", "site.laravel.run", of(object{"task": "artisan", "command": "queue:work"})).(object)["jobId"]
	eventually("the start of the command", 20, func() bool {
		return strings.Contains(f.ok(t, "admin", "site.laravel.job", object{"jobId": started}).(object)["log"].(string), "queue:work")
	})
	f.fails(t, "admin", "site.laravel.run", of(object{"task": "artisan", "command": "about"}), "già in corso")
	f.ok(t, "admin", "site.laravel.cancel", object{"jobId": started})
	wait(started) // il worker, chiuso, dice che è andato tutto bene
	if got := f.ok(t, "operator", "site.laravel.schedule", of(nil)).(object)["schedule"].(string); !strings.Contains(got, "nyra:back") {
		t.Errorf("schedule: %s", got)
	}

	// attività e code, su richiesta
	queue := object{"enabled": true, "mode": "demand", "queues": "", "tries": 1, "timeout": 60, "memoryMb": 128, "maxJobs": nil, "maxTime": nil}
	settings := func(scheduler bool) object { return of(object{"scheduler": scheduler, "queue": queue}) }
	artisan("nyra:push Mark", "success")
	artisan("nyra:push Broken", "success")
	if got := f.ok(t, "operator", "site.laravel.failed", of(nil)).(object); got["pending"].([]any)[0].(object)["size"] != float64(2) {
		t.Errorf("pending: %v", got)
	}
	f.ok(t, "admin", "site.laravel.write", settings(true))
	exists := func(name string) func() bool {
		return func() bool { _, err := os.Stat(root + "/storage/" + name); return err == nil }
	}
	eventually("the queued job", 75, exists("mark"))
	eventually("the scheduled task", 75, exists("tick"))
	eventually("the background task", 20, exists("back"))
	if owner := shell("stat -c %U " + root + "/storage/mark " + root + "/storage/tick | sort -u"); owner != user {
		t.Errorf("the services run as %s", owner)
	}
	eventually("the failed job", 10, func() bool {
		return f.ok(t, "operator", "site.laravel.failed", of(nil)).(object)["total"] == float64(1)
	})
	failed := f.ok(t, "operator", "site.laravel.failed", of(nil)).(object)["jobs"].([]any)[0].(object)
	if failed["name"] != "App\\Jobs\\Broken" || !strings.Contains(failed["error"].(string), "broken on purpose") {
		t.Errorf("failed: %v", failed)
	}
	f.ok(t, "operator", "site.laravel.failed.run", of(object{"action": "retry", "ids": []any{failed["id"]}}))
	if got := f.ok(t, "operator", "site.laravel.failed", of(nil)).(object); got["total"] != float64(0) || got["pending"].([]any)[0].(object)["size"] != float64(1) {
		t.Errorf("after the retry: %v", got)
	}
	got := state()
	if scheduler := got["scheduler"].(object); scheduler["active"] != true || scheduler["lastRunAt"] == nil {
		t.Errorf("scheduler: %v", scheduler)
	}
	log := f.ok(t, "viewer", "site.laravel.logs", of(object{"source": "scheduler"})).(object)["logs"].(string)
	if !strings.Contains(log, "tick") || strings.Contains(log, "Started") {
		t.Errorf("scheduler log: %s", log)
	}

	// sempre acceso: un deploy cambia il codice senza interrompere il job in corso
	queue["mode"] = "always"
	f.ok(t, "admin", "site.laravel.write", settings(false))
	unit := shell("basename /etc/systemd/system/nyra-" + user + "-queue.service")
	pid := func() string { return shell("systemctl show -p MainPID --value " + unit) }
	eventually("the worker", 20, func() bool { return state()["queue"].(object)["state"] == "running" })
	artisan("nyra:push Slow", "success")
	eventually("the slow job", 20, func() bool {
		return strings.Contains(shell("journalctl --no-pager -o cat -u "+unit), "Jobs\\Slow")
	})
	before := pid()
	jobClass("Mark", `file_put_contents(storage_path("mark"), "two\n", FILE_APPEND);`)
	now = env()
	f.ok(t, "admin", "site.laravel.env.write", write(now["content"].(string)+"\n", now["revision"])) // riavvia le code come un deploy
	eventually("the end of the slow job", 20, exists("slow"))
	eventually("the new worker", 20, func() bool { return pid() != before && pid() != "0" })
	artisan("nyra:push Mark", "success")
	eventually("the job with the new code", 20, func() bool { return strings.Contains(shell("cat "+root+"/storage/mark"), "two") })
	if got := state()["queue"].(object); got["memoryBytes"] == nil {
		t.Errorf("queue: %v", got)
	} else {
		t.Logf("the worker uses %.0f MB", got["memoryBytes"].(float64)/1024/1024)
	}

	// spento il sito non deve restare acceso niente
	f.ok(t, "admin", "site.toggle", object{"domain": domain, "enabled": false})
	if out, err := try("systemctl is-active " + unit); err == nil {
		t.Errorf("the worker is %s with the site disabled", out)
	}
	f.ok(t, "admin", "site.toggle", object{"domain": domain, "enabled": true})
	eventually("the worker after enabling the site", 20, func() bool { return state()["queue"].(object)["state"] == "running" })
}
