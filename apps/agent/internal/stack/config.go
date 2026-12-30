package stack

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"slices"
	"strings"
	"time"

	"nyra/agent/internal/jobs"
	"nyra/agent/internal/protocol"
	"nyra/agent/internal/system"
)

// I file di configurazione delle app si modificano dal pannello. La nuova
// versione vale solo se l'app la accetta: altrimenti torna quella di prima.

// Configuring esegue le modifiche ai web server e a PHP. La imposta il modulo
// dei siti, che scrive e verifica le stesse configurazioni.
var Configuring = func(run func() error) error { return run() }

type configFile struct {
	Name     string  `json:"name"`
	Path     string  `json:"path"`
	Content  string  `json:"content"`
	Version  string  `json:"version"`
	Previous *string `json:"previous"`
}

func configVersion(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

// warningPrefix fa riconoscere al pannello gli avvisi nel log del job.
const warningPrefix = "attenzione: "

// previousConfig è una copia del file com'era prima dell'ultima modifica.
func previousConfig(p paths, name string) string { return p.config(name) + ".previous" }

func configurable(request *protocol.Request) (*recipe, *Instance, error) {
	b, err := current()
	if err != nil {
		return nil, nil, err
	}
	instance, err := requested(b, request)
	if err != nil {
		return nil, nil, err
	}
	if !instance.Installed {
		return nil, nil, fmt.Errorf("%s non è installato", instance.Name)
	}
	return recipeOf(request), instance, nil
}

func readConfig(p paths, name string) ([]byte, error) {
	content, err := os.ReadFile(p.config(name))
	if errors.Is(err, fs.ErrNotExist) && Simulated() {
		return []byte("# Configurazione simulata\n"), nil
	}
	return content, err
}

func ReadConfig(request *protocol.Request) (any, error) {
	app, instance, err := configurable(request)
	if err != nil {
		return nil, err
	}
	p, out := pathsOf(*instance), []configFile{}
	for _, name := range app.editable {
		content, err := readConfig(p, name)
		if err != nil {
			return nil, err
		}
		file := configFile{Name: name, Path: p.config(name), Content: string(content), Version: configVersion(content)}
		if previous, err := os.ReadFile(previousConfig(p, name)); err == nil {
			text := string(previous)
			file.Previous = &text
		}
		out = append(out, file)
	}
	return map[string]any{"files": out}, nil
}

// CleanConfig toglie i ritorni a capo di Windows e chiude l'ultima riga.
func CleanConfig(content string) (string, error) {
	content = strings.ReplaceAll(content, "\r\n", "\n")
	if strings.ContainsAny(content, "\x00\r") {
		return "", errors.New("il testo contiene caratteri non validi")
	}
	if content != "" && !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	return content, nil
}

// includesSites: il file richiama le configurazioni dei siti scritte da Nyra.
func includesSites(p paths, content string) bool {
	for line := range strings.Lines(content) {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "#") && !strings.HasPrefix(line, ";") && strings.Contains(line, p.config("sites")) {
			return true
		}
	}
	return false
}

func WriteConfig(request *protocol.Request) (any, error) {
	app, instance, err := configurable(request)
	if err != nil {
		return nil, err
	}
	payload := request.Operation.Payload
	name := payload.String("name")
	if !slices.Contains(app.editable, name) {
		return nil, fmt.Errorf("%s non ha un file %s da modificare", instance.Name, name)
	}
	content, err := CleanConfig(payload.String("content"))
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(content) == "" {
		return nil, errors.New("il file è vuoto: l'app non partirebbe")
	}
	p := pathsOf(*instance)
	old, err := readConfig(p, name)
	if err != nil {
		return nil, err
	}
	if configVersion(old) != payload.String("version") {
		return nil, errors.New("il file è cambiato da quando l'hai aperto: copia le tue modifiche, riaprilo e riprova")
	}
	if includesSites(p, string(old)) && !includesSites(p, content) {
		return nil, fmt.Errorf("manca la riga che include %s…: senza, tutti i siti smetterebbero di funzionare", p.config("sites"))
	}
	return startConfig(app, *instance, name, string(old), content)
}

func startConfig(app *recipe, i Instance, name, old, content string) (any, error) {
	apply := func(logLine func(string)) error { return applyConfig(app, i, name, old, content, logLine) }
	return StartJob(i, "config", []jobs.Step{step("applico "+name+" di "+i.Name, func(logLine func(string)) error {
		if app.Category == "database" {
			return apply(logLine)
		}
		return Configuring(func() error { return apply(logLine) })
	})}, nil)
}

func applyConfig(app *recipe, i Instance, name, old, content string, logLine func(string)) error {
	if old == content {
		logLine("nessuna modifica")
		return nil
	}
	p := pathsOf(i)
	if Simulated() {
		if err := os.MkdirAll(p.etc(), 0o755); err != nil {
			return err
		}
		if strings.Contains(content, "configurazione-errata") { // per provare l'interfaccia
			return errors.New("la configurazione non è valida (simulato)")
		}
		return errors.Join(os.WriteFile(previousConfig(p, name), []byte(old), 0o600), os.WriteFile(p.config(name), []byte(content), 0o644))
	}
	// può contenere una password: la legge solo root
	if err := system.WriteAtomic(previousConfig(p, name), []byte(old), 0o600); err != nil {
		return err
	}
	if err := writeConfig(app, p, name, content); err != nil {
		return err
	}
	state := serviceState(p.service())
	err := activateConfig(app, i, state, logLine)
	if err == nil {
		return nil
	}
	logLine("rimetto la configurazione di prima")
	if undo := writeConfig(app, p, name, old); undo != nil {
		return errors.Join(err, undo)
	}
	// se era già fermo per un errore, con quella di prima non ripartirebbe
	if state == "active" && serviceUnsettled(app, p) {
		system.Exec(nil, "systemctl", "reset-failed", p.service())
		if undo := i.Service("restart"); undo != nil {
			log.Printf("cannot restart %s with its previous configuration: %v", i.ID, undo)
			return errors.Join(err, fmt.Errorf("e il servizio non è ripartito: %w", undo))
		}
		logLine(i.Name + " è di nuovo in funzione con la configurazione di prima")
	}
	return fmt.Errorf("la modifica non è stata applicata, resta la configurazione di prima: %w", err)
}

// serviceUnsettled: dopo il tentativo il servizio va riportato alla
// configurazione di prima. I database si fermano sempre; un web server che ha
// solo rifiutato la verifica è rimasto com'era.
func serviceUnsettled(app *recipe, p paths) bool {
	return app.test == nil || serviceState(p.service()) != "active"
}

// activateConfig fa usare al servizio la configurazione appena scritta.
func activateConfig(app *recipe, i Instance, state string, logLine func(string)) error {
	p := pathsOf(i)
	if app.test != nil {
		output, err := i.check()
		if err != nil {
			return err
		}
		if strings.Contains(output, "'{' and '}' do not match") {
			// per OpenLiteSpeed è solo un avviso, e salta il resto del file
			return errors.New("una parentesi graffa non è chiusa:\n" + output)
		}
		logLine("la configurazione è valida")
		for line := range strings.Lines(output) {
			if strings.Contains(strings.ToLower(line), "warn") {
				logLine(warningPrefix + strings.TrimSpace(line))
			}
		}
	}
	if app.unit == nil { // i siti che lo usano li riavvia Configuring
		return nil
	}
	if state == "inactive" {
		if app.test == nil {
			logLine("il servizio è fermo: la configurazione non è stata verificata e varrà al prossimo avvio")
		} else {
			logLine("il servizio è fermo: la configurazione varrà al prossimo avvio")
		}
		return nil
	}
	var err error
	if app.test != nil && state == "active" {
		err = i.Reload()
	} else {
		logLine("riavvio " + i.Name)
		// i tentativi falliti di prima non devono contare
		system.Exec(nil, "systemctl", "reset-failed", p.service())
		err = i.Service("restart")
	}
	if err == nil {
		err = staysActive(p)
	}
	if err != nil {
		explain(p, logLine)
		return err
	}
	logLine(i.Name + " usa la nuova configurazione")
	return nil
}

// staysActive: alcuni programmi si fermano subito dopo l'avvio, altri impiegano
// qualche secondo a rileggere la configurazione.
func staysActive(p paths) error {
	time.Sleep(2 * time.Second)
	for range 20 {
		switch state := serviceState(p.service()); state {
		case "active":
			return nil
		case "failed", "inactive":
			return fmt.Errorf("il servizio non è rimasto attivo (%s)", state)
		}
		time.Sleep(500 * time.Millisecond)
	}
	return errors.New("il servizio non è tornato pronto")
}
