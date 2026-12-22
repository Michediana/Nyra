package api

import (
	"crypto/rand"
	"net"
	"testing"

	"github.com/Microsoft/go-winio"
)

func missingAgent(*testing.T) string { return `\\.\pipe\nyra-test-` + rand.Text() }

func listenAgent(t *testing.T) net.Listener {
	path := missingAgent(t)
	t.Setenv("NYRA_AGENT_SOCKET_PATH", path)
	listener, err := winio.ListenPipe(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	return listener
}
