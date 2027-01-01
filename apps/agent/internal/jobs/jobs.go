// Package jobs esegue in background le operazioni lunghe; il pannello ne legge
// lo stato con richieste ripetute.
package jobs

import (
	"crypto/rand"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"
)

const (
	maxLogBytes = 200_000
	finishedTTL = 30 * time.Minute
)

// Step è un passo di un job: un comando (Binary e Args, senza shell) oppure
// una funzione. AllowFailure vale solo per i comandi.
type Step struct {
	Label        string
	Binary       string
	Args         []string
	Env          []string
	AllowFailure bool
	Run          func(logLine func(string)) error
}

// Status è la parte comune dello stato di un job, nel formato del protocollo.
type Status struct {
	ID         string  `json:"id"`
	State      string  `json:"state"`
	Log        string  `json:"log"`
	StartedAt  string  `json:"startedAt"`
	FinishedAt *string `json:"finishedAt"`
	Error      *string `json:"error"`
}

type StartResult struct {
	JobID string `json:"jobId"`
}

type job[M any] struct {
	Status
	log  []byte
	meta M
}

// Runner esegue un job alla volta. M descrive il job (es. il dominio).
type Runner[M any] struct {
	busy   error
	mu     sync.Mutex
	jobs   map[string]*job[M]
	active bool
}

// NewRunner: busy è il messaggio per chi avvia un job mentre un altro è in corso.
func NewRunner[M any](busy string) *Runner[M] {
	return &Runner[M]{busy: errors.New(busy), jobs: map[string]*job[M]{}}
}

func (r *Runner[M]) Get(id string) (Status, M, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	j, ok := r.jobs[id]
	if !ok {
		var none M
		return Status{}, none, errors.New("job non trovato (potrebbe essere scaduto)")
	}
	status := j.Status
	status.Log = string(j.log)
	return status, j.meta, nil
}

// active conta i job in corso di tutti i Runner.
var active atomic.Int32

// Active serve a chi sta per fermare l'agent, che li interromperebbe.
func Active() int { return int(active.Load()) }

// Running restituisce il job in corso, se c'è.
func (r *Runner[M]) Running() (id string, meta M, ok bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, j := range r.jobs {
		if j.State == "running" {
			return j.ID, j.meta, true
		}
	}
	return "", meta, false
}

// Start avvia un job; finally viene chiamata alla fine, comunque vada, con
// l'eventuale errore. Se Start
// restituisce un errore il job non è partito e finally non viene chiamata.
func (r *Runner[M]) Start(meta M, steps []Step, finally func(error)) (StartResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.active {
		return StartResult{}, r.busy
	}
	r.active = true
	active.Add(1)
	j := &job[M]{Status: Status{ID: rand.Text(), State: "running", StartedAt: now()}, meta: meta}
	r.jobs[j.ID] = j
	go r.run(j, steps, finally)
	return StartResult{j.ID}, nil
}

func (r *Runner[M]) run(j *job[M], steps []Step, finally func(error)) {
	defer active.Add(-1)
	err := r.runSteps(j, steps)
	if finally != nil {
		finally(err)
	}
	if err != nil {
		r.append(j, fmt.Sprintf("\nERRORE: %v\n", err))
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	j.State = "success"
	if err != nil {
		message := err.Error()
		j.State, j.Error = "error", &message
	}
	finished := now()
	j.FinishedAt = &finished
	r.active = false
	time.AfterFunc(finishedTTL, func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		delete(r.jobs, j.ID)
	})
}

func (r *Runner[M]) runSteps(j *job[M], steps []Step) (err error) {
	// un panic qui, fuori dalla richiesta, fermerebbe tutto l'agent
	defer func() {
		if p := recover(); p != nil {
			log.Printf("panic in job %s: %v\n%s", j.ID, p, debug.Stack())
			err = errors.New("internal agent error")
		}
	}()
	for _, step := range steps {
		r.append(j, "\n==> "+step.Label+"\n")
		if step.Run != nil {
			err = step.Run(func(line string) { r.append(j, line+"\n") })
		} else {
			err = r.exec(j, step)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (r *Runner[M]) exec(j *job[M], step Step) error {
	cmd := exec.Command(step.Binary, step.Args...)
	cmd.Env = append(append(os.Environ(), "DEBIAN_FRONTEND=noninteractive"), step.Env...)
	output := writer(func(p []byte) { r.append(j, string(p)) })
	cmd.Stdout, cmd.Stderr = output, output
	err := cmd.Run()
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return err
	}
	if step.AllowFailure {
		r.append(j, fmt.Sprintf("(passo non riuscito, codice %d: proseguo)\n", exit.ExitCode()))
		return nil
	}
	return fmt.Errorf("%s è uscito con codice %d", step.Binary, exit.ExitCode())
}

func (r *Runner[M]) append(j *job[M], text string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	j.log = append(j.log, text...)
	if excess := len(j.log) - maxLogBytes; excess > 0 {
		j.log = append([]byte(nil), j.log[excess:]...)
	}
}

type writer func([]byte)

func (w writer) Write(p []byte) (int, error) {
	w(p)
	return len(p), nil
}

func now() string { return time.Now().UTC().Format("2006-01-02T15:04:05.000Z") }
