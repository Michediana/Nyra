package stack

import (
	"os"
	"path/filepath"
	"testing"
)

// Remove rifiuta di togliere il Redis che risulta qui.
func TestSessionsIn(t *testing.T) {
	t.Setenv("NYRA_HOME", t.TempDir())
	home := os.Getenv("NYRA_HOME")
	for _, dir := range []string{"etc/lsphp/8.5", "server/lsphp/8.5/current"} {
		if err := os.MkdirAll(filepath.Join(home, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(home, "etc/lsphp/8.5/instance.json"), []byte(`{"version":"8.5.1"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	lsphp, err := Installed("lsphp", "8.5")
	if err != nil || lsphp == nil {
		t.Fatal(lsphp, err)
	}
	series := "8.12"
	for _, step := range []struct {
		store  SessionStore
		series string
		want   int
	}{
		{SessionStore{Store: "redis", Redis: &series}, series, 1},
		{SessionStore{Store: "redis", Redis: &series}, "7.4", 0},
		{SessionStore{Store: "disk"}, series, 0},
	} {
		if err := lsphp.SetSessionStore(step.store); err != nil {
			t.Fatal(err)
		}
		if users, err := sessionsIn(step.series); err != nil || len(users) != step.want {
			t.Errorf("%s in Redis %s: %v %v", step.store.Store, step.series, users, err)
		}
	}
}
