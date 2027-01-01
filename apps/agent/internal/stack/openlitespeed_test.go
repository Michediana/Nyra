package stack

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAddLitespeedTimeout(t *testing.T) {
	old := "serverName nyra\ntuning {\n  maxConnections 2000\n}\n"
	want := "serverName nyra\ntuning {\n  connTimeout 3600\n  maxConnections 2000\n}\n"
	if got := addLitespeedTimeout(old); got != want || addLitespeedTimeout(got) != want {
		t.Errorf("got %s", got)
	}
	for _, conf := range []string{"serverName nyra\n", "tuning {\n  connTimeout 60\n}\n"} {
		if got := addLitespeedTimeout(conf); got != conf {
			t.Errorf("changed: %s", got)
		}
	}
}

func TestReplaceUnit(t *testing.T) {
	file := filepath.Join(t.TempDir(), "prova.service")
	if changed, err := replaceUnit(file, "new"); changed || err != nil {
		t.Fatalf("missing unit: %v %v", changed, err)
	}
	if _, err := os.Stat(file); err == nil {
		t.Fatal("created a unit that was not there")
	}
	if err := os.WriteFile(file, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, want := range []bool{true, false} {
		if changed, err := replaceUnit(file, "new"); changed != want || err != nil {
			t.Errorf("changed %v, want %v (%v)", changed, want, err)
		}
	}
	if got, _ := os.ReadFile(file); string(got) != "new" {
		t.Errorf("got %s", got)
	}
}
