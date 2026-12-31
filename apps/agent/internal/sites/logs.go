package sites

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"nyra/agent/internal/protocol"
	"nyra/agent/internal/stack"
	"nyra/agent/internal/system"
)

// payloadLines è quante righe di log sono state chieste.
func payloadLines(payload protocol.Object) int {
	if value := payload.OptionalInt("tail"); value != nil {
		return *value
	}
	return 200
}

// Logs restituisce le ultime righe dei log web del sito.
func Logs(request *protocol.Request) (any, error) {
	payload := request.Operation.Payload
	r := readRecord(payload.String("domain"))
	if r == nil {
		return nil, errNotFound
	}
	source := payload.String("source")
	path := filepath.Join(siteDir(r.Domain), "logs", source+".log")
	if source == "engine" {
		if r.Engine == "nginx" {
			return nil, errors.New("il sito è servito solo da nginx")
		}
		if r.usesFrankenPHP() || r.ownApache() {
			return map[string]any{"logs": r.serviceLog(payloadLines(payload))}, nil
		}
		server, err := stack.Installed(r.Engine, "")
		if err != nil {
			return nil, err
		}
		if server == nil {
			return nil, errors.New(engines[r.Engine].name + " non è installato")
		}
		path = server.Log(r.Domain + ".log")
	}
	file, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]any{"logs": ""}, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	logs, err := system.LastLines(file, payloadLines(payload))
	if err != nil {
		return nil, err
	}
	return map[string]any{"logs": logs}, nil
}
