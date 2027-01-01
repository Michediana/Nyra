// Package selfupdate aggiorna Nyra dalle release pubblicate su GitHub.
//
// L'agent scarica e verifica; a cambiare versione è setup.sh, che sta nel
// pacchetto e gira fuori dall'agent, perché lo ferma.
package selfupdate

import (
	"bytes"
	"cmp"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"nyra/agent/internal/jobs"
	"nyra/agent/internal/protocol"
	"nyra/agent/internal/system"
)

// Version la scrive release/build.sh; senza, è una versione di sviluppo.
var Version = "dev"

const (
	installed  = "/opt/nyra"
	unit       = "nyra-self-update.service"
	checkEvery = 24 * time.Hour
	retryAfter = time.Hour
	timeFormat = "2006-01-02T15:04:05.000Z"
)

// base è la cartella delle release; NYRA_RELEASE_URL serve alle prove.
func base() string {
	return strings.TrimRight(cmp.Or(os.Getenv("NYRA_RELEASE_URL"),
		"https://github.com/Michediana/Nyra/releases/latest/download"), "/")
}

type job struct {
	ID         string  `json:"id"`
	Version    string  `json:"version"`
	State      string  `json:"state"`
	StartedAt  string  `json:"startedAt"`
	FinishedAt *string `json:"finishedAt"`
}

type status struct {
	Version string `json:"version"`
	// Supported: installata da una release, quindi aggiornabile da qui
	Supported bool    `json:"supported"`
	Next      *string `json:"next"`
	CheckedAt *string `json:"checkedAt"`
	Error     *string `json:"error"`
	Job       *job    `json:"job"`
}

var (
	mu        sync.Mutex
	latest    release
	checkedAt time.Time
	failure   error
	preparing bool // scarica, o ha avviato setup.sh che non ha ancora finito
)

func dir() string             { return filepath.Join(system.Home(), "panel", "selfupdate") }
func file(name string) string { return filepath.Join(dir(), name) }
func stamp(t time.Time) string {
	return t.UTC().Format(timeFormat)
}

func supported() bool {
	if runtime.GOOS != "linux" || !versionPattern.MatchString(Version) {
		return false
	}
	_, err := os.Stat(filepath.Join(installed, "setup.sh"))
	return err == nil
}

// Watch cerca una versione nuova una volta al giorno. Non la installa.
func Watch() {
	if !supported() {
		return
	}
	for {
		delay := checkEvery
		if _, err := check(); err != nil {
			log.Printf("nyra update check: %v", err)
			delay = retryAfter
		}
		time.Sleep(delay)
	}
}

func check() (release, error) {
	found, err := lookup()
	mu.Lock()
	defer mu.Unlock()
	failure = err
	if err == nil {
		latest, checkedAt = found, time.Now()
	}
	return found, err
}

func lookup() (release, error) {
	key, err := parsePublicKey(releasePub)
	if err != nil {
		return release{}, err
	}
	var sums, signature bytes.Buffer
	if err := fetch(base()+"/"+sumsName, &sums, maxSums, 15*time.Second); err != nil {
		return release{}, err
	}
	if err := fetch(base()+"/"+sumsName+".sig", &signature, maxSums, 15*time.Second); err != nil {
		return release{}, err
	}
	return verified(key, sums.Bytes(), signature.Bytes(), runtime.GOARCH)
}

// last è l'ultimo aggiornamento avviato, anche da un agent precedente. Va
// chiamata con mu.
func last() (*job, error) {
	content, err := os.ReadFile(file("job.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	var out job
	if err == nil {
		err = json.Unmarshal(content, &out)
	}
	if err != nil {
		return nil, err
	}
	// prima running: se finisce tra le due letture, exit c'è già
	busy := preparing || running()
	exit, err := os.ReadFile(file("exit"))
	switch {
	case err == nil:
		info, err := os.Stat(file("exit"))
		if err != nil {
			return nil, err
		}
		finished := stamp(info.ModTime())
		out.State, out.FinishedAt = "error", &finished
		if strings.TrimSpace(string(exit)) == "0" {
			out.State = "success"
		}
	case !errors.Is(err, fs.ErrNotExist):
		return nil, err
	case busy:
		out.State = "running"
	default:
		out.State = "error"
	}
	return &out, nil
}

func running() bool {
	stdout, _, _ := system.Exec(nil, "systemctl", "is-active", unit)
	return slices.Contains([]string{"active", "activating", "deactivating"}, strings.TrimSpace(stdout))
}

func Status(*protocol.Request) (any, error) {
	mu.Lock()
	defer mu.Unlock()
	out := status{Version: Version, Supported: supported()}
	if !out.Supported {
		return out, nil
	}
	if newer(latest.version, Version) {
		version := latest.version
		out.Next = &version
	}
	if !checkedAt.IsZero() {
		at := stamp(checkedAt)
		out.CheckedAt = &at
	}
	if failure != nil {
		message := failure.Error()
		out.Error = &message
	}
	var err error
	out.Job, err = last()
	return out, err
}

func Check(request *protocol.Request) (any, error) {
	if !supported() {
		return nil, errNotRelease
	}
	_, _ = check() // l'errore è nello stato
	return Status(request)
}

var errNotRelease = errors.New("questa copia di Nyra non viene da una release: si aggiorna da dove è stata compilata")

// Install avvia l'aggiornamento all'ultima versione e ritorna subito.
func Install(*protocol.Request) (any, error) {
	if !supported() {
		return nil, errNotRelease
	}
	found, err := check()
	if err != nil {
		return nil, err
	}
	if !newer(found.version, Version) {
		return nil, errors.New("Nyra è già aggiornata")
	}
	mu.Lock()
	defer mu.Unlock()
	if preparing || running() {
		return nil, errors.New("un aggiornamento di Nyra è già in corso")
	}
	if jobs.Active() > 0 {
		return nil, errors.New("un'altra operazione è in corso e verrebbe interrotta: riprova quando è finita")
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
	started := job{ID: rand.Text(), Version: found.version, State: "running", StartedAt: stamp(time.Now())}
	content, err := json.Marshal(started)
	if err == nil {
		err = system.WriteAtomic(file("job.json"), content, 0o600)
	}
	if err != nil {
		output.Close()
		return nil, err
	}
	preparing = true
	go func() {
		defer output.Close()
		code := 0
		if err := replace(found, output); err != nil {
			code = 1
			_, _ = output.WriteString("ERRORE: " + err.Error() + "\n")
		}
		mu.Lock()
		defer mu.Unlock()
		preparing = false
		if code != 0 { // altrimenti lo scrive il servizio, quando finisce
			_ = system.WriteAtomic(file("exit"), []byte(strconv.Itoa(code)), 0o600)
		}
	}()
	return jobs.StartResult{JobID: started.ID}, nil
}

// replace torna appena parte il servizio che cambia versione.
func replace(r release, output *os.File) error {
	_, _ = output.WriteString("==> scarico e verifico Nyra " + r.version + "\n")
	next := installed + ".new"
	if err := obtain(base(), r, next); err != nil {
		return err
	}
	// un servizio a sé: quello dell'agent si ferma, con tutti i suoi processi
	command := exec.Command("systemd-run", "--quiet", "--collect", "--unit="+unit, "--setenv=LC_ALL=C.UTF-8",
		"/bin/bash", "-c", `bash "$1/setup.sh" >>"$2/log" 2>&1; echo $? >"$2/exit.tmp" && mv "$2/exit.tmp" "$2/exit"`,
		"nyra-self-update", next, dir())
	if text, err := command.CombinedOutput(); err != nil {
		return errors.New(cmp.Or(strings.TrimSpace(string(text)), err.Error()))
	}
	return nil
}

func Job(request *protocol.Request) (any, error) {
	mu.Lock()
	defer mu.Unlock()
	current, err := last()
	if err != nil {
		return nil, err
	}
	if current == nil || current.ID != request.Operation.Payload.String("jobId") {
		return nil, errors.New("job non trovato (ne è partito un altro)")
	}
	content, err := os.Open(file("log"))
	if err != nil {
		return nil, err
	}
	defer content.Close()
	text, err := system.LastLines(content, 2000)
	if err != nil {
		return nil, err
	}
	out := jobs.Status{ID: current.ID, State: current.State, Log: text, StartedAt: current.StartedAt, FinishedAt: current.FinishedAt}
	if current.State == "error" {
		message := "aggiornamento non riuscito: il motivo è nel log"
		out.Error = &message
	}
	return out, nil
}
