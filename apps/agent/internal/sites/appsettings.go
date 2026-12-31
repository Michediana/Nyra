package sites

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"nyra/agent/internal/protocol"
	"nyra/agent/internal/stack"
	"nyra/agent/internal/system"
)

// appSettings sono le scelte su un'app Node.js e quale delle sue due copie
// riceve le richieste: vedi restart.go.
type appSettings struct {
	Slot int `json:"slot"`
	// SparePort è la porta dell'altra copia, nil finché non serve
	SparePort *int `json:"sparePort,omitempty"`
	// Simple: si riavvia fermandola, invece di affiancarle una copia nuova
	Simple   bool `json:"simpleRestart,omitempty"`
	MemoryMB *int `json:"memoryMb,omitempty"`
	Stopped  bool `json:"stopped,omitempty"`
}

// appSettings è una copia: le modifiche vanno rimesse in r.App.
func (r *record) appSettings() appSettings {
	if r.App == nil {
		return appSettings{}
	}
	return *r.App
}

// memoryLimit è vuoto se l'app può usare tutta la RAM.
func (r *record) memoryLimit() string {
	if limit := r.appSettings().MemoryMB; limit != nil {
		return fmt.Sprintf("%dM", *limit)
	}
	return ""
}

type envVariable struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// appEnv sono le variabili d'ambiente scelte nel pannello. Contengono password:
// stanno in un file che legge solo root, non in site.json né nel servizio.
type appEnv []envVariable

func (r *record) envStore() string { return filepath.Join(siteDir(r.Domain), "app-env.json") }

// envFile è quello che systemd dà a questa copia: ognuna ha il suo, così quella
// accesa conserva le variabili con cui è partita.
func (r *record) envFile() string {
	return filepath.Join(siteDir(r.Domain), fmt.Sprintf("app-%d.env", r.appSettings().Slot+1))
}

func (r *record) readEnv() appEnv {
	out := appEnv{}
	if r.Kind != "node" {
		return out
	}
	if content, err := os.ReadFile(r.envStore()); err == nil {
		_ = json.Unmarshal(content, &out)
	}
	return out
}

func (r *record) writeEnv(env appEnv) error {
	if len(env) == 0 {
		return remove(r.envStore())
	}
	content, err := json.MarshalIndent(env, "", "  ")
	if err != nil {
		return err
	}
	return system.WriteAtomic(r.envStore(), content, 0o600)
}

// systemd tra virgolette toglie il significato solo a questi, e tiene gli a capo.
var envQuote = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "`", "\\`", `$`, `\$`)

func (env appEnv) file() string {
	var out strings.Builder
	for _, item := range env {
		fmt.Fprintf(&out, "%s=\"%s\"\n", item.Name, envQuote.Replace(item.Value))
	}
	return out.String()
}

// exports le dà agli script: a una build spesso servono. Con NODE_ENV=production
// npm non installerebbe ciò che serve a compilare.
func (env appEnv) exports() string {
	var out strings.Builder
	for _, item := range env {
		if item.Name != "NODE_ENV" {
			fmt.Fprintf(&out, "export %s=%s\n", item.Name, quote(item.Value))
		}
	}
	return out.String()
}

var variableName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// reservedEnv le decide Nyra: da queste dipende che l'app sia raggiungibile.
var reservedEnv = []string{"PORT", "HOST", "HOSTNAME", "HOME", "TMPDIR", "PATH"}

func (env appEnv) check() error {
	seen := map[string]bool{}
	for _, item := range env {
		switch {
		case !variableName.MatchString(item.Name):
			return fmt.Errorf("%q non è un nome valido: usa lettere, cifre e _, senza iniziare con una cifra", item.Name)
		case slices.Contains(reservedEnv, item.Name):
			return fmt.Errorf("%s la imposta Nyra: toglila dall'elenco", item.Name)
		case seen[item.Name]:
			return fmt.Errorf("%s compare due volte", item.Name)
		case strings.ContainsFunc(item.Value, func(c rune) bool { return c < ' ' && c != '\n' && c != '\t' || c == 0x7f }):
			return fmt.Errorf("il valore di %s contiene caratteri non validi", item.Name)
		}
		seen[item.Name] = true
	}
	return nil
}

func ReadApp(request *protocol.Request) (any, error) {
	r, err := readApp(request.Operation.Payload.String("domain"))
	if err != nil {
		return nil, err
	}
	app := r.appSettings()
	return struct {
		SimpleRestart bool     `json:"simpleRestart"`
		MemoryMB      *int     `json:"memoryMb"`
		Env           appEnv   `json:"env"`
		Reserved      []string `json:"reserved"`
	}{app.Simple, app.MemoryMB, r.readEnv(), reservedEnv}, nil
}

func WriteApp(request *protocol.Request) (any, error) {
	payload := request.Operation.Payload
	out, err := writeApp(payload)
	if err != nil {
		return nil, err
	}
	return out.withRestart(payload.String("domain")), nil
}

func writeApp(payload protocol.Object) (mutateResult, error) {
	env := appEnv{}
	content, err := json.Marshal(payload["env"])
	if err != nil {
		return mutateResult{}, err
	}
	if err := errors.Join(json.Unmarshal(content, &env), env.check()); err != nil {
		return mutateResult{}, err
	}
	mu.Lock()
	defer mu.Unlock()
	r, err := readApp(payload.String("domain"))
	if err != nil {
		return mutateResult{}, err
	}
	app := r.appSettings()
	app.Simple, app.MemoryMB = payload.Bool("simpleRestart", false), payload.OptionalInt("memoryMb")
	r.App = &app
	if err := errors.Join(r.writeEnv(env), r.saveSettings()); err != nil {
		return mutateResult{}, err
	}
	warning, err := r.syncApp()
	return result(warning), errors.Join(err, r.syncCron()) // il cron usa le stesse variabili
}

// PowerApp accende o ferma l'app. Il sito resta attivo: da ferma i visitatori
// ricevono un errore.
func PowerApp(request *protocol.Request) (any, error) {
	mu.Lock()
	defer mu.Unlock()
	r, err := readApp(request.Operation.Payload.String("domain"))
	if err != nil {
		return nil, err
	}
	running := request.Operation.Payload.Bool("running", true)
	if running && !isEnabled(r.Domain) {
		return nil, errors.New("il sito è disabilitato: abilitalo per avviare l'app")
	}
	app := r.appSettings()
	app.Stopped = !running
	r.App = &app
	if err := r.saveSettings(); err != nil {
		return nil, err
	}
	warning, err := r.syncApp()
	if err != nil {
		return nil, err
	}
	return result(warning), nil
}

type appStatus struct {
	State       string       `json:"state"`
	Stopped     bool         `json:"stopped"`
	MemoryBytes *int64       `json:"memoryBytes"`
	MemoryMB    *int         `json:"memoryMb"`
	StartedAt   *string      `json:"startedAt"`
	Restarts    int64        `json:"restarts"`
	Failure     *string      `json:"failure"`
	Restarting  bool         `json:"restarting"`
	LastRestart *lastRestart `json:"lastRestart"`
	Project     *project     `json:"project"`
}

// AppStatus non prende il blocco dei siti: il pannello lo chiede spesso.
func AppStatus(request *protocol.Request) (any, error) {
	r, err := readApp(request.Operation.Payload.String("domain"))
	if err != nil {
		return nil, err
	}
	app := r.appSettings()
	out := appStatus{State: "inactive", Stopped: app.Stopped, MemoryMB: app.MemoryMB, Project: r.project()}
	out.Restarting, out.LastRestart = restarts.status(r.Domain)
	if !r.runsApp() {
		return out, nil
	}
	out.State = appStates([]string{r.service()})[0]
	running := stack.RunningService(r.service())
	out.MemoryBytes, out.StartedAt, out.Restarts = running.Memory, running.StartedAt, running.Restarts
	if running.Failure != "" {
		out.Failure = &running.Failure
	}
	return out, nil
}
