package packages

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"nyra/agent/internal/jobs"
)

// simulated tiene lo stato in memoria, per sviluppare l'interfaccia senza un
// vero gestore pacchetti. nginx parte con un aggiornamento disponibile.
type simulated struct {
	mu        sync.Mutex
	installed map[string]string
}

var simulatedVersions = map[string]string{
	"nginx": "1.26.1-1", "apache": "2.4.62-1", "openlitespeed": "1.8.2-1",
	"php8.1": "8.1.31-1", "php8.2": "8.2.27-1", "php8.3": "8.3.15-1", "php8.4": "8.4.2-1",
	"mysql8.0": "8.0.41-1", "mysql8.4": "8.4.4-1",
	"mariadb10.11": "10.11.11-1", "mariadb11.4": "11.4.5-1", "mariadb11.8": "11.8.2-1",
	"redis": "7.4.2-1", "mongodb7.0": "7.0.16-1", "mongodb8.0": "8.0.4-1",
}

func newSimulated() *simulated {
	return &simulated{installed: map[string]string{"nginx": "1.24.0-2", "php8.3": simulatedVersions["php8.3"]}}
}

func (*simulated) message() string {
	return "modalità simulata: nessuna modifica reale al sistema (gestore pacchetti non disponibile su questa piattaforma)"
}

func (s *simulated) status() ([]AppStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []AppStatus{}
	for _, app := range Catalog {
		installed, candidate := s.installed[app.ID], simulatedVersions[app.ID]
		status := AppStatus{
			ID: app.ID, Available: true, Installed: installed != "",
			InstalledVersion: optional(installed), CandidateVersion: &candidate,
			UpdateAvailable: installed != "" && installed != candidate,
		}
		if status.Installed && app.ServiceName != nil {
			status.ServiceState = optional("active")
		}
		out = append(out, status)
	}
	return out, nil
}

func (s *simulated) steps(app App, action string) ([]jobs.Step, func(error), error) {
	return []jobs.Step{
		{Label: "apt-get update (simulato)", Run: func(logLine func(string)) error {
			time.Sleep(700 * time.Millisecond)
			logLine("Lettura elenco dei pacchetti... Fatto")
			return nil
		}},
		{Label: fmt.Sprintf("%s %s (simulato)", action, app.ID), Run: func(logLine func(string)) error {
			logLine("preparo " + app.ID + "...")
			time.Sleep(1500 * time.Millisecond)
			s.mu.Lock()
			defer s.mu.Unlock()
			if action == "remove" {
				delete(s.installed, app.ID)
			} else {
				s.installed[app.ID] = simulatedVersions[app.ID]
			}
			logLine("operazione completata (nessuna modifica reale al sistema)")
			return nil
		}},
	}, func(error) {}, nil
}

func (s *simulated) restart(app App) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.installed[app.ID] == "" {
		return errors.New("l'app non è installata")
	}
	return nil
}
