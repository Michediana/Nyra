// Package audit scrive il registro delle operazioni, una riga JSON ciascuna,
// nello stesso formato dell'agent Node.
package audit

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"

	"nyra/agent/internal/protocol"
)

type Log struct {
	mu   sync.Mutex
	file *os.File
}

type entry struct {
	Timestamp     string            `json:"timestamp"`
	RequestID     string            `json:"requestId"`
	OperationType string            `json:"operationType"`
	Identity      protocol.Identity `json:"identity"`
	Outcome       string            `json:"outcome"`
	Detail        string            `json:"detail,omitempty"`
}

func Open() (*Log, error) {
	path := os.Getenv("NYRA_AUDIT_LOG_PATH")
	if path == "" {
		path = filepath.Join("data", "audit.log")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	return &Log{file: file}, nil
}

// Record registra l'esito; failure vuoto significa successo.
func (l *Log) Record(request *protocol.Request, failure string) error {
	outcome := "success"
	if failure != "" {
		outcome = "error"
	}
	line, err := json.Marshal(entry{
		Timestamp:     time.Now().UTC().Format("2006-01-02T15:04:05.000Z"),
		RequestID:     request.ID,
		OperationType: request.Operation.Type,
		Identity:      request.Identity,
		Outcome:       outcome,
		Detail:        failure,
	})
	if err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	_, err = l.file.Write(append(line, '\n'))
	return err
}
