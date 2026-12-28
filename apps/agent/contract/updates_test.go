package contract

import (
	"testing"
	"time"
)

func TestSystemUpdatesSimulated(t *testing.T) {
	t.Parallel()
	f := filesystem{start(t, "NYRA_PKG_SIMULATE=1", "NYRA_HOME="+t.TempDir()), ""}
	f.root = "\x00"
	status := func() object { t.Helper(); return f.ok(t, "viewer", "system.updates", object{}).(object) }
	run := func(operation string) {
		t.Helper()
		id := f.ok(t, "admin", operation, object{}).(object)["jobId"]
		f.fails(t, "admin", "system.updates.install", object{}, "già in corso")
		f.fails(t, "admin", "system.reboot", object{}, "riavvia quando è finita")
		for range 50 {
			job := f.ok(t, "viewer", "system.updates.job", object{"jobId": id}).(object)
			if job["state"] == "success" {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatalf("%s did not finish", operation)
	}

	if got := status(); len(got["packages"].([]any)) != 3 || got["checkedAt"] != nil || got["job"] != nil || got["rebootRequired"] != false {
		t.Errorf("unexpected initial status: %v", got)
	}
	for _, operation := range []string{"system.updates.check", "system.updates.install", "system.reboot"} {
		f.fails(t, "operator", operation, object{}, "requires the admin role")
	}
	f.fails(t, "viewer", "system.updates.job", object{"jobId": "nope"}, "job non trovato")

	run("system.updates.check")
	if got := status(); got["checkedAt"] == nil || len(got["packages"].([]any)) != 3 {
		t.Errorf("a check installs nothing: %v", got)
	}
	run("system.updates.install")
	if got := status(); len(got["packages"].([]any)) != 0 || got["rebootRequired"] != true || got["job"].(object)["kind"] != "install" {
		t.Errorf("everything should be up to date: %v", got)
	}
	f.ok(t, "admin", "system.reboot", object{})
}
