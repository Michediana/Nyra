// Package updates installa gli aggiornamenti del sistema operativo.
//
// Un aggiornamento può riavviare dei servizi, l'agent compreso: gira quindi
// fuori dal suo servizio, e ciò che serve a seguirlo sta su file.
package updates

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"nyra/agent/internal/jobs"
	"nyra/agent/internal/packages"
	"nyra/agent/internal/protocol"
	"nyra/agent/internal/system"
)

// Package è un pacchetto da aggiornare. Current è nil se è nuovo.
type Package struct {
	Name     string  `json:"name"`
	Current  *string `json:"current"`
	Next     string  `json:"next"`
	Security bool    `json:"security"`
}

type lastJob struct {
	ID         string  `json:"id"`
	Kind       string  `json:"kind"`
	State      string  `json:"state"`
	StartedAt  string  `json:"startedAt"`
	FinishedAt *string `json:"finishedAt"`
}

type status struct {
	Supported bool    `json:"supported"`
	Message   *string `json:"message"`
	// Error: apt o dnf non riesce a dire cosa c'è da aggiornare
	Error    *string   `json:"error"`
	Packages []Package `json:"packages"`
	// Held sono i pacchetti che apt per ora non aggiorna
	Held           int      `json:"held"`
	CheckedAt      *string  `json:"checkedAt"`
	RebootRequired bool     `json:"rebootRequired"`
	RebootPackages []string `json:"rebootPackages"`
	Job            *lastJob `json:"job"`
}

type backend interface {
	message() string
	// manager è il programma che gestisce i pacchetti: apt o dnf
	manager() string
	// commands è lo script che legge gli elenchi e aggiorna
	commands() string
	// prepare aggiunge ciò che serve a list e reboot, la prima volta
	prepare()
	// list è ciò che si può aggiornare, più quanti pacchetti per ora restano fermi
	list() ([]Package, int, error)
	checked() time.Time
	reboot() (required bool, because []string)
	restart() error
	// installing dice se qualcuno sta installando dei pacchetti
	installing() bool
	// start avvia lo script e ritorna subito; done viene chiamata quando finisce
	start(commands, kind string, log *os.File, done func(code int)) error
	// running dice se lo script è in corso, anche avviato da un agent precedente
	running() bool
}

var current = sync.OnceValue(func() backend {
	if packages.Simulated() || runtime.GOOS == "windows" {
		return &simulated{}
	}
	if packages.RHEL() {
		return dnf{}
	}
	return linux{}
})

var (
	mu       sync.Mutex
	prepared sync.Once
	starting bool // avviato da questo agent e non ancora finito
)

func dir() string             { return filepath.Join(system.Home(), "panel", "updates") }
func file(name string) string { return filepath.Join(dir(), name) }

const timeFormat = "2006-01-02T15:04:05.000Z"

func stamp(t time.Time) string { return t.UTC().Format(timeFormat) }

// record è l'ultimo lavoro avviato.
type record struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	StartedAt string `json:"startedAt"`
}

func exitCode() (code int, at time.Time, found bool, err error) {
	content, err := os.ReadFile(file("exit"))
	if errors.Is(err, fs.ErrNotExist) {
		return 0, at, false, nil
	}
	if err != nil {
		return 0, at, false, err
	}
	info, err := os.Stat(file("exit"))
	if err != nil {
		return 0, at, false, err
	}
	code, err = strconv.Atoi(strings.TrimSpace(string(content)))
	return code, info.ModTime(), true, err
}

// last legge lo stato dell'ultimo lavoro, nil se non ce n'è mai stato uno.
// Va chiamata con mu.
func last(b backend) (*lastJob, string, error) {
	content, err := os.ReadFile(file("job.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, "", nil
	}
	var saved record
	if err == nil {
		err = json.Unmarshal(content, &saved)
	}
	if err != nil {
		return nil, "", err
	}
	out := &lastJob{ID: saved.ID, Kind: saved.Kind, State: "running", StartedAt: saved.StartedAt}
	// prima running: se finisce tra le due letture, exit c'è già
	running := starting || b.running()
	code, at, found, err := exitCode()
	if err != nil {
		return nil, "", err
	}
	switch {
	case found:
		finished := stamp(at)
		out.State, out.FinishedAt = "success", &finished
		if code != 0 {
			out.State = "error"
			return out, fmt.Sprintf("%s è uscito con codice %d", b.manager(), code), nil
		}
	case !running:
		out.State = "error"
		return out, "interrotto, forse da un riavvio del server: riprova, verrà completato", nil
	}
	return out, "", nil
}

var (
	installed  = regexp.MustCompile(`^Inst (\S+) (?:\[(\S+)\] )?\((\S+) (.*)`)
	notUpdated = regexp.MustCompile(`(\d+) not upgraded`)
)

// parseSimulation legge "Inst libc6 [2.43-2] (2.43-3 Ubuntu:26.04/resolute-updates,
// Ubuntu:26.04/resolute-security [amd64])". Prima quelli di sicurezza.
func parseSimulation(text string) (list []Package, held int) {
	list = []Package{}
	for line := range strings.Lines(text) {
		if match := installed.FindStringSubmatch(line); match != nil {
			item := Package{Name: match[1], Next: match[3],
				Security: strings.Contains(match[4], "-security") || strings.Contains(match[4], "Debian-Security")}
			if match[2] != "" {
				item.Current = &match[2]
			}
			list = append(list, item)
		} else if match := notUpdated.FindStringSubmatch(line); match != nil {
			held, _ = strconv.Atoi(match[1])
		}
	}
	sortPackages(list)
	return list, held
}

// sortPackages mette prima quelli di sicurezza.
func sortPackages(list []Package) {
	slices.SortFunc(list, func(a, b Package) int {
		if a.Security != b.Security {
			if a.Security {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Name, b.Name)
	})
}

// rewritten sono i contatori che dpkg riscrive sulla stessa riga: resta l'ultimo.
var rewritten = regexp.MustCompile(`[^\n]*\r([^\r\n])`)

func cleanLog(text string) string {
	// dentro uno pseudo-terminale le righe finiscono con \r\n
	return rewritten.ReplaceAllString(strings.ReplaceAll(text, "\r\n", "\n"), "$1")
}

func Status(*protocol.Request) (any, error) {
	b := current()
	out := status{Packages: []Package{}, RebootPackages: []string{}}
	if message := b.message(); message != "" {
		out.Message = &message
		return out, nil
	}
	out.Supported = true
	mu.Lock()
	defer mu.Unlock()
	prepared.Do(b.prepare)
	job, _, err := last(b)
	if err != nil {
		return nil, err
	}
	out.Job = job
	out.RebootRequired, out.RebootPackages = b.reboot()
	if at := b.checked(); !at.IsZero() {
		text := stamp(at)
		out.CheckedAt = &text
	}
	if list, held, err := b.list(); err != nil {
		message := err.Error()
		out.Error = &message
	} else {
		out.Packages, out.Held = list, held
	}
	return out, nil
}

func Check(*protocol.Request) (any, error)   { return begin("check") }
func Install(*protocol.Request) (any, error) { return begin("install") }

func begin(kind string) (any, error) {
	b := current()
	if message := b.message(); message != "" {
		return nil, errors.New(message)
	}
	mu.Lock()
	defer mu.Unlock()
	if starting || b.running() {
		return nil, errors.New("un aggiornamento è già in corso")
	}
	if err := os.MkdirAll(dir(), 0o700); err != nil {
		return nil, err
	}
	if err := os.Remove(file("exit")); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	output, err := os.OpenFile(file("log"), os.O_CREATE|os.O_TRUNC|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	defer output.Close()
	saved := record{rand.Text(), kind, stamp(time.Now())}
	content, err := json.Marshal(saved)
	if err != nil {
		return nil, err
	}
	if err := system.WriteAtomic(file("job.json"), content, 0o600); err != nil {
		return nil, err
	}
	starting = true
	err = b.start(b.commands(), kind, output, func(code int) {
		mu.Lock()
		defer mu.Unlock()
		starting = false
		// lo script non è arrivato in fondo, o non è nemmeno partito
		if _, _, found, _ := exitCode(); !found {
			_ = system.WriteAtomic(file("exit"), []byte(strconv.Itoa(max(code, 1))), 0o600)
		}
	})
	if err != nil {
		starting = false
		return nil, err
	}
	return jobs.StartResult{JobID: saved.ID}, nil
}

func Job(request *protocol.Request) (any, error) {
	mu.Lock()
	defer mu.Unlock()
	job, failure, err := last(current())
	if err != nil {
		return nil, err
	}
	if job == nil || job.ID != request.Operation.Payload.String("jobId") {
		return nil, errors.New("job non trovato (ne è partito un altro)")
	}
	log, err := os.Open(file("log"))
	if err != nil {
		return nil, err
	}
	defer log.Close()
	text, err := system.LastLines(log, 5000)
	if err != nil {
		return nil, err
	}
	out := jobs.Status{ID: job.ID, State: job.State, Log: cleanLog(text), StartedAt: job.StartedAt, FinishedAt: job.FinishedAt}
	if failure != "" {
		out.Error = &failure
	}
	return out, nil
}

// Reboot riavvia il server, ma non a metà di un'installazione: i pacchetti
// resterebbero da finire di configurare.
func Reboot(*protocol.Request) (any, error) {
	b := current()
	if message := b.message(); message != "" {
		return nil, errors.New(message)
	}
	mu.Lock()
	defer mu.Unlock()
	if starting || b.running() || b.installing() {
		return nil, errors.New("è in corso un'installazione di pacchetti: riavvia quando è finita")
	}
	return nil, b.restart()
}
