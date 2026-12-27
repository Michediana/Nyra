package contract

import (
	"testing"
)

// Senza l'nginx di Nyra i siti non hanno un utente: Git si rifiuta e lo dice.
func TestGitRequests(t *testing.T) {
	t.Parallel()
	f := filesystem{start(t, "NYRA_PKG_SIMULATE=1", "NYRA_SITES_ROOT="+t.TempDir()), "\x00"}
	got := f.ok(t, "viewer", "site.git.get", object{}).(object)
	if got["supported"] != false || got["message"] == nil || got["installable"] != false {
		t.Errorf("unexpected result: %v", got)
	}
	const id = "ABCDEFGHIJKL"
	f.fails(t, "viewer", "site.git.get", object{"domain": "x.test"}, "sito non trovato")
	f.fails(t, "viewer", "site.git.webhook", object{"token": id, "event": "push", "provider": "x", "refs": []string{}}, "webhook non trovato")
	f.fails(t, "viewer", "site.git.deployment", object{"jobId": id}, "deploy non trovato")
	f.fails(t, "admin", "site.git.key.create", object{}, "solo su Linux")
	f.fails(t, "viewer", "site.git.deploy", object{"domain": "x.test", "id": id}, "requires the operator role")
	f.fails(t, "operator", "site.git.save", object{"domain": "x.test", "branch": "main"}, "requires the admin role")

	for name, url := range map[string]string{
		"option": "--upload-pack=id", "local": "/etc", "file": "file:///etc", "ext": "ext::sh -c id",
		"password": "https://u:p@git.test/x", "option as host": "ssh://-oProxyCommand=id/x", "scp option": "a@-oProxyCommand=id:x", "space": "https://git.test/a b",
	} {
		got := f.call(t, "admin", "site.git.refs", object{"url": url})
		if message, _ := got["error"].(string); got["id"] != "unknown" {
			t.Errorf("%s: the address should be invalid: %v", name, message)
		}
	}
	for name, change := range map[string]object{
		"branch option": {"branch": "--force"}, "branch space": {"branch": "a b"}, "path up": {"path": "../x"}, "absolute path": {"path": "/etc"},
		"ignored magic": {"ignoredPaths": []string{":(top)x"}}, "mode": {"mode": "x"}, "id": {"id": "../../x"},
	} {
		payload := object{"domain": "x.test", "url": "https://git.test/x", "branch": "main"}
		for key, value := range change {
			payload[key] = value
		}
		if got := f.call(t, "admin", "site.git.save", payload); got["id"] != "unknown" {
			t.Errorf("%s should be invalid: %v", name, got)
		}
	}
}
