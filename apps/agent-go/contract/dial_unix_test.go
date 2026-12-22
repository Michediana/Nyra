//go:build !windows

package contract

import (
	"net"
	"path/filepath"
	"testing"
)

func socketPath(t *testing.T) string { return filepath.Join(t.TempDir(), "a.sock") }

func dial(path string) (net.Conn, error) { return net.Dial("unix", path) }
