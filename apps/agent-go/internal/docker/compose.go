package docker

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"nyra/agent/internal/protocol"
	"nyra/agent/internal/system"
)

// Ogni progetto compose gestito dal pannello è una cartella con dentro
// docker-compose.yml. Il nome, validato dallo schema, è anche il project name.

var (
	errProjectNotFound = errors.New("progetto compose non trovato")
	composeMu          sync.Mutex // serializza scrittura ed eliminazione
)

func composeRoot() string {
	return system.DataDir("NYRA_COMPOSE_ROOT", "/var/lib/nyra/compose", "compose")
}

func composeFile(name string) string {
	return filepath.Join(composeRoot(), name, "docker-compose.yml")
}

func composeExists(name string) bool {
	info, err := os.Stat(composeFile(name))
	return err == nil && info.Mode().IsRegular()
}

type project struct {
	Name   string `json:"name"`
	Status string `json:"status"`
}

// projectStatuses restituisce lo stato dei progetti noti a Docker. Se Docker
// non risponde la mappa è vuota.
func projectStatuses(args ...string) map[string]string {
	statuses := map[string]string{}
	stdout, err := docker(append([]string{"compose", "ls", "--format", "json"}, args...)...)
	if err != nil {
		return statuses
	}
	var projects []struct{ Name, Status string }
	_ = json.Unmarshal([]byte(stdout), &projects)
	for _, p := range projects {
		statuses[p.Name] = p.Status
	}
	return statuses
}

func ComposeList(*protocol.Request) (any, error) {
	entries, err := os.ReadDir(composeRoot()) // già in ordine alfabetico
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	statuses := projectStatuses("--all")
	projects := []project{}
	for _, entry := range entries {
		if !composeExists(entry.Name()) {
			continue
		}
		status := statuses[entry.Name()]
		if status == "" {
			status = "inattivo"
		}
		projects = append(projects, project{entry.Name(), status})
	}
	return map[string]any{"projects": projects}, nil
}

func ComposeRead(request *protocol.Request) (any, error) {
	content, err := os.ReadFile(composeFile(request.Operation.Payload.String("name")))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, errProjectNotFound
	}
	if err != nil {
		return nil, err
	}
	return map[string]any{"content": string(content)}, nil
}

// ComposeWrite equivale a dare i permessi di root: un file compose può montare
// l'intero disco. Per questo è riservata agli admin.
func ComposeWrite(request *protocol.Request) (any, error) {
	composeMu.Lock()
	defer composeMu.Unlock()
	file := composeFile(request.Operation.Payload.String("name"))
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return nil, err
	}
	// 0600: questi file contengono spesso delle password
	return nil, system.WriteAtomic(file, []byte(request.Operation.Payload.String("content")), 0o600)
}

func ComposeDelete(request *protocol.Request) (any, error) {
	composeMu.Lock()
	defer composeMu.Unlock()
	name := request.Operation.Payload.String("name")
	if !composeExists(name) {
		return nil, errProjectNotFound
	}
	if _, running := projectStatuses()[name]; running {
		return nil, errors.New(`il progetto è in esecuzione: esegui prima "down"`)
	}
	if err := os.Remove(composeFile(name)); err != nil {
		return nil, err
	}
	// la cartella può contenere i dati dei container (es. "./data"): va via
	// solo se è vuota, altrimenti Remove fallisce e resta dov'è
	_ = os.Remove(filepath.Join(composeRoot(), name))
	return nil, nil
}

func ComposeAction(request *protocol.Request) (any, error) {
	name, action := request.Operation.Payload.String("name"), request.Operation.Payload.String("action")
	if !composeExists(name) {
		return nil, errProjectNotFound
	}
	args := []string{"compose", "-p", name, "-f", composeFile(name), action}
	if action == "up" {
		args = append(args, "-d")
	}
	return startJob("compose."+action, name, fmt.Sprintf("docker compose %s (%s)", action, name), args...)
}
