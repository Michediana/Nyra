package stack

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"nyra/agent/internal/system"
)

// Ciò che serve al modulo dei siti: quali web server e versioni di PHP ci sono,
// dove scrivere i vhost, come verificarli e ricaricarli.

// InUse elenca i siti che si fermerebbero togliendo l'app. La imposta il
// modulo dei siti, che dipende da questo.
var InUse = func(app, series string) []string { return nil }

// Upgraded viene chiamata dopo l'aggiornamento di un programma che non è un
// servizio, per riavviare chi lo usa. La imposta il modulo dei siti.
var Upgraded = func(app, series string, logLine func(string)) {}

// FirstStart viene chiamata prima del primo avvio di nginx, che può trovare siti
// già preparati. La imposta il modulo dei siti.
var FirstStart = func(server Instance, logLine func(string)) {}

// Nginx è l'nginx di Nyra anche se non è installato: i percorsi non cambiano.
func Nginx() Instance { return newInstance(nginx, "", 0) }

// Installed legge i file dell'istanza, senza interrogare systemd. È nil se
// l'app non è installata; series è ignorata per le app con una sola versione.
func Installed(app, series string) (*Instance, error) {
	instance, err := load(recipeByID(app), series)
	if err != nil || instance == nil || !instance.Installed {
		return nil, err
	}
	return instance, nil
}

// Series elenca le serie installate di un'app, dalla più recente.
func Series(app string) ([]string, error) {
	files, err := filepath.Glob(paths{app: app, series: "*"}.record())
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, file := range files {
		instance, err := Installed(app, filepath.Base(filepath.Dir(file)))
		if err != nil {
			return nil, err
		}
		if instance != nil {
			out = append(out, instance.Series)
		}
	}
	slices.SortFunc(out, func(a, b string) int { return compare(b, a) })
	return out, nil
}

// load legge un'istanza da instance.json; nil se non c'è.
func load(app *recipe, series string) (*Instance, error) {
	file := place(app, series, 0).record()
	content, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var saved record
	if err := json.Unmarshal(content, &saved); err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	instance := newInstance(app, saved.Version, saved.Port)
	instance.Extensions = append(instance.Extensions, saved.Extensions...)
	_, err = os.Stat(pathsOf(instance).current())
	instance.Installed = err == nil
	return &instance, nil
}

// Program è un percorso dentro il programma, Config un file di configurazione,
// Data un file dei dati, Log un file nella cartella dei log.
func (i Instance) Program(name string) string { return filepath.Join(pathsOf(i).current(), name) }
func (i Instance) Config(name string) string  { return pathsOf(i).config(name) }
func (i Instance) Data(name string) string    { return filepath.Join(pathsOf(i).data(), name) }
func (i Instance) Log(name string) string     { return filepath.Join(pathsOf(i).logs(), name) }

// Service avvia o ferma il servizio.
func (i Instance) Service(action string) error { return linux{}.service(i, action) }

// PHPScanDir contiene la configurazione delle estensioni di PHP.
func (i Instance) PHPScanDir() string { return phpScanDir(pathsOf(i)) }

// SiteSocket è il socket su cui PHP risponde per il sito di quell'utente.
func (i Instance) SiteSocket(user string) string {
	return filepath.Join(pathsOf(i).runtime(), user+".sock")
}

// EnsureUser crea un utente di sistema senza accesso, se non c'è già.
func EnsureUser(name string) error { return ensureUser(name) }

// Test verifica la configurazione.
func (i Instance) Test() error {
	_, err := i.check()
	return err
}

// check restituisce anche ciò che il programma ha scritto: una configurazione
// accettata può avere degli avvisi.
func (i Instance) check() (output string, err error) {
	args := recipeByID(i.App).test(pathsOf(i))
	stdout, stderr, err := system.Exec(nil, args[0], args[1:]...)
	output = strings.TrimSpace(stdout + stderr)
	if err != nil && output != "" {
		err = errors.New(output)
	}
	return output, err
}

// Reload rilegge la configurazione senza interrompere le richieste in corso.
// Ritorna quando la nuova configurazione è attiva, se il programma lo permette:
// un reload chiesto mentre il precedente è in corso andrebbe perso.
func (i Instance) Reload() error {
	p, ready := pathsOf(i), recipeByID(i.App).ready
	if ready == nil || serviceState(p.service()) != "active" {
		return linux{}.service(i, "reload")
	}
	old, err := awaitReady(ready, p, "")
	if err != nil {
		return err
	}
	if err := (linux{}).service(i, "reload"); err != nil {
		return err
	}
	_, err = awaitReady(ready, p, old)
	return err
}

// awaitReady aspetta un processo pronto diverso da old.
func awaitReady(ready func(paths) string, p paths, old string) (string, error) {
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if pid := ready(p); pid != "" && pid != old {
			return pid, nil
		}
	}
	return "", errors.New("il server non è tornato pronto entro 30 secondi")
}
