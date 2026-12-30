package stack

import (
	"strconv"
	"strings"
	"testing"
)

// Ogni impostazione deve potersi cambiare nella configurazione iniziale di
// Nyra, in un file vuoto dove ha senso, e due volte di seguito.
func TestSettingsInInitialConfig(t *testing.T) {
	for _, app := range recipes {
		file := appSettings[app.ID]
		if file == nil {
			if app.ID != "node" {
				t.Errorf("%s has no settings", app.ID)
			}
			continue
		}
		p := place(app, "8.4", 1234)
		content := "[PHP]\nmemory_limit = 128M\n;date.timezone =\n[opcache]\n;opcache.enable=1\n" + phpIniDefaults
		if app.Category != "php" {
			files, err := app.config(p)
			if err != nil {
				t.Fatal(err)
			}
			content = files[file.name]
		}
		found := file.syntax.scan(content)
		for _, s := range file.list {
			if value, raw := file.read(&s, found, p.series); value == nil {
				t.Errorf("%s: cannot read %s: %v", app.ID, s.Directive, *raw)
			}
			if value, ok := s.parse(s.Default); !ok && s.Kind != "size" {
				t.Errorf("%s: wrong default for %s: %q", app.ID, s.Directive, value)
			}
			values := []string{strconv.Itoa(max(300, s.Min)), strconv.Itoa(max(301, s.Min+1))}
			switch s.Kind {
			case "size", "number":
				if s.Key == "opcacheStrings" { // stanno nella memoria di OPcache
					values = []string{"32", "64"}
				} else if s.Max < 301 {
					values = []string{strconv.Itoa(s.Max - 1), strconv.Itoa(s.Max)}
				}
			case "switch":
				values = []string{"on", "off", "on"}
			case "choice":
				values = []string{s.Options[0].Value, s.Options[1].Value}
			case "functions":
				values = []string{"exec, system,,exec", "", "passthru"}
			case "timezone":
				values = []string{"Europe/Rome", "UTC"}
			}
			changed, lines := content, 0
			for _, value := range values {
				next, err := file.change(changed, p.series, map[string]string{s.Key: value})
				if err != nil {
					t.Errorf("%s: %s = %s: %v", app.ID, s.Directive, value, err)
					break
				}
				if count := strings.Count(next, "\n"); lines != 0 && count != lines {
					t.Errorf("%s: %s was added twice:\n%s", app.ID, s.Directive, next)
				} else {
					lines = count
				}
				changed = next
			}
			// il resto non cambia
			for line := range strings.Lines(content) {
				if !strings.Contains(changed, line) && !strings.Contains(strings.ReplaceAll(line, "-", "_"), strings.ReplaceAll(s.Directive, "-", "_")) && (s.along == "" || !strings.Contains(line, s.along)) &&
					!strings.Contains(s.Directive, strings.TrimSpace(strings.SplitN(line, ":", 2)[0])) {
					t.Errorf("%s: changing %s lost %q", app.ID, s.Directive, line)
				}
			}
		}
	}
}

func TestSettingsSyntax(t *testing.T) {
	for _, test := range []struct{ app, key, value, before, read, after string }{
		{"mysql", "cache", "256", "[client]\nx=1\n[mysqld]\ninnodb-buffer-pool-size = 1G # nota\n", "1024",
			"[client]\nx=1\n[mysqld]\ninnodb-buffer-pool-size = 256M # nota\n"},
		{"mysql", "performance", "on", "[mysqld]\nskip-performance-schema\n[client]\n", "off", "[mysqld]\nperformance_schema = ON\n[client]\n"},
		{"mysql", "connections", "50", "[mysqld]\na=1\n\n[client]\nmax_connections=9\n", "151", "[mysqld]\na=1\nmax_connections = 50\n\n[client]\nmax_connections=9\n"},
		// vale l'ultima, anche in una sezione della sola serie
		{"mariadb", "connections", "50", "[mariadbd]\nmax_connections=10\n[mariadb-11.4]\nmax_connections=20\n", "20",
			"[mariadbd]\nmax_connections=10\n[mariadb-11.4]\nmax_connections=50\n"},
		{"mariadb", "connections", "50", "", "151", "\n[mariadbd]\nmax_connections = 50\n"},
		{"php", "memory", "256", "memory_limit=\"64M\" ; nota\n[HOST=a.it]\nmemory_limit = 1G\n", "64", "memory_limit=256M ; nota\n[HOST=a.it]\nmemory_limit = 1G\n"},
		{"php", "memory", "256", "[HOST=a.it]\nmemory_limit = 1G", "128", "[HOST=a.it]\nmemory_limit = 1G\n[PHP]\nmemory_limit = 256M\n"},
		{"php", "upload", "64", "upload_max_filesize = 100M\npost_max_size = 8M\n", "8", "upload_max_filesize = 64M\npost_max_size = 72M\n"},
		{"php", "upload", "64", "upload_max_filesize = 100M\npost_max_size = 0\n", "100", "upload_max_filesize = 64M\npost_max_size = 72M\n"},
		{"php", "disabled", "exec, system", "disable_functions = \"popen, exec\" ; nota\n", "popen,exec", "disable_functions = exec,system ; nota\n"},
		{"php", "disabled", "exec", "disable_functions =\n", "", "disable_functions =exec\n"},
		{"php", "cookieSameSite", "-", "session.cookie_samesite = Lax\n", "Lax", "session.cookie_samesite = \"\"\n"},
		{"php", "cookieSameSite", "Strict", "session.cookie_samesite =\n", "-", "session.cookie_samesite =Strict\n"},
		{"php", "reporting", "E_ALL", "error_reporting = E_ALL & ~E_DEPRECATED\n", "E_ALL & ~E_DEPRECATED", "error_reporting = E_ALL\n"},
		{"postgresql", "cache", "256", "shared_buffers = 16384 # otto kB l'uno\n", "128", "shared_buffers = 256MB # otto kB l'uno\n"},
		{"postgresql", "work", "8", "WORK_MEM '64kB'\n", "0.063", "WORK_MEM 8MB\n"},
		{"redis", "cache", "128", "MaxMemory 1gb\n", "1024", "MaxMemory 128mb\n"},
		{"redis", "cache", "0", "maxmemory 1gb\n", "1024", "maxmemory 0\n"},
		{"mongodb", "cache", "512", "storage:\n  dbPath: /x\n  wiredTiger:\n    engineConfig:\n      cacheSizeGB: 0.25 # poca\n", "256",
			"storage:\n  dbPath: /x\n  wiredTiger:\n    engineConfig:\n      cacheSizeGB: 0.5 # poca\n"},
		{"mongodb", "cache", "512", "storage.wiredTiger.engineConfig.cacheSizeGB: 1\n", "1024", "storage.wiredTiger.engineConfig.cacheSizeGB: 0.5\n"},
		{"mongodb", "slow", "200", "net:\n    port: 1\n", "100", "net:\n    port: 1\noperationProfiling:\n  slowOpThresholdMs: 200\n"},
		{"mongodb", "connections", "200", "net:\n    port: 1\n", "51200", "net:\n    maxIncomingConnections: 200\n    port: 1\n"},
		{"nginx", "connections", "2048", "events { worker_connections 512; }\nhttp {\n}\n", "512", "events { worker_connections 2048; }\nhttp {\n}\n"},
		// non quella di un sito, né un commento
		{"nginx", "upload", "64", "http {\n    # client_max_body_size 9m;\n    log_format a '{;$x}';\n    server {\n        client_max_body_size 5m;\n    }\n}\n", "1",
			"http {\n    client_max_body_size 64m;\n    # client_max_body_size 9m;\n    log_format a '{;$x}';\n    server {\n        client_max_body_size 5m;\n    }\n}\n"},
		{"apache", "requests", "100", "<IfModule x>\nMaxRequestWorkers 9\n</IfModule>\nmaxrequestworkers 20\n", "20", "<IfModule x>\nMaxRequestWorkers 9\n</IfModule>\nmaxrequestworkers 100\n"},
		{"apache", "recycle", "0", "MaxConnectionsPerChild 500\n", "500", "MaxConnectionsPerChild 0\n"},
		{"openlitespeed", "timeout", "90", "tuning {\n  maxConnections 5\n}\n", "30", "tuning {\n  connTimeout 90\n  maxConnections 5\n}\n"},
		{"openlitespeed", "workers", "2", "httpdWorkers 4\n", "4", "httpdWorkers 2\n"},
		// il livello del server, non quello di un sito
		{"openlitespeed", "log", "ERROR", "errorlog /a/b.log {\n  logLevel WARN\n}\nvirtualhost x {\n  errorlog /c {\n    logLevel NOTICE\n  }\n}\n", "WARN",
			"errorlog /a/b.log {\n  logLevel ERROR\n}\nvirtualhost x {\n  errorlog /c {\n    logLevel NOTICE\n  }\n}\n"},
	} {
		file := appSettings[test.app]
		var s *setting
		for i := range file.list {
			if file.list[i].Key == test.key {
				s = &file.list[i]
			}
		}
		if value, raw := file.read(s, file.syntax.scan(test.before), "11.4"); value == nil || *value != test.read {
			t.Errorf("%s %s in %q: want %s, got %v (%v)", test.app, test.key, test.before, test.read, value, raw)
		}
		if got, err := file.change(test.before, "11.4", map[string]string{test.key: test.value}); err != nil || got != test.after {
			t.Errorf("%s %s: %v\nwant %q\ngot  %q", test.app, test.key, err, test.after, got)
		}
	}
}

func TestSettingsRefused(t *testing.T) {
	for _, test := range []struct{ app, content, key, value string }{
		{"php", "", "memory", "8"}, {"php", "", "memory", "1\nextension=x"}, {"php", "", "memory", "0"},
		{"php", "", "timezone", "UTC\nx=1"}, {"php", "", "errors", "boh"}, {"php", "", "inventata", "1"},
		{"php", "", "disabled", "exec\nextension=x"}, {"php", "", "disabled", "exec;system"},
		{"php", "", "opcacheStrings", "100"}, {"php", "opcache.memory_consumption=64\n", "opcacheFiles", "1000000"}, {"php", "opcache.interned_strings_buffer=32\n", "opcache", "32"}, // PHP non partirebbe
		{"redis", "", "policy", "noeviction\nrequirepass x"},
		{"nginx", "events {}\n", "gzip", "on"},           // manca http
		{"mongodb", "storage: {}\n", "cache", "512"},     // il modulo non sa scriverci dentro
		{"mongodb", "storage:\t\n", "connections", "-5"}, // negativo
	} {
		if got, err := appSettings[test.app].change(test.content, "8.4", map[string]string{test.key: test.value}); err == nil {
			t.Errorf("%s %s=%q should be refused, got %q", test.app, test.key, test.value, got)
		}
	}
	for _, raw := range []string{"-1", "${LIMITE}", "tanta"} {
		if value, ok := phpSettings[0].parse(raw); ok {
			t.Errorf("%q should not be shown as %q", raw, value)
		}
	}
}

func TestOwnMemory(t *testing.T) {
	if got := ownMemory("anon 100\nfile 5000\nkernel 9\nshmem 20\npagetables 3\nslab_reclaimable 7\nslab_unreclaimable 1\n"); got != 124 {
		t.Errorf("got %d", got)
	}
}
