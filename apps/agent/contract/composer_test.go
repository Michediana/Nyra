package contract

import "testing"

func TestComposerSimulated(t *testing.T) {
	t.Parallel()
	f := filesystem{start(t, "NYRA_PKG_SIMULATE=1", "NYRA_SITES_ROOT="+t.TempDir()), "\x00"}
	composer := func() []any { return f.waitCheck(t)["composer"].([]any) }
	if got := composer(); len(got) != 0 {
		t.Errorf("without PHP there is no Composer: %v", got)
	}
	f.fails(t, "operator", "stack.composer.upgrade", object{}, "requires the admin role")
	f.fails(t, "admin", "stack.composer.upgrade", object{}, "non è installato")
	f.succeed(t, "stack.install", object{"app": "php", "version": "8.5.14"})
	if got := composer(); len(got) != 1 || got[0].(object)["update"] != "2.11.4" {
		t.Errorf("the update should be reported: %v", got)
	}
	f.succeed(t, "stack.composer.upgrade", object{})
	if got := composer(); got[0].(object)["version"] != "2.11.4" || got[0].(object)["update"] != nil {
		t.Errorf("the update should be done: %v", got)
	}

	run := object{"domain": "x.test", "action": "install"}
	f.fails(t, "viewer", "site.composer.get", object{"domain": "x.test"}, "sito non trovato")
	f.fails(t, "operator", "site.composer.run", run, "requires the admin role")
	f.fails(t, "admin", "site.composer.run", run, "sito non trovato")
	for _, change := range map[string]object{"path up": {"path": "../x"}, "absolute": {"path": "/etc"}, "action": {"action": "exec id"}} {
		payload := object{"domain": "x.test", "action": "install"}
		for key, value := range change {
			payload[key] = value
		}
		f.fails(t, "admin", "site.composer.run", payload, "invalid request")
	}
}
