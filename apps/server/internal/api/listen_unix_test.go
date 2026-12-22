//go:build !windows

package api

import (
	"net"
	"os"
	"path/filepath"
	"testing"
)

// il percorso di un socket è limitato a circa 100 caratteri: t.TempDir() è troppo lungo
func missingAgent(t *testing.T) string {
	dir, err := os.MkdirTemp("/tmp", "nyra")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return filepath.Join(dir, "a.sock")
}

func listenAgent(t *testing.T) net.Listener {
	path := missingAgent(t)
	t.Setenv("NYRA_AGENT_SOCKET_PATH", path)
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	return listener
}
