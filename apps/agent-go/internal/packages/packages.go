package packages

import (
	"errors"
	"fmt"
	"log"
	"os"
	"runtime"
	"strings"
	"sync"

	"nyra/agent/internal/jobs"
	"nyra/agent/internal/protocol"
	"nyra/agent/internal/system"
)

type AppStatus struct {
	ID               string  `json:"id"`
	Available        bool    `json:"available"`
	Installed        bool    `json:"installed"`
	InstalledVersion *string `json:"installedVersion"`
	CandidateVersion *string `json:"candidateVersion"`
	UpdateAvailable  bool    `json:"updateAvailable"`
	ServiceState     *string `json:"serviceState"`
}

type StatusResult struct {
	Supported       bool        `json:"supported"`
	PlatformMessage *string     `json:"platformMessage"`
	Apps            []AppStatus `json:"apps"`
}

// manager è il gestore pacchetti della piattaforma.
type manager interface {
	message() string // avviso da mostrare nel pannello, vuoto se non serve
	status() ([]AppStatus, error)
	// steps prepara un'operazione; cleanup va chiamata quando è finita, con
	// l'eventuale errore
	steps(app App, action string) (steps []jobs.Step, cleanup func(error), err error)
	restart(app App) error
}

// current sceglie il gestore: apt su Linux, Homebrew su macOS, simulato
// altrove o con NYRA_PKG_SIMULATE=1.
var current = sync.OnceValues(func() (manager, error) {
	switch {
	case Simulated():
		log.Print("NYRA_PKG_SIMULATE=1: gestore pacchetti simulato")
		return newSimulated(), nil
	case runtime.GOOS == "linux":
		if _, err := os.Stat("/usr/bin/apt-get"); err != nil {
			return nil, errors.New("questa distribuzione non è supportata: l'App Store richiede apt (Debian/Ubuntu)")
		}
		return apt{}, nil
	case runtime.GOOS == "darwin":
		for _, path := range []string{"/opt/homebrew/bin/brew", "/usr/local/bin/brew"} {
			if _, err := os.Stat(path); err == nil {
				return brew(path), nil
			}
		}
		return nil, errors.New("Homebrew non trovato: installalo da https://brew.sh per usare l'App Store su macOS")
	}
	log.Printf("nessun gestore pacchetti reale su %s: uso la simulazione", runtime.GOOS)
	return newSimulated(), nil
})

// Simulated indica che la simulazione è stata richiesta esplicitamente.
func Simulated() bool { return os.Getenv("NYRA_PKG_SIMULATE") == "1" }

// CurrentStatus restituisce lo stato di tutte le app del catalogo.
func CurrentStatus() (StatusResult, error) {
	m, unsupported := current()
	if unsupported != nil {
		message := unsupported.Error()
		return StatusResult{PlatformMessage: &message, Apps: []AppStatus{}}, nil
	}
	apps, err := m.status()
	if err != nil {
		return StatusResult{}, err
	}
	return StatusResult{Supported: true, PlatformMessage: optional(m.message()), Apps: apps}, nil
}

func Status(*protocol.Request) (any, error) {
	status, err := CurrentStatus()
	if err != nil {
		return nil, err
	}
	return status, nil
}

type jobMeta struct {
	AppID  string `json:"appId"`
	Action string `json:"action"`
}

var runner = jobs.NewRunner[jobMeta]("un'altra operazione sui pacchetti è già in corso: attendi che finisca")

func Apply(request *protocol.Request) (any, error) {
	m, err := current()
	if err != nil {
		return nil, err
	}
	app, action := findApp(request.Operation.Payload.String("appId")), request.Operation.Payload.String("action")
	steps, cleanup, err := m.steps(app, action)
	if err != nil {
		return nil, err
	}
	started, err := runner.Start(jobMeta{app.ID, action}, steps, cleanup)
	if err != nil {
		cleanup(err)
		return nil, err
	}
	return started, nil
}

func Job(request *protocol.Request) (any, error) {
	status, meta, err := runner.Get(request.Operation.Payload.String("jobId"))
	if err != nil {
		return nil, err
	}
	return struct {
		jobs.Status
		jobMeta
	}{status, meta}, nil
}

func RestartService(request *protocol.Request) (any, error) {
	m, err := current()
	if err != nil {
		return nil, err
	}
	return nil, m.restart(findApp(request.Operation.Payload.String("appId")))
}

// forEachApp calcola in parallelo lo stato di ogni app del catalogo.
func forEachApp(status func(App) AppStatus) []AppStatus {
	out := make([]AppStatus, len(Catalog))
	var group sync.WaitGroup
	for i, app := range Catalog {
		group.Go(func() { out[i] = status(app) })
	}
	group.Wait()
	return out
}

func runService(binary string, args ...string) error {
	_, stderr, err := system.Exec(nil, binary, args...)
	if err == nil {
		return nil
	}
	if text := strings.TrimSpace(stderr); text != "" {
		return errors.New(text)
	}
	return fmt.Errorf("%s: %w", binary, err)
}

func optional(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}
