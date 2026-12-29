package sites

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCaddyConf(t *testing.T) {
	version := "8.5"
	r := &record{Domain: "a.test", Kind: "php", PHPVersion: &version, Engine: "frankenphp", PublicDir: "public",
		Worker: "laravel", Root: t.TempDir(), User: "site-a"}
	r.applyDefaults()
	public := filepath.Join(r.Root, "public")
	if err := os.Mkdir(public, 0o755); err != nil {
		t.Fatal(err)
	}
	check := func(want bool, parts ...string) {
		t.Helper()
		conf := r.caddyConf(&poolOptions{processes: 10})
		for _, part := range parts {
			if strings.Contains(conf, part) != want {
				t.Errorf("%q present: %v\n%s", part, !want, conf)
			}
		}
	}
	// senza lo script il sito deve funzionare lo stesso
	check(true, "admin off", "num_threads 2\n\t\tmax_threads 10\n", `root "`+public+`"`)
	check(false, "worker", "max_requests")
	if !strings.Contains(r.workerProblem(), "octane:install") {
		t.Errorf("unexpected warning: %q", r.workerProblem())
	}
	script := filepath.Join(public, "frankenphp-worker.php")
	if err := os.WriteFile(script, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	check(true, `file "`+script+`"`, "num 2\n", "num_threads 1\n\t\tmax_threads 11\n")
	if problem := r.workerProblem(); problem != "" {
		t.Errorf("unexpected warning: %q", problem)
	}

	// il worker vale solo con FrankenPHP, e FrankenPHP solo con PHP
	r.Engine = "nginx"
	if r.applyDefaults(); r.Worker != "none" {
		t.Errorf("unexpected worker: %q", r.Worker)
	}
	r.Engine, r.Kind = "frankenphp", "static"
	if r.applyDefaults(); r.Engine != "nginx" {
		t.Errorf("unexpected engine: %q", r.Engine)
	}
}
