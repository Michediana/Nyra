package contract

import (
	"fmt"
	"net"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Microsoft/go-winio"
)

var pipes atomic.Int64

func socketPath(t *testing.T) string {
	return fmt.Sprintf(`\\.\pipe\nyra-test-%d-%d`, os.Getpid(), pipes.Add(1))
}

func dial(path string) (net.Conn, error) {
	timeout := time.Second
	return winio.DialPipe(path, &timeout)
}
