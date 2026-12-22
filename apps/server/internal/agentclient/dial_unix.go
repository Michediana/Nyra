//go:build !windows

package agentclient

import (
	"context"
	"net"
	"os"
	"path/filepath"
)

// socketPath replica transport.DefaultPath() dell'agent.
func socketPath() string {
	if path := os.Getenv("NYRA_AGENT_SOCKET_PATH"); path != "" {
		return path
	}
	dir := "/tmp"
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
		if value := os.Getenv(name); value != "" {
			dir = value
			break
		}
	}
	return filepath.Join(dir, "nyra-agent.sock")
}

func dial(ctx context.Context) (net.Conn, error) {
	var dialer net.Dialer
	return dialer.DialContext(ctx, "unix", socketPath())
}
