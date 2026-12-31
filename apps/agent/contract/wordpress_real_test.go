package contract

import (
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// TestWordPressReal installa un WordPress vero e prova tutta la scheda. NYRA_TEST_WORDPRESS
// indica l'istanza del database ("mysql@8.4") e NYRA_TEST_PHP la serie di PHP. Come root,
// dove l'nginx di Nyra c'è già. Siti, database e backup di prova vengono tolti.
func TestWordPressReal(t *testing.T) {
	instance, series := os.Getenv("NYRA_TEST_WORDPRESS"), os.Getenv("NYRA_TEST_PHP")
	if instance == "" || series == "" {
		t.Skip("set NYRA_TEST_WORDPRESS and NYRA_TEST_PHP in a disposable machine")
	}
	f := startDocker(t)
	// più siti insieme, con lo stesso agent; con -test.run se ne sceglie uno
	for domain, engine := range map[string]string{"wptoolkit.test": "nginx", "wpupdates.test": "nginx", "wpcopies.test": "nginx",
		"wptoolkit-ols.test": "openlitespeed", "wptoolkit-apache.test": "apache", "wptoolkit-franken.test": "frankenphp"} {
		t.Run(domain, func(t *testing.T) {
			t.Parallel()
			tryWordPress(t, f, domain, engine, instance, series)
		})
	}
}

func tryWordPress(t *testing.T, f filesystem, domain, engine, instance, series string) {
	copied := "copia-" + domain
	root := "/nyra/www/" + domain
	shell := func(script string) string {
		t.Helper()
		out, err := exec.Command("bash", "-c", script).CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", script, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	of := func(more object) object {
		out := object{"domain": domain}
		for key, value := range more {
			out[key] = value
		}
		return out
	}
	drop := func(name string) {
		t.Cleanup(func() {
			list := f.ok(t, "admin", "site.list", object{}).(object)["sites"].([]any)
			for _, item := range list {
				site := item.(object)
				if site["domain"] != name {
					continue
				}
				if state := f.ok(t, "admin", "site.wordpress.get", object{"domain": name}).(object); state["points"] != nil {
					for _, point := range state["points"].([]any) {
						f.ok(t, "admin", "site.wordpress.point", object{"domain": name, "action": "delete", "id": point.(object)["id"]})
					}
				}
				f.ok(t, "admin", "site.delete", object{"domain": name, "deleteFiles": true})
				for _, link := range site["databases"].([]any) {
					link := link.(object)
					f.ok(t, "admin", "db.user.delete", object{"instanceId": link["instanceId"], "username": link["name"]})
					job := f.ok(t, "admin", "db.database.delete", object{"instanceId": link["instanceId"], "name": link["name"], "backup": false}).(object)
					f.waitJob(t, "stack.job", job["jobId"])
				}
			}
		})
	}
	log := ""
	wait := func(operation string, payload object, want string) {
		t.Helper()
		started := time.Now()
		id := f.ok(t, "admin", operation, payload).(object)["jobId"]
		for {
			job := f.ok(t, "admin", "site.wordpress.job", object{"jobId": id}).(object)
			if job["state"] == "running" && time.Since(started) < 5*time.Minute {
				time.Sleep(200 * time.Millisecond)
				continue
			}
			log = job["log"].(string)
			t.Logf("%s %v: %v in %s", operation, payload["action"], job["state"], time.Since(started).Round(time.Second))
			if job["state"] != want {
				t.Fatalf("%s: %v\n%s", operation, job["error"], log)
			}
			return
		}
	}
	state := func(name string) object {
		t.Helper()
		out := f.ok(t, "admin", "site.wordpress.get", object{"domain": name}).(object)
		if out["info"] == nil {
			t.Fatalf("%s cannot be read: %v", name, out)
		}
		return out
	}
	info := func(name string) object { t.Helper(); return state(name)["info"].(object) }
	client := &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	get := func(host, path string) (int, http.Header, string) {
		t.Helper()
		request, _ := http.NewRequest("GET", "http://127.0.0.1"+path, nil)
		request.Host = host
		response, err := client.Do(request)
		must(t, err)
		defer response.Body.Close()
		body := new(strings.Builder)
		_, err = io.Copy(body, response.Body)
		must(t, err)
		return response.StatusCode, response.Header, body.String()
	}
	status := func(path string, want int) {
		t.Helper()
		got := 0
		for range 20 { // nginx si ricarica senza farsi aspettare
			if got, _, _ = get(domain, path); got == want {
				return
			}
			time.Sleep(200 * time.Millisecond)
		}
		t.Errorf("%s: %d instead of %d", path, got, want)
	}
	wp := func(command string) string {
		t.Helper()
		wait("site.wordpress.run", of(object{"command": command}), "success")
		return log
	}

	f.ok(t, "admin", "site.create", object{"domain": domain, "kind": "php", "phpVersion": series, "engine": engine})
	drop(copied)
	drop(domain)
	const password = "Una password 'strana' $HOME"
	wait("site.wordpress.install", of(object{"instanceId": instance, "title": "Prova d'installazione", "username": "capo", "password": password, "email": "capo@x.test"}), "success")
	if strings.Contains(log, "strana") {
		t.Error("the password is in the log")
	}
	first := info(domain)
	if first["title"] != "Prova d'installazione" || first["locale"] != "it_IT" || first["home"] != "http://"+domain {
		t.Fatalf("unexpected site: %v", first)
	}
	status("/", 200)
	status("/wp-login.php", 200)
	if strings.HasPrefix(domain, "wptoolkit") {
		t.Run("measures", func(t *testing.T) {
			shell("cd " + root + " && install -d wp-content/cache && echo '<?php echo 1;' | tee wp-content/uploads/a.php wp-content/cache/a.php >/dev/null; echo x >wp-content/debug.log; chown -R --reference=wp-config.php wp-content; touch wp-content/of-root")
			for _, path := range []string{"/wp-config.php", "/wp-content/uploads/a.php", "/wp-content/cache/a.php", "/wp-includes/version.php", "/readme.html", "/wp-content/debug.log"} {
				status(path, 403)
			}
			status("/wp-includes/js/tinymce/wp-tinymce.php", 200)
			status("/xmlrpc.php", 405)
			wait("site.wordpress.security", of(object{"apply": []any{"xmlrpc", "authors", "hotlink", "permissions", "keys", "concat", "pingbacks", "db-prefix"}}), "success")
			status("/xmlrpc.php", 403)
			status("/?author=1", 403)
			status("/?x=1&author=1", 403)
			status("/", 200)
			for _, item := range state(domain)["measures"].([]any) {
				if item := item.(object); item["active"] != true {
					t.Errorf("not active: %v", item["id"])
				}
			}
			wait("site.wordpress.security", of(object{"revert": []any{"xmlrpc", "authors", "file-edit", "concat", "pingbacks"}}), "success")
			status("/xmlrpc.php", 405)
		})
		t.Run("login", func(t *testing.T) {
			address := f.ok(t, "admin", "site.wordpress.login", of(nil)).(object)["url"].(string)
			path := strings.TrimPrefix(address, "http://"+domain)
			code, headers, _ := get(domain, path)
			if code != 302 || !strings.Contains(strings.Join(headers["Set-Cookie"], ";"), "wordpress_logged_in") {
				t.Fatalf("not logged in: %d %v", code, headers)
			}
			if code, _, _ := get(domain, path); code == 302 {
				if _, headers, _ := get(domain, path); len(headers["Set-Cookie"]) > 0 {
					t.Error("it works twice")
				}
			}
		})
		t.Run("settings", func(t *testing.T) {
			admin := info(domain)["admins"].([]any)[0].(object)
			f.ok(t, "admin", "site.wordpress.password", of(object{"user": admin["id"], "password": "Un'altra password"}))
			if out := wp(`eval 'echo is_wp_error(wp_authenticate("capo", chr(85)."n".chr(39)."altra password")) ? "wrong" : "right";'`); !strings.Contains(out, "right") {
				t.Error(out)
			}
			f.ok(t, "admin", "site.wordpress.settings", of(object{"indexing": false, "cron": true, "debug": object{"enabled": true, "log": true, "display": false, "scripts": false, "queries": false},
				"auto": object{"managed": true, "core": "all", "plugins": true, "themes": false}}))
			got := state(domain)
			read := got["info"].(object)
			if read["indexing"] != false || read["cronDisabled"] != true || read["updaterDisabled"] != true || got["cron"] != true || read["debug"].(object)["log"] != true || got["auto"].(object)["managed"] != true {
				t.Errorf("settings: %v", got)
			}
			wp(`eval 'error_log("segno di prova");'`)
			if logs := f.ok(t, "admin", "site.wordpress.logs", of(nil)).(object)["logs"].(string); !strings.Contains(logs, "segno di prova") {
				t.Errorf("debug log: %q", logs)
			}
			f.ok(t, "admin", "site.wordpress.settings", of(object{"indexing": true, "cron": false, "debug": object{"enabled": false, "log": false, "display": false, "scripts": false, "queries": false}}))
			if got := state(domain); got["cron"] != false || got["info"].(object)["cronDisabled"] != false {
				t.Error("cron is still ours")
			}
			f.ok(t, "operator", "site.wordpress.maintenance", of(object{"enabled": true}))
			status("/", 503)
			f.ok(t, "operator", "site.wordpress.maintenance", of(object{"enabled": false}))
			status("/", 200)
			f.ok(t, "admin", "site.wordpress.protect", of(object{"username": "ospite", "password": "una password"}))
			status("/", 401)
			if code := shell("curl -s -o /dev/null -w '%{http_code}' -u 'ospite:una password' -H 'Host: " + domain + "' http://127.0.0.1/"); code != "200" {
				t.Errorf("right password: %s", code)
			}
			if code := shell("curl -s -o /dev/null -w '%{http_code}' -u 'ospite:sbagliata' -H 'Host: " + domain + "' http://127.0.0.1/"); code != "401" {
				t.Errorf("wrong password: %s", code)
			}
			status("/.well-known/acme-challenge/x", 404)
			f.ok(t, "admin", "site.wordpress.protect", of(object{"username": nil}))
			status("/", 200)
		})
		t.Run("verify", func(t *testing.T) {
			wait("site.wordpress.verify", of(nil), "success")
			shell("echo '// x' >>" + root + "/wp-includes/plugin.php")
			wait("site.wordpress.verify", of(nil), "error")
			if !strings.Contains(log, "wp-includes/plugin.php") {
				t.Error(log)
			}
			wait("site.wordpress.verify", of(object{"repair": true}), "success")
			wait("site.wordpress.verify", of(nil), "success")
		})
		return
	}
	if domain == "wpupdates.test" {
		t.Run("updates", func(t *testing.T) {
			if found := f.ok(t, "admin", "site.wordpress.search", of(object{"kind": "plugin", "query": "classic editor"})).(object)["results"].([]any); len(found) == 0 {
				t.Error("nothing found")
			}
			wp("plugin install classic-editor --version=1.6.3 --activate")
			wp("core download --version=6.7.1 --force --skip-content")
			read := f.ok(t, "admin", "site.wordpress.get", of(object{"refresh": true})).(object)["info"].(object)
			if read["version"] != "6.7.1" || read["core"].(object)["minor"] == nil || read["core"].(object)["major"] == nil {
				t.Fatalf("updates not found: %v", read["core"])
			}
			wait("site.wordpress.update", of(object{"core": "minor", "plugins": []any{"classic-editor"}}), "success")
			read = info(domain)
			if version := read["version"].(string); !strings.HasPrefix(version, "6.7.") || version == "6.7.1" {
				t.Errorf("minor update: %s", version)
			}
			for _, item := range read["plugins"].([]any) {
				if item := item.(object); item["slug"] == "classic-editor" && (item["version"] == "1.6.3" || item["update"] != nil) {
					t.Errorf("plugin not updated: %v", item)
				}
			}
			// un plugin che dopo l'aggiornamento rompe il sito: si torna indietro
			shell("cd " + root + "/wp-content && install -d mu-plugins && cat >mu-plugins/break.php <<'X'\n<?php add_action('template_redirect', function () { global $wp_version; if (strpos($wp_version, '6.7.') !== 0) { nope(); } });\nX\nchown -R --reference=. mu-plugins")
			wait("site.wordpress.update", of(object{"core": "all"}), "error")
			if version := info(domain)["version"].(string); !strings.HasPrefix(version, "6.7.") {
				t.Errorf("not restored: %s", version)
			}
			status("/", 200)
			shell("rm -r " + root + "/wp-content/mu-plugins")
			wait("site.wordpress.update", of(object{"core": "all"}), "success")
			if version := info(domain)["version"]; version != first["version"] {
				t.Errorf("major update: %v", version)
			}
			wait("site.wordpress.extension", of(object{"kind": "plugin", "action": "deactivate", "slugs": []any{"classic-editor"}}), "success")
			wait("site.wordpress.extension", of(object{"kind": "plugin", "action": "delete", "slugs": []any{"classic-editor"}}), "success")
			wait("site.wordpress.extension", of(object{"kind": "plugin", "action": "install", "slugs": []any{"hello-dolly"}, "activate": true}), "success")
		})

		return
	}
	t.Run("points", func(t *testing.T) {
		wait("site.wordpress.point", of(object{"action": "create"}), "success")
		wp("option update blogname Cambiato")
		shell("rm " + root + "/wp-login.php")
		point := state(domain)["points"].([]any)[0].(object)["id"]
		wait("site.wordpress.point", of(object{"action": "restore", "id": point}), "success")
		status("/wp-login.php", 200)
		if title := info(domain)["title"]; title != first["title"] {
			t.Errorf("title: %v", title)
		}
		if got := len(state(domain)["points"].([]any)); got > 5 {
			t.Errorf("%d points", got)
		}
	})
	t.Run("copies", func(t *testing.T) {
		wp(`post create --post_title=Collegamento --post_status=publish --post_content='<a href="http://` + domain + `/x">x</a>'`)
		wait("site.wordpress.copy", of(object{"target": copied, "create": true}), "success")
		read := info(copied)
		if read["home"] != "http://"+copied || read["indexing"] != false || read["database"].(object)["name"] == info(domain)["database"].(object)["name"] {
			t.Errorf("clone: %v", read)
		}
		code, _, body := get(copied, "/")
		if code != 200 || strings.Contains(body, "//"+domain) || !strings.Contains(body, "Collegamento") {
			t.Errorf("clone page: %d", code)
		}
		if owner := shell("stat -c %U /nyra/www/" + copied + "/wp-config.php"); owner != shell("stat -c %U /nyra/www/"+copied) {
			t.Errorf("owner: %s", owner)
		}
		// e dalla copia all'originale
		wait("site.wordpress.run", object{"domain": copied, "command": "option update blogname 'Dalla copia'"}, "success")
		wait("site.wordpress.copy", object{"domain": copied, "target": domain, "create": false}, "success")
		read = info(domain)
		if read["title"] != "Dalla copia" || read["home"] != "http://"+domain || read["indexing"] != true {
			t.Errorf("copy back: %v", read)
		}
		if _, _, body := get(domain, "/"); strings.Contains(body, copied) {
			t.Error("the page still names the copy")
		}
	})
	t.Run("move", func(t *testing.T) {
		f.fails(t, "admin", "site.wordpress.move", of(object{"url": "https://" + domain}), "non ha un certificato")
		f.fails(t, "admin", "site.wordpress.move", of(object{"url": "http://altro.test"}), "uno dei domini")
	})
	t.Run("foreign database", func(t *testing.T) {
		wp("config set DB_NAME mysql")
		got := f.ok(t, "admin", "site.wordpress.get", of(nil)).(object)
		if got["info"] != nil && got["unlinked"] != true {
			t.Error("a database that is not linked must be refused")
		}
		wait("site.wordpress.point", of(object{"action": "create"}), "error")
	})
}
