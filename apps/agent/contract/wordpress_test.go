package contract

import "testing"

func TestWordPressRequests(t *testing.T) {
	t.Parallel()
	f := filesystem{start(t, "NYRA_PKG_SIMULATE=1", "NYRA_SITES_ROOT="+t.TempDir()), "\x00"}
	site := func(more object) object {
		out := object{"domain": "x.test"}
		for key, value := range more {
			out[key] = value
		}
		return out
	}
	install := object{"instanceId": "mysql@8.4", "title": "Prova", "username": "capo", "password": "una password", "email": "a@x.test"}
	admin := map[string]object{
		"site.wordpress.install": install, "site.wordpress.run": {"command": "option list"}, "site.wordpress.login": nil,
		"site.wordpress.extension": {"kind": "plugin", "action": "install", "slugs": []any{"akismet"}},
		"site.wordpress.security":  {"apply": []any{"keys"}}, "site.wordpress.protect": {"username": nil},
		"site.wordpress.copy": {"target": "y.test", "create": true}, "site.wordpress.move": {"url": "https://x.test"},
		"site.wordpress.settings": {"cron": true}, "site.wordpress.password": {"user": 1, "password": "una password"}, "site.wordpress.logs": nil,
	}
	for operation, payload := range admin {
		f.fails(t, "operator", operation, site(payload), "requires the admin role")
		f.fails(t, "admin", operation, site(payload), "sito non trovato")
	}
	for operation, payload := range map[string]object{"site.wordpress.update": {"core": "minor"}, "site.wordpress.maintenance": {"enabled": true},
		"site.wordpress.point": {"action": "create"}, "site.wordpress.verify": nil} {
		f.fails(t, "viewer", operation, site(payload), "requires the operator role")
		f.fails(t, "operator", operation, site(payload), "sito non trovato")
	}
	f.fails(t, "viewer", "site.wordpress.get", site(nil), "sito non trovato")
	if list := f.ok(t, "viewer", "site.wordpress.list", object{}).(object)["sites"].([]any); len(list) != 0 {
		t.Fatalf("unexpected sites: %v", list)
	}

	invalid := func(operation string, payload object) {
		t.Helper()
		f.fails(t, "admin", operation, site(payload), "invalid request")
	}
	invalid("site.wordpress.run", object{"command": "option list\nid"})
	invalid("site.wordpress.update", object{"plugins": []any{"../x"}})
	invalid("site.wordpress.update", object{"plugins": []any{"--all"}})
	invalid("site.wordpress.extension", object{"kind": "plugin", "action": "install", "slugs": []any{"https://evil.test/x.zip"}})
	invalid("site.wordpress.security", object{"apply": []any{"other"}})
	invalid("site.wordpress.protect", object{"username": "a:b", "password": "una password"})
	invalid("site.wordpress.move", object{"url": "https://x.test/'"})
	invalid("site.wordpress.point", object{"action": "restore", "id": "../x"})
	for key, value := range (object{"username": "--path=/", "password": "a\nb234567", "locale": "it;id", "title": "a\nb", "instanceId": "redis"}) {
		changed := object{}
		for name, current := range install {
			changed[name] = current
		}
		changed[key] = value
		invalid("site.wordpress.install", changed)
	}
}
