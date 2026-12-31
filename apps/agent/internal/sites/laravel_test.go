package sites

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func laravelSite(t *testing.T) (*record, func(name, content string)) {
	t.Helper()
	t.Setenv("NYRA_SITES_ROOT", t.TempDir())
	r := &record{Domain: "x.test", Kind: "php", User: "site-x", Root: t.TempDir()}
	return r, func(name, content string) {
		t.Helper()
		file := filepath.Join(r.Root, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestLaravelDir(t *testing.T) {
	r, write := laravelSite(t)
	expect := func(want string, wantFound bool) {
		t.Helper()
		if dir, found := r.laravelDir(); dir != want || found != wantFound {
			t.Errorf("got %q %v, want %q %v", dir, found, want, wantFound)
		}
	}
	const composer = `{"require":{"laravel/framework":"^12.0"}}`
	expect("", false)
	write("composer.json", `{"require":{"symfony/console":"*"}}`)
	write("artisan", "")
	expect("", false)
	write("composer.json", composer)
	expect("", true)
	// la cartella pubblica dice quale dei due è il sito
	write("shop/composer.json", composer)
	write("shop/artisan", "")
	r.PublicDir = "shop/public"
	expect("shop", true)
	r.PublicDir = "public"
	expect("", true)
	// finché code o attività sono accese non si cambia progetto da soli
	r.Laravel = &laravelSettings{Path: "shop", Scheduler: true}
	expect("shop", true)
	r.Laravel.Scheduler = false
	expect("", true)
}

func TestLaravelState(t *testing.T) {
	r, write := laravelSite(t)
	write("vendor/laravel/framework/src/Illuminate/Foundation/Application.php", "<?php\n    const VERSION = '12.4.1';\n")
	write("storage/framework/down", `{"retry":60,"secret":"abc"}`)
	write("storage/logs/laravel.log", "x")
	write("storage/logs/not a log.txt", "x")
	root, err := os.OpenRoot(r.Root)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if got := readVersion(root, ""); got != "12.4.1" {
		t.Errorf("version %q", got)
	}
	if got := readMaintenance(root, "", nil); !got.Enabled || got.Secret == nil || *got.Secret != "abc" {
		t.Errorf("maintenance %+v", got)
	}
	if got := readMaintenance(root, "", map[string]string{"APP_MAINTENANCE_DRIVER": "cache"}); got.Supported || got.Enabled {
		t.Errorf("maintenance in the cache %+v", got)
	}
	if got := laravelLogs(root, ""); len(got) != 1 || got[0] != "laravel.log" {
		t.Errorf("logs %v", got)
	}
	env := dotenv([]byte("# APP_ENV=no\r\nAPP_ENV=production # x\r\nAPP_DEBUG=\"true\"\nAPP_KEY=\nexport QUEUE_CONNECTION='redis'\nAPP_ENV=local\n"))
	if env["APP_ENV"] != "production" || env["APP_DEBUG"] != "true" || env["APP_KEY"] != "" || env["QUEUE_CONNECTION"] != "redis" {
		t.Errorf("env %v", env)
	}
}

func TestLaravelParsing(t *testing.T) {
	commands, err := parseCommands("Deprecated: {x}\n" + `{"application":{},"commands":[{"name":"_complete","hidden":true},{"name":"migrate","description":"d","usage":["migrate [--force]"],"definition":{"arguments":[]}}]}`)
	if err != nil || len(commands) != 1 || commands[0].Usage != "migrate [--force]" {
		t.Errorf("%v %v", commands, err)
	}
	if _, err := parseCommands("boom"); err == nil {
		t.Error("no list should be an error")
	}
	failed, err := parseFailed("noise\n" + laravelMarker + `{"pending":[{"queue":"default","size":2}],"total":1,"jobs":[{"id":"a"}]}` + "\nmore")
	if err != nil || failed.Total != 1 || failed.Pending[0].Size != 2 || failed.Jobs[0].ID != "a" {
		t.Errorf("%v %v", failed, err)
	}
	if _, err := parseFailed(laravelMarker + `{"pending":[],"problem":"no database"}`); err == nil || !strings.Contains(err.Error(), "no database") {
		t.Errorf("got %v", err)
	}
	if got := envSnippet.ReplaceAllString("Encountered unexpected whitespace at [my secret].", ""); got != "Encountered unexpected whitespace." {
		t.Errorf("the value would end up in the audit log: %q", got)
	}
}

func TestSystemdTime(t *testing.T) {
	if got := systemdTime("Thu 2026-12-31 17:05:22 UTC"); got == nil || *got != "2026-12-31T17:05:22.000Z" {
		t.Errorf("unexpected time: %v", got)
	}
	for _, value := range []string{"", "n/a"} { // mai avviato
		if got := systemdTime(value); got != nil {
			t.Errorf("%q: %s", value, *got)
		}
	}
}

func TestLaravelQueueCommand(t *testing.T) {
	number := 5
	queue := laravelQueue{Mode: "demand", Queues: "high,default", Tries: 3, Timeout: 60, MemoryMB: 128, MaxJobs: &number}
	if got, want := queue.command(false), "queue:work --no-interaction --no-ansi --tries=3 --timeout=60 --memory=128 --queue=high,default --stop-when-empty --max-jobs=5"; got != want {
		t.Errorf("got %q", got)
	}
	queue.Mode = "always"
	if strings.Contains(queue.command(false), "stop-when-empty") {
		t.Error("an always-on worker must not stop")
	}
	if got := queue.command(true); !strings.HasPrefix(got, "horizon ") {
		t.Errorf("got %q", got)
	}
	for _, test := range []struct {
		state, sub, result string
		timer              bool
		want               string
	}{
		{"active", "running", "success", false, "running"},
		{"activating", "start", "success", true, "running"},
		{"activating", "auto-restart", "exit-code", false, "failed"},
		{"failed", "failed", "exit-code", true, "failed"},
		{"inactive", "dead", "success", true, "waiting"},
		{"inactive", "dead", "success", false, "stopped"},
	} {
		if got := queueState(map[string]string{"ActiveState": test.state, "SubState": test.sub, "Result": test.result}, test.timer); got != test.want {
			t.Errorf("%+v became %q", test, got)
		}
	}
}
