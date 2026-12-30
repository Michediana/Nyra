package contract

import (
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// TestSettingsReal cambia insieme tutte le impostazioni di app vere, chiede al
// programma quali valori usa e poi rimette il file di prima.
// NYRA_TEST_SETTINGS=mysql,redis, come root dove c'è systemd: le app che mancano
// le installa e le lascia.
func TestSettingsReal(t *testing.T) {
	if os.Getenv("NYRA_TEST_SETTINGS") == "" {
		t.Skip("set NYRA_TEST_SETTINGS=mysql,redis as root")
	}
	f := filesystem{start(t), "\x00"}
	sql := map[string]string{"cache": "256", "temporary": "20", "performance": "on", "connections": "77", "idle": "600", "packet": "32", "durability": "2"}
	const sqlQuery = ` -NB -e "select @@innodb_buffer_pool_size>>20, @@tmp_table_size>>20, @@max_heap_table_size>>20, @@performance_schema, @@max_connections, @@global.wait_timeout, @@max_allowed_packet>>20, @@innodb_flush_log_at_trx_commit"`
	const sqlWant = "256 20 20 1 77 600 32 2"
	php := map[string]string{"memory": "300", "opcache": "96", "execution": "45", "upload": "64", "inputVars": "3000", "session": "3000", "timezone": "Europe/Rome", "errors": "on"}
	const phpWant = "300M 96 64M 72M 3000 3000 Europe/Rome 1"
	// manca max_execution_time: dalla riga di comando PHP lo mette sempre a 0
	const phpQuery = ` -r 'foreach (["memory_limit","opcache.memory_consumption","upload_max_filesize","post_max_size","max_input_vars","session.gc_maxlifetime","date.timezone","display_errors"] as $k) echo get_cfg_var($k), " ";' 2>/dev/null`
	cases := map[string]struct {
		file   string
		values map[string]string
		query  string // con HOME per la cartella del programma, SERIES e PORT
		want   string
	}{
		"mysql":      {"my.cnf", sql, "HOME/usr/bin/mysql --no-defaults -uroot --socket=/run/nyra-mysql-SERIES/mysql.sock" + sqlQuery, sqlWant},
		"mariadb":    {"my.cnf", sql, "HOME/usr/bin/mariadb --no-defaults -uroot --socket=/run/nyra-mariadb-SERIES/mariadb.sock" + sqlQuery, sqlWant},
		"php":        {"php.ini", php, "HOME/usr/bin/phpSERIES -c /nyra/etc/php/SERIES/php.ini" + phpQuery, phpWant},
		"lsphp":      {"php.ini", php, "HOME/usr/local/lsws/lsphp*/bin/php -c /nyra/etc/lsphp/SERIES/php.ini" + phpQuery, phpWant},
		"frankenphp": {"php.ini", php, "HOME/usr/bin/php-zts -c /nyra/etc/frankenphp/SERIES/php.ini" + phpQuery, phpWant},
		"redis": {"redis.conf", map[string]string{"cache": "64", "policy": "allkeys-lru", "connections": "500", "idle": "300"},
			`REDISCLI_AUTH=$(awk '$1=="requirepass"{print $2}' /nyra/etc/redis/SERIES/redis.conf) HOME/usr/bin/redis-cli -p PORT config get 'maxm*' | grep -A1 -x -e maxmemory -e maxmemory-policy | grep -v -e -- -e '^maxm' | sort; ` +
				`REDISCLI_AUTH=$(awk '$1=="requirepass"{print $2}' /nyra/etc/redis/SERIES/redis.conf) HOME/usr/bin/redis-cli -p PORT config get maxclients timeout | grep -v '[a-z]' | sort`,
			"67108864 allkeys-lru 300 500"},
		"postgresql": {"postgresql.conf", map[string]string{"cache": "64", "work": "8", "maintenance": "96", "planner": "2048", "connections": "60", "slow": "1000", "durability": "off"},
			`HOME/usr/bin/psql -h /run/nyra-postgresql-SERIES -p PORT -U postgres -At -c "select current_setting('shared_buffers'), current_setting('work_mem'), current_setting('maintenance_work_mem'), current_setting('effective_cache_size'), current_setting('max_connections'), current_setting('log_min_duration_statement'), current_setting('synchronous_commit')" | tr '|' ' '`,
			"64MB 8MB 96MB 2GB 60 1s off"},
		"mongodb": {"mongod.conf", map[string]string{"cache": "512", "connections": "300", "slow": "250"},
			`HOME/usr/bin/mongosh --quiet --norc --eval 'db = connect("mongodb://127.0.0.1:PORT/admin", "admin", require("fs").readFileSync("/nyra/etc/mongodb/SERIES/admin-password", "utf8").trim()); const o = db.adminCommand({getCmdLineOpts: 1}).parsed; print(db.serverStatus().wiredTiger.cache["maximum bytes configured"], o.net.maxIncomingConnections, o.operationProfiling.slowOpThresholdMs)'`,
			"536870912 300 250"},
		"nginx": {"nginx.conf", map[string]string{"upload": "64", "connections": "2048", "keepalive": "20", "workers": "2", "gzip": "off", "gzipLevel": "5", "tokens": "off"},
			"pgrep -P $(cat /run/nyra-nginx/nginx.pid) -c", "2"},
		// i processi liberi crescono un po' alla volta
		"apache": {"httpd.conf", map[string]string{"requests": "40", "ready": "6", "spare": "9", "recycle": "1000", "log": "info"},
			"sleep 6; pgrep -P $(cat /run/nyra-apache/apache.pid) -c", "6"},
		"openlitespeed": {"httpd_config.conf", map[string]string{"workers": "2", "connections": "900", "timeout": "600", "log": "ERROR"},
			"sleep 3; pgrep -cf '[l]shttpd - #'", "2"},
	}
	for app := range strings.SplitSeq(os.Getenv("NYRA_TEST_SETTINGS"), ",") {
		t.Run(app, func(t *testing.T) {
			c, ok := cases[app]
			if !ok {
				t.Fatalf("unknown app %s", app)
			}
			current := func() object {
				for _, item := range f.ok(t, "viewer", "stack.list", object{}).(object)["instances"].([]any) {
					if i := item.(object); i["app"] == app && i["installed"] == true {
						return i
					}
				}
				return nil
			}
			if current() == nil {
				for _, item := range f.ok(t, "viewer", "stack.versions", object{"app": app}).(object)["versions"].([]any) {
					if v := item.(object); v["support"] == "stable" || v["support"] == "lts" {
						f.succeed(t, "stack.install", object{"app": app, "version": v["version"]})
						break
					}
				}
			}
			instance := current()
			series := instance["series"].(string)
			target := object{"app": app, "series": series}
			before := f.config(t, app, series, c.file)
			defer func() {
				now := f.config(t, app, series, c.file)
				f.succeed(t, "stack.config.write", object{"app": app, "series": series, "name": c.file, "content": before["content"], "version": now["version"]})
			}()
			values := object{}
			for key, value := range c.values {
				values[key] = value
			}
			settings := f.ok(t, "viewer", "stack.settings", target).(object)
			if len(values) != len(settings["settings"].([]any)) {
				t.Errorf("some settings are not tested: %v", settings["settings"])
			}
			f.succeed(t, "stack.settings.write", object{"app": app, "series": series, "values": values, "version": settings["version"]})
			for _, item := range f.ok(t, "viewer", "stack.settings", target).(object)["settings"].([]any) {
				if s := item.(object); s["value"] != c.values[s["key"].(string)] || s["overridden"] != nil {
					t.Errorf("%s was not saved: %v", s["key"], s)
				}
			}
			time.Sleep(time.Second)
			home := "/nyra/server/" + app + "/" + series + "/current"
			if app == "nginx" || app == "apache" || app == "openlitespeed" {
				home = "/nyra/server/" + app + "/current"
			}
			port := strings.TrimSuffix(strings.TrimSpace(jsonText(instance["port"])), ".0")
			out, err := exec.Command("sh", "-c", strings.NewReplacer("HOME", home, "SERIES", series, "PORT", port).Replace(c.query)).CombinedOutput()
			if got := strings.Join(strings.Fields(string(out)), " "); err != nil || got != c.want {
				t.Errorf("%s uses %q, want %q (%v)", app, got, c.want, err)
			}
			if state := current()["serviceState"]; state != nil && state != "active" {
				t.Errorf("%s is %v", app, state)
			}
		})
	}
}

func jsonText(value any) string {
	text, _ := json.Marshal(value)
	return string(text)
}
