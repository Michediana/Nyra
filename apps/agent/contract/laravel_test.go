package contract

import "testing"

func TestLaravelRequests(t *testing.T) {
	t.Parallel()
	f := filesystem{start(t, "NYRA_PKG_SIMULATE=1", "NYRA_SITES_ROOT="+t.TempDir()), "\x00"}
	site := func(more object) object {
		out := object{"domain": "x.test"}
		for key, value := range more {
			out[key] = value
		}
		return out
	}
	queue := object{"enabled": true, "mode": "demand", "queues": "", "tries": 1, "timeout": 60, "memoryMb": 128, "maxJobs": nil, "maxTime": nil}
	f.fails(t, "viewer", "site.laravel.get", site(nil), "sito non trovato")
	f.fails(t, "admin", "site.laravel.run", site(object{"task": "artisan", "command": "about"}), "sito non trovato")
	f.fails(t, "admin", "site.laravel.write", site(object{"scheduler": true, "queue": queue}), "sito non trovato")
	f.fails(t, "admin", "site.laravel.job", object{"jobId": "ABCDEFGHIJKLMNOPQRSTUVWXYZ"}, "")
	for operation, payload := range map[string]object{
		"site.laravel.run": {"task": "artisan", "command": "about"}, "site.laravel.env.read": nil, "site.laravel.commands": nil,
		"site.laravel.write": {"scheduler": true, "queue": queue},
	} {
		f.fails(t, "operator", operation, site(payload), "requires the admin role")
	}
	f.fails(t, "viewer", "site.laravel.maintenance", site(object{"enabled": true}), "requires the operator role")
	f.fails(t, "viewer", "site.laravel.failed", site(nil), "requires the operator role")

	invalid := func(operation string, payload object) {
		t.Helper()
		f.fails(t, "admin", operation, site(payload), "invalid request")
	}
	invalid("site.laravel.run", object{"task": "artisan", "command": "about\nid"})
	invalid("site.laravel.logs", object{"source": "app", "file": "../../.env"})
	invalid("site.laravel.logs", object{"source": "app", "file": ".env"})
	invalid("site.laravel.failed.run", object{"action": "retry", "ids": []any{"1; id"}})
	for key, value := range (object{"queues": "a b", "mode": "x", "memoryMb": 1, "maxJobs": 0}) {
		changed := object{}
		for name, current := range queue {
			changed[name] = current
		}
		changed[key] = value
		invalid("site.laravel.write", object{"scheduler": true, "queue": changed})
	}
}
