//go:build !windows

package transport

import (
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"syscall"
)

// DefaultPath è replicato in internal/agentclient del server, compreso
// l'ordine delle variabili usato da os.tmpdir() di Node.
func DefaultPath() string {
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

// Listen apre il socket con permessi 0660. Da root lo assegna al gruppo
// "nyra", se esiste, così il server non privilegiato può connettersi.
func Listen(path string) (net.Listener, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	info, err := os.Lstat(path)
	switch {
	case err == nil && info.Mode()&fs.ModeSocket == 0:
		return nil, fmt.Errorf("%s exists and is not a socket", path)
	case err == nil:
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	case !errors.Is(err, fs.ErrNotExist):
		return nil, err
	}

	// umask prima della bind: il socket non è mai aperto a tutti, nemmeno per un attimo
	previous := syscall.Umask(0o117)
	listener, err := net.Listen("unix", path)
	syscall.Umask(previous)
	if err != nil {
		return nil, err
	}

	if os.Geteuid() == 0 {
		if group, err := user.LookupGroup("nyra"); err == nil {
			gid, err := strconv.Atoi(group.Gid)
			if err == nil {
				err = os.Lchown(path, 0, gid)
			}
			if err != nil {
				listener.Close()
				return nil, err
			}
		}
	}
	return listener, nil
}
