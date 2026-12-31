package contract

import "testing"

func TestCronAndStatsRequests(t *testing.T) {
	t.Parallel()
	f := filesystem{start(t, "NYRA_PKG_SIMULATE=1", "NYRA_SITES_ROOT="+t.TempDir()), "\x00"}
	job := func(more object) object {
		out := object{"domain": "x.test", "name": "Pulizia", "schedule": "*/5 * * * *", "command": "php cron.php", "enabled": true}
		for key, value := range more {
			out[key] = value
		}
		return out
	}
	one := object{"domain": "x.test", "id": "abcd2345"}
	f.fails(t, "viewer", "site.cron.list", object{"domain": "x.test"}, "sito non trovato")
	f.fails(t, "admin", "site.cron.save", job(nil), "sito non trovato")
	f.fails(t, "admin", "site.cron.save", job(object{"schedule": "61 * * * *"}), "minuto")
	f.fails(t, "operator", "site.cron.save", job(nil), "requires the admin role")
	f.fails(t, "operator", "site.cron.delete", one, "requires the admin role")
	f.fails(t, "viewer", "site.cron.logs", one, "requires the operator role")
	f.fails(t, "viewer", "site.cron.run", object{"domain": "x.test", "id": "abcd2345", "running": true}, "requires the operator role")
	for key, value := range (object{"schedule": "* * * * *\nx", "name": "a\nb", "command": "a\x00", "id": "../../x"}) {
		f.fails(t, "admin", "site.cron.save", job(object{key: value}), "invalid request")
	}
	if got := f.ok(t, "viewer", "site.stats.usage", object{}).(object); len(got["sites"].([]any)) != 0 {
		t.Errorf("unexpected usage: %v", got)
	}
	f.fails(t, "viewer", "site.cache.stats", object{"domain": "x.test", "range": "24h"}, "sito non trovato")
	f.fails(t, "viewer", "site.stats.live", object{"domain": "x.test"}, "sito non trovato")
	f.fails(t, "viewer", "site.stats.history", object{"domain": "x.test", "range": "24h"}, "sito non trovato")
	f.fails(t, "viewer", "site.stats.history", object{"domain": "x.test", "range": "1y"}, "invalid request")
}
