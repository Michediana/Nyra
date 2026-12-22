package transport

import (
	"net"
	"os"

	"github.com/Microsoft/go-winio"
)

// DefaultPath replica defaultSocketPath() di @nyra/protocol.
func DefaultPath() string {
	if path := os.Getenv("NYRA_AGENT_SOCKET_PATH"); path != "" {
		return path
	}
	return `\\.\pipe\nyra-agent`
}

// Listen apre la named pipe con i permessi predefiniti di Windows, come fa
// l'agent Node.
func Listen(path string) (net.Listener, error) {
	return winio.ListenPipe(path, nil)
}
