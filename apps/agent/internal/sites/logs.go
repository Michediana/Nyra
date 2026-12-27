package sites

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"nyra/agent/internal/protocol"
	"nyra/agent/internal/stack"
)

const maxLogBytes = 1 << 20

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
		server, err := stack.Installed(r.Engine, "")
		if err != nil {
			return nil, err
		}
		if server == nil {
			return nil, errors.New(engines[r.Engine].name + " non è installato")
		}
		path = server.Log(r.Domain + ".log")
	}
	lines := 200
	if value := payload.OptionalInt("tail"); value != nil {
		lines = *value
	}
	logs, err := lastLines(path, lines)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	return map[string]any{"logs": logs}, nil
}

// lastLines legge solo la fine del file: un log può essere enorme.
func lastLines(path string, lines int) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", err
	}
	start := max(0, info.Size()-maxLogBytes)
	content, err := io.ReadAll(io.NewSectionReader(file, start, maxLogBytes))
	if err != nil {
		return "", err
	}
	text := strings.ToValidUTF8(string(content), "�")
	if start > 0 { // la prima riga è a metà
		_, text, _ = strings.Cut(text, "\n")
	}
	all := strings.Split(strings.TrimRight(text, "\n"), "\n")
	return strings.Join(all[max(0, len(all)-lines):], "\n"), nil
}
