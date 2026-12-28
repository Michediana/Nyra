package stack

import "testing"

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
