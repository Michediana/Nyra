package contract

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// TestComposerReal scarica Composer e lo usa in un sito vero per ogni PHP
// installato. NYRA_TEST_COMPOSER indica la serie ("8.5"). Come root, dove
// l'nginx di Nyra c'è già. Il sito di prova viene tolto e il php.ini torna com'era.
func TestComposerReal(t *testing.T) {
	series := os.Getenv("NYRA_TEST_COMPOSER")
	if series == "" {
		t.Skip("set NYRA_TEST_COMPOSER in a disposable machine")
	}
	f := startDocker(t)
	const domain, root = "composer.test", "/nyra/www/composer.test"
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
	for app, engine := range map[string]string{"php": "nginx", "lsphp": "openlitespeed", "frankenphp": "frankenphp"} {
		ini := "/nyra/etc/" + app + "/" + series + "/php.ini"
		if _, err := os.Stat(ini); err != nil {
			t.Logf("%s is not installed: skipped", app)
			continue
		}
		t.Run(app, func(t *testing.T) {
			shell("cp -p " + ini + " " + ini + ".composer-test")
			// la riga vuota dopo una sezione [PATH=…] è il caso peggiore: varrebbe solo lì
			shell("printf '\ndisable_functions = proc_open,exec\n[PATH=/nonexistent]\nmemory_limit = 1M\n' >>" + ini)
			t.Cleanup(func() {
				shell("mv " + ini + ".composer-test " + ini + "; systemctl try-restart nyra-" + app + "@" + series + " 2>/dev/null || true")
			})
			f.ok(t, "admin", "site.create", object{"domain": domain, "kind": "php", "phpVersion": series, "engine": engine})
			t.Cleanup(func() { f.ok(t, "admin", "site.delete", object{"domain": domain, "deleteFiles": true}) })
			user := shell("stat -c %U " + root)

			state := func() object { return f.ok(t, "viewer", "site.composer.get", object{"domain": domain}).(object) }
			if got := state(); got["problem"] != nil || len(got["projects"].([]any)) != 0 {
				t.Fatalf("unexpected state: %v", got)
			}
			run := object{"domain": domain, "action": "update"}
			f.fails(t, "admin", "site.composer.run", run, "non c'è un composer.json")

			// lo script prova l'utente, proc_open e il PHP del sito
			must(t, os.WriteFile(root+"/composer.json", []byte(`{"name":"nyra/test","require":{"psr/log":"^3.0"},
				"scripts":{"post-update-cmd":["id -un","@php -r 'echo \"disabled=[\", ini_get(\"disable_functions\"), \"] limit=\", ini_get(\"memory_limit\"), \" php=\", PHP_VERSION, PHP_EOL;'","touch /nyra/panel/x || echo confined"]}}`), 0o644))
			shell("chown " + user + ": " + root + "/composer.json")
			log := func(payload object, want string) string {
				t.Helper()
				job := f.waitJob(t, "site.composer.job", f.ok(t, "admin", "site.composer.run", payload).(object)["jobId"])
				if job["state"] != want {
					t.Fatalf("%v: %v\n%s", payload, job["error"], job["log"])
				}
				return job["log"].(string)
			}
			got := log(run, "success")
			for _, part := range []string{user + "\n", "disabled=[] limit=-1 php=" + series + ".", "confined", "Generating optimized autoload files"} {
				if !strings.Contains(got, part) {
					t.Errorf("%q is missing in\n%s", part, got)
				}
			}
			project := state()["projects"].([]any)[0].(object)
			if project["lock"] != true || project["vendor"] != true || project["packages"] != float64(1) || state()["version"] == nil {
				t.Errorf("unexpected project: %v", project)
			}
			if owner := shell("stat -c %U " + root + "/vendor/psr/log"); owner != user {
				t.Errorf("vendor belongs to %s", owner)
			}
			log(object{"domain": domain, "action": "install"}, "success")

			// sul web invece le funzioni restano disattivate
			must(t, os.WriteFile(root+"/x.php", []byte(`<?php require "vendor/autoload.php"; echo function_exists("proc_open") ? "OPEN" : "blocked", interface_exists("Psr\\Log\\LoggerInterface") ? " loaded" : "";`), 0o644))
			shell("chown " + user + ": " + root + "/x.php; systemctl try-restart nyra-" + app + "@" + series + " 2>/dev/null || true")
			page := ""
			for range 50 {
				if page = shell("curl -s -m 20 -H 'Host: " + domain + "' http://127.0.0.1/x.php"); strings.Contains(page, "loaded") {
					break
				}
				shell("sleep 0.1")
			}
			if page != "blocked loaded" {
				t.Errorf("the page says %q", page)
			}

			must(t, os.WriteFile(root+"/composer.json", []byte("{"), 0o644))
			log(run, "error")
			if out, err := try("ls /nyra/panel/x"); err == nil {
				t.Errorf("the script wrote outside the site: %s", out)
			}
		})
	}
	if got := shell("stat -c '%U %a' /nyra/server/composer/latest/composer.phar"); got != "root 755" {
		t.Errorf("unexpected permissions: %s", got)
	}
}
