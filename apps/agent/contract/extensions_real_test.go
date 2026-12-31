package contract

import (
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestExtensionsReal aggiunge e toglie estensioni a PHP-FPM, LSPHP e FrankenPHP,
// ognuno con un sito suo. NYRA_TEST_EXTENSIONS è una serie di PHP non ancora
// installata ("8.4"). Come root, dove nginx e OpenLiteSpeed di Nyra ci sono già.
func TestExtensionsReal(t *testing.T) {
	series := os.Getenv("NYRA_TEST_EXTENSIONS")
	if series == "" {
		t.Skip("set NYRA_TEST_EXTENSIONS in a disposable machine")
	}
	f := startDocker(t)
	shell := func(t *testing.T, script string) string {
		t.Helper()
		out, err := exec.Command("bash", "-c", script).CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", script, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	for _, item := range []struct {
		app, engine string
		first       []string // da aggiungere insieme
		broken      []string // non stanno insieme
	}{
		{"php", "nginx", []string{"imagick", "memcached", "xdebug"}, []string{"openswoole", "swoole"}},
		{"lsphp", "openlitespeed", []string{"apcu", "imagick", "ioncube", "memcached"}, nil},
		{"frankenphp", "frankenphp", []string{"imagick", "memcached", "xdebug"}, nil},
	} {
		// published è il nome nel repository: quelli per RHEL dicono da dove arriva
		published := func(name string) string {
			if other := map[string]string{"xdebug": "pecl-xdebug3", "openswoole": "pecl-openswoole26", "swoole": "pecl-swoole6", "ioncube": "ioncube"}[name]; onRHEL() && item.app != "frankenphp" {
				if other != "" {
					return other
				}
				return "pecl-" + name
			}
			return name
		}
		wanted := func(names ...string) (out []string) {
			for _, name := range names {
				out = append(out, published(name))
			}
			return out
		}
		t.Run(item.app, func(t *testing.T) {
			target := func(extra object) object {
				extra["app"], extra["series"] = item.app, series
				return extra
			}
			if _, err := os.Stat("/nyra/server/" + item.app + "/" + series + "/current"); err == nil {
				t.Fatalf("%s %s is already installed", item.app, series)
			}
			version := ""
			for _, entry := range f.ok(t, "viewer", "stack.versions", object{"app": item.app}).(object)["versions"].([]any) {
				if entry.(object)["series"] == series {
					version = entry.(object)["version"].(string)
				}
			}
			f.succeed(t, "stack.install", object{"app": item.app, "version": version})
			t.Cleanup(func() { f.succeed(t, "stack.remove", target(object{"deleteData": true})) })
			domain := "ext-" + item.app + ".test"
			f.ok(t, "admin", "site.create", object{"domain": domain, "kind": "php", "phpVersion": series, "engine": item.engine})
			t.Cleanup(func() { f.ok(t, "admin", "site.delete", object{"domain": domain, "deleteFiles": true}) })
			root := "/nyra/www/" + domain
			must(t, os.WriteFile(root+"/ext.php", []byte(`<?php echo "ok,", strtolower(implode(",", array_merge(get_loaded_extensions(), get_loaded_extensions(true)))), ",";
if (extension_loaded("imagick")) { $i = new Imagick(); $i->newImage(20, 10, "red"); $i->setImageFormat("webp"); echo "webp=", strlen($i->getImageBlob()) > 20 ? "si" : "no"; }`), 0o644))
			// il reload di nginx è graduale, e un avvio può richiedere un attimo
			page := func(t *testing.T) (out string) {
				t.Helper()
				for range 50 {
					out = shell(t, "curl -s -m 20 -H 'Host: "+domain+"' http://127.0.0.1/ext.php")
					if strings.HasPrefix(out, "ok,") {
						return out
					}
					time.Sleep(100 * time.Millisecond)
				}
				t.Fatalf("the site does not answer: %s", out)
				return ""
			}
			loaded := func(t *testing.T, want ...string) {
				t.Helper()
				got := page(t)
				for _, name := range item.first {
					// ionCube si presenta come "ionCube Loader"
					if has := strings.Contains(got, ","+name); has != slices.Contains(want, name) {
						t.Errorf("%s loaded: %v, want %v\n%s", name, has, want, got)
					}
				}
				if slices.Contains(want, "imagick") && !strings.Contains(got, "webp=si") {
					t.Errorf("imagick does not work: %s", got)
				}
			}
			loaded(t)
			listed := f.ok(t, "viewer", "stack.extensions", target(object{}))
			for _, name := range item.first {
				if got := find(listed, "extensions", "name", published(name)); got == nil || got["enabled"] != false || got["description"] == "" {
					t.Errorf("%s is not offered: %v", name, got)
				}
			}
			started := time.Now()
			f.succeed(t, "stack.extensions.write", target(object{"extensions": wanted(item.first...)}))
			t.Logf("%s in %.0f s", item.first, time.Since(started).Seconds())
			loaded(t, item.first...)
			if got := find(f.ok(t, "viewer", "stack.extensions", target(object{})), "extensions", "name", published("memcached")); got == nil || got["enabled"] != true {
				t.Errorf("memcached should be enabled: %v", got)
			}

			if item.broken != nil { // torna com'era
				job := f.ok(t, "admin", "stack.extensions.write", target(object{"extensions": wanted(append(item.broken, item.first...)...)})).(object)
				got := f.waitJob(t, "stack.job", job["jobId"])
				if got["state"] != "error" || !strings.Contains(fmt.Sprint(got["error"], got["log"]), "non carica") {
					t.Errorf("the conflict should be reported: %v\n%s", got["error"], got["log"])
				}
				loaded(t, item.first...)
				if got := f.stack(t, item.app+"@"+series); len(got["extensions"].([]any)) != len(item.first) {
					t.Errorf("the choice should not change: %v", got)
				}
			}
			f.succeed(t, "stack.extensions.write", target(object{"extensions": wanted("imagick")}))
			loaded(t, "imagick")
			// restano solo il programma e il collegamento
			if got := shell(t, "ls -A /nyra/server/"+item.app+"/"+series+" | wc -l"); got != "2" {
				t.Errorf("leftovers: %s", shell(t, "ls -A /nyra/server/"+item.app+"/"+series))
			}
		})
	}
}
