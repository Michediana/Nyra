package agentclient

import (
	"context"
	"net"
	"os"

	"github.com/Microsoft/go-winio"
)

func dial(ctx context.Context) (net.Conn, error) {
	path := os.Getenv("NYRA_AGENT_SOCKET_PATH")
	if path == "" {
		path = `\\.\pipe\nyra-agent`
	}
	return winio.DialPipeContext(ctx, path)
}
