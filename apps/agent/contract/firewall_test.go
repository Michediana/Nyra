package contract

import "testing"

func TestFirewallSimulated(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	f := filesystem{start(t, "NYRA_PKG_SIMULATE=1", "NYRA_HOME="+home), ""}
	f.root = "\x00"
	with := func(extra object) object {
		extra["panelPorts"] = []int{4000}
		return extra
	}
	status := func() object {
		t.Helper()
		return f.ok(t, "viewer", "firewall.status", with(object{})).(object)
	}
	first := func() object { t.Helper(); return status()["rules"].([]any)[0].(object) }

	f.fails(t, "viewer", "firewall.status", object{}, "invalid request")
	f.fails(t, "operator", "firewall.enable", with(object{}), "requires the admin role")
	f.ok(t, "admin", "firewall.protect", with(object{}))
	if got := first(); got["reserved"] != true || got["ports"] != "4000" {
		t.Fatalf("the panel port should be reserved: %v", got)
	}
	f.fails(t, "admin", "firewall.rule.remove", with(object{"id": first()["id"]}), "riservata")
	for _, ports := range []string{"4000", "3000:5000"} {
		f.fails(t, "admin", "firewall.rule.add", with(object{"action": "deny", "protocol": "tcp", "ports": ports}), "riservata")
	}
	f.fails(t, "admin", "firewall.rule.add", with(object{"action": "allow", "protocol": "tcp", "ports": "80; reboot"}), "invalid request")
	f.fails(t, "admin", "firewall.rule.add", with(object{"action": "allow", "protocol": "tcp", "ports": "80", "comment": "a'b"}), "invalid request")

	// a firewall spento non c'è niente da confermare
	f.ok(t, "admin", "firewall.rule.add", with(object{"action": "allow", "protocol": "tcp", "ports": "3000", "comment": "App è"}))
	if got := status(); got["pending"] != nil || got["active"] != false {
		t.Errorf("nothing to confirm yet: %v", got)
	}

	// annullata: torna spento, senza le regole aggiunte
	f.ok(t, "admin", "firewall.enable", with(object{}))
	if got := status(); got["active"] != true || got["pending"] == nil || len(got["rules"].([]any)) != 5 {
		t.Errorf("the firewall should wait for a confirmation: %v", got)
	}
	f.fails(t, "admin", "firewall.rule.add", with(object{"action": "allow", "protocol": "tcp", "ports": "9000"}), "da confermare")
	f.ok(t, "admin", "firewall.cancel", object{})
	if got := status(); got["active"] != false || got["pending"] != nil || len(got["rules"].([]any)) != 2 {
		t.Errorf("everything should be as before: %v", got)
	}
	f.fails(t, "admin", "firewall.confirm", object{}, "non c'è niente da confermare")

	// il pannello cambia porta durante l'attesa: annullando resta aperta quella nuova
	f.ok(t, "admin", "firewall.enable", with(object{}))
	f.ok(t, "admin", "firewall.protect", object{"panelPorts": []int{5000}})
	f.ok(t, "admin", "firewall.cancel", object{})
	if got := first(); got["ports"] != "5000" {
		t.Errorf("the new panel port should stay open: %v", got)
	}
	f.ok(t, "admin", "firewall.protect", with(object{}))

	f.ok(t, "admin", "firewall.enable", with(object{}))
	f.ok(t, "admin", "firewall.confirm", object{})
	// un indirizzo bloccato viene prima delle altre regole, ma dopo il pannello
	f.ok(t, "admin", "firewall.rule.add", with(object{"action": "deny", "protocol": "any", "source": "203.0.113.7"}))
	rules := status()["rules"].([]any)
	if rules[0].(object)["reserved"] != true || rules[1].(object)["source"] != "203.0.113.7" {
		t.Errorf("unexpected order: %v", rules)
	}
	f.ok(t, "admin", "firewall.confirm", object{})
	// i container seguono le stesse regole, finché non si sceglie altrimenti
	container := func() any {
		return find(status(), "listening", "process", "web-1")["reach"]
	}
	if got := container(); got != "closed" {
		t.Errorf("the container port should be closed: %v", got)
	}
	f.ok(t, "admin", "firewall.docker", with(object{"enabled": false}))
	if got := container(); got != "open" {
		t.Errorf("containers should be left alone: %v", got)
	}
	f.ok(t, "admin", "firewall.docker", with(object{"enabled": true}))
	f.ok(t, "admin", "firewall.cancel", object{})
	if got := status()["docker"].(object); got["enabled"] != false {
		t.Errorf("cancelling should bring the choice back: %v", got)
	}
	f.ok(t, "admin", "firewall.disable", with(object{}))
	if got := status(); got["active"] != false || got["pending"] != nil {
		t.Errorf("turning it off needs no confirmation: %v", got)
	}
}
