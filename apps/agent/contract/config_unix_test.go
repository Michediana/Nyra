//go:build !windows

package contract

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSiteFileBackups(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	w := startSites(t, "NYRA_PKG_SIMULATE=1", "NYRA_HOME="+home)
	w.ok(t, "admin", "site.create", object{"domain": "a.test", "kind": "static"})
	w.ok(t, "admin", "site.create", object{"domain": "b.test", "kind": "static"})
	page := filepath.Join(w.root, "www/a.test/index.html")
	must(t, os.WriteFile(page, []byte("uno"), 0o644))
	secret := filepath.Join(w.root, "fuori.txt")
	must(t, os.WriteFile(secret, []byte("SECRET"), 0o600))
	must(t, os.Symlink(secret, filepath.Join(w.root, "www/a.test/link")))

	const id = "files@a.test"
	w.fails(t, "viewer", "db.backup.create", object{"instanceId": id}, "requires the operator role")
	w.fails(t, "operator", "db.backup.create", object{"instanceId": "files@c.test"}, "non esiste")
	w.fails(t, "operator", "db.backup.create", object{"instanceId": "files@../a"}, "invalid request")
	w.fails(t, "operator", "db.backup.create", object{"instanceId": id, "database": "x"}, "non esiste")
	w.succeed(t, "db.backup.create", object{"instanceId": id})
	backup := w.backups(t)[0].(object)
	if backup["engine"] != "files" || backup["series"] != "a.test" || backup["instanceId"] != id || backup["database"] != nil {
		t.Fatalf("unexpected backup: %v", backup)
	}
	chunk := w.ok(t, "admin", "db.backup.read", object{"id": backup["id"]}).(object)
	content, err := base64.StdEncoding.DecodeString(chunk["contentBase64"].(string))
	must(t, err)
	reader, err := gzip.NewReader(bytes.NewReader(content))
	must(t, err)
	names := []string{}
	for archive := tar.NewReader(reader); ; {
		header, err := archive.Next()
		if err != nil {
			break
		}
		names = append(names, header.Name+">"+header.Linkname)
	}
	if got := strings.Join(names, " "); got != "index.html> link>"+secret {
		t.Errorf("unexpected archive: %s", got)
	}

	must(t, os.WriteFile(page, []byte("due"), 0o644))
	restore := object{"id": backup["id"], "instanceId": id}
	w.fails(t, "operator", "db.backup.restore", restore, "requires the admin role")
	w.fails(t, "admin", "db.backup.restore", object{"id": backup["id"], "instanceId": "mariadb@10.11"}, "altro tipo")
	w.succeed(t, "db.backup.restore", restore)
	w.content(t, "www/a.test/index.html", "uno")
	saved := find(object{"b": w.backups(t)}, "b", "origin", "restore")
	time.Sleep(1100 * time.Millisecond) // il nome di un backup arriva ai secondi
	w.succeed(t, "db.backup.restore", object{"id": saved["id"], "instanceId": "files@b.test"})
	w.content(t, "www/b.test/index.html", "due")
	w.content(t, "www/a.test/index.html", "uno")

	w.ok(t, "admin", "db.backup.schedule", object{"instanceId": id, "enabled": true, "hour": 3, "keep": 2})
	// i backup restano anche senza il sito, e servono quando torna
	w.ok(t, "admin", "site.delete", object{"domain": "a.test", "deleteFiles": true})
	w.fails(t, "admin", "db.backup.restore", restore, "non esiste")
	w.ok(t, "admin", "site.create", object{"domain": "a.test", "kind": "static"})
	time.Sleep(1100 * time.Millisecond)
	w.succeed(t, "db.backup.restore", restore)
	w.content(t, "www/a.test/index.html", "uno")
}

func TestSiteConfig(t *testing.T) {
	t.Parallel()
	w := startSites(t)
	w.ok(t, "admin", "site.create", object{"domain": "a.test", "kind": "static"})
	read := func() object {
		return w.ok(t, "admin", "site.config.read", object{"domain": "a.test"}).(object)
	}
	set := func(content string) object { return object{"domain": "a.test", "name": "nginx", "content": content} }
	plain := read()["generated"].(string)
	if got := read(); got["nginx"] != "" || got["php"] != nil || !strings.Contains(plain, "listen 80;") {
		t.Fatalf("unexpected config: %v", got)
	}
	w.fails(t, "operator", "site.config.read", object{"domain": "a.test"}, "requires the admin role")
	w.fails(t, "operator", "site.config.write", set("x"), "requires the admin role")
	w.fails(t, "admin", "site.config.write", object{"domain": "a.test", "name": "../x", "content": ""}, "invalid request")
	w.fails(t, "admin", "site.config.write", object{"domain": "a.test", "name": "php", "content": "a = b"}, "non ha una configurazione di PHP")
	w.fails(t, "admin", "site.config.write", object{"domain": "c.test", "name": "nginx", "content": ""}, "sito non trovato")

	w.warning(t, "site.config.write", set("client_max_body_size 64m;\r\nexpires 1h;"), "")
	include := "    include " + w.root + "/sites/a.test/custom.conf;\n"
	if got := read(); got["nginx"] != "client_max_body_size 64m;\nexpires 1h;\n" || strings.Count(got["generated"].(string), include) != 1 {
		t.Errorf("unexpected config: %v", got)
	}
	// i salvataggi dal pannello non le toccano
	w.ok(t, "admin", "site.update", object{"domain": "a.test", "kind": "static", "aliases": []any{"www.a.test"}})
	if got := read(); !strings.Contains(got["generated"].(string), include) || !strings.Contains(got["generated"].(string), "www.a.test") {
		t.Errorf("the directives should survive an update: %v", got)
	}
	w.flag(t, "broken", true)
	w.fails(t, "admin", "site.config.write", set("sbagliata"), "bad config")
	w.flag(t, "broken", false)
	if got := read()["nginx"]; got != "client_max_body_size 64m;\nexpires 1h;\n" {
		t.Errorf("the previous directives should be back: %v", got)
	}
	w.ok(t, "admin", "site.toggle", object{"domain": "a.test", "enabled": false})
	w.warning(t, "site.config.write", set("  \n"), "sospeso")
	if got := read(); got["nginx"] != "" || strings.Contains(got["generated"].(string), "include") {
		t.Errorf("the directives should be gone: %v", got)
	}
	w.missing(t, "sites/a.test/custom.conf")
}

func TestSitePHPNeedsManagedNginx(t *testing.T) {
	t.Parallel()
	w := startSites(t)
	w.ok(t, "admin", "site.create", object{"domain": "a.test", "kind": "static"})
	if got := w.ok(t, "viewer", "site.php.read", object{"domain": "a.test"}).(object); got["supported"] != false {
		t.Errorf("unexpected settings: %v", got)
	}
	set := func(settings object) object { return object{"domain": "a.test", "settings": settings} }
	w.fails(t, "admin", "site.php.write", set(object{"memoryMb": 256}), "non ha una configurazione di PHP")
	w.fails(t, "operator", "site.php.write", set(object{}), "requires the admin role")
	w.fails(t, "admin", "site.php.write", set(object{"memoryMb": "256M\nuser = root"}), "invalid request")
	w.fails(t, "admin", "site.php.write", set(object{"uploadMb": 5000}), "invalid request")
	w.fails(t, "admin", "site.php.read", object{"domain": "c.test"}, "sito non trovato")
}

// Le regole le prova TestWAFNginx con un nginx vero: qui si guarda come si salvano.
func TestSiteWAF(t *testing.T) {
	t.Parallel()
	w := startSites(t)
	w.ok(t, "admin", "site.create", object{"domain": "a.test", "kind": "proxy", "proxyPort": 3000})
	read := func() (settings object, events []any) {
		t.Helper()
		got := w.ok(t, "viewer", "site.waf.read", object{"domain": "a.test"}).(object)
		return got["settings"].(object), got["events"].([]any)
	}
	generated := func() string {
		t.Helper()
		return w.ok(t, "admin", "site.config.read", object{"domain": "a.test"}).(object)["generated"].(string)
	}
	set := func(extra object) object {
		settings := object{"mode": "block", "rules": []string{"files", "sqli"}, "requestsPerSecond": 20, "loginsPerMinute": nil,
			"allow": []string{}, "block": []string{}, "exceptions": []any{}, "cloudflare": false}
		for key, value := range extra {
			settings[key] = value
		}
		return object{"domain": "a.test", "settings": settings}
	}
	before := generated()
	if settings, events := read(); settings["mode"] != "off" || len(settings["rules"].([]any)) != 6 || len(events) != 0 {
		t.Errorf("unexpected defaults: %v %v", settings, events)
	}

	w.ok(t, "admin", "site.waf.write", set(object{"block": []string{"203.0.113.9/24", "203.0.113.0/24"},
		"exceptions": []any{object{"path": "/a.b", "rule": nil}, object{"path": "/c", "rule": "rate"}}}))
	settings, _ := read()
	if got := toJSON([]any{settings["block"], settings["exceptions"]}); got != toJSON([]any{[]string{"203.0.113.0/24"},
		[]any{object{"path": "/a.b", "rule": ""}, object{"path": "/c", "rule": "rate"}}}) {
		t.Errorf("unexpected settings: %s", got)
	}
	conf := generated()
	if strings.Count(conf, "limit_req zone=") != 1 || strings.Contains(conf, "set_real_ip_from") || !strings.Contains(conf, "203.0.113.0/24 block;") || !strings.Contains(conf, `"~^/a\\.b\\|" "";`) {
		t.Errorf("unexpected configuration:\n%s", conf)
	}

	for _, item := range []struct {
		want  string
		extra object
	}{
		{"invalid request", object{"mode": "on"}},
		{"invalid request", object{"rules": []string{"altro"}}},
		{"invalid request", object{"exceptions": []any{object{"path": "/a\" 1; } server {", "rule": nil}}}},
		{"invalid request", object{"exceptions": []any{object{"path": "senza-barra", "rule": nil}}}},
		{"invalid request", object{"exceptions": []any{object{"path": "/a*b", "rule": nil}}}},
		{"invalid request", object{"allow": []string{"1.2.3.4; }"}}},
		{"invalid request", object{"requestsPerSecond": 0}},
		{"non è un indirizzo", object{"allow": []string{"300.1.1.1"}}},
		{"sia tra gli indirizzi", object{"allow": []string{"1.2.3.4"}, "block": []string{"1.2.3.4"}}},
		{"nessuno raggiungerebbe", object{"cloudflare": true, "block": []string{"104.16.0.0/13"}}},
	} {
		w.fails(t, "admin", "site.waf.write", set(item.extra), item.want)
	}
	w.fails(t, "operator", "site.waf.write", set(nil), "requires the admin role")
	w.fails(t, "admin", "site.waf.read", object{"domain": "c.test"}, "sito non trovato")
	w.flag(t, "broken", true)
	w.fails(t, "admin", "site.waf.write", set(object{"cloudflare": true}), "bad config")
	w.flag(t, "broken", false)
	if generated() != conf {
		t.Error("the previous configuration should be back")
	}

	// salvare il sito non lo perde, e site.list non lo mostra
	w.ok(t, "admin", "site.update", object{"domain": "a.test", "kind": "proxy", "proxyPort": 3000})
	if generated() != conf || w.site(t, "a.test")["waf"] != nil {
		t.Error("the settings should survive an update")
	}

	log := filepath.Join(w.root, "sites/a.test/logs/waf.log")
	line := `{"time":"2026-12-28T10:00:00+00:00","ip":"1.2.3.4","rule":"%s","deny":"%s","limit":"%s","method":"GET","uri":"/x","path":"/x","agent":"a\"b"}` + "\n"
	must(t, os.WriteFile(log, []byte("tagliata\"}\n"+fmt.Sprintf(line, "sqli", "1", "")+fmt.Sprintf(line, "sqli", "0", "PASSED")+
		fmt.Sprintf(line, "", "0", "REJECTED")+fmt.Sprintf(line, "", "0", "REJECTED_DRY_RUN")), 0o644))
	_, events := read()
	got := []string{}
	for _, event := range events {
		got = append(got, fmt.Sprintf("%v:%v", event.(object)["rule"], event.(object)["blocked"]))
	}
	if strings.Join(got, " ") != "rate:false rate:true sqli:false sqli:true" {
		t.Errorf("unexpected events: %v", got)
	}

	w.ok(t, "admin", "site.waf.write", set(object{"mode": "off"}))
	if generated() != before {
		t.Errorf("turning it off should leave nothing:\n%s", generated())
	}
	if settings, _ := read(); len(settings["rules"].([]any)) != 2 {
		t.Errorf("turning it off should keep the settings: %v", settings)
	}
}

// I file di un sito vanno fuori dal server e ne tornano come i database.
func TestSiteFilesOffsite(t *testing.T) {
	t.Parallel()
	home, s3 := t.TempDir(), startS3(t)
	w := startSites(t, "NYRA_PKG_SIMULATE=1", "NYRA_HOME="+home)
	w.ok(t, "admin", "site.create", object{"domain": "a.test", "kind": "static"})
	page := filepath.Join(w.root, "www/a.test/index.html")
	must(t, os.WriteFile(page, []byte("uno"), 0o644))
	w.succeed(t, "db.backup.create", object{"instanceId": "files@a.test"})
	w.copied(t, w.ok(t, "admin", "db.backup.remote.set", object{"kind": "s3", "folder": "server1", "keep": 2, "endpoint": s3.url,
		"region": "eu-1", "bucket": "secchio", "accessKey": "chiave", "secretKey": "segreto-s3"}))
	id := w.backups(t)[0].(object)["id"].(string)
	if got := s3.names(); got != "server1/files/a.test/"+filepath.Base(id) {
		t.Fatalf("unexpected copies: %s", got)
	}
	w.ok(t, "admin", "db.backup.delete", object{"id": id})
	if got := w.backups(t)[0].(object); got["local"] != false || got["remote"] != true || got["engine"] != "files" {
		t.Fatalf("it should be only outside: %v", got)
	}
	must(t, os.WriteFile(page, []byte("due"), 0o644))
	w.succeed(t, "db.backup.restore", object{"id": id, "instanceId": "files@a.test"})
	w.content(t, "www/a.test/index.html", "uno")
}
