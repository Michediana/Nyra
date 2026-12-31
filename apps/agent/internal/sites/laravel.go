package sites

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"nyra/agent/internal/jobs"
	"nyra/agent/internal/protocol"
	"nyra/agent/internal/stack"
	"nyra/agent/internal/system"
)

// La scheda Laravel di un sito PHP. Ciò che si può leggere dai file lo legge
// l'agent; il resto lo fa Artisan, con l'utente del sito e le stesse protezioni
// degli script di deploy. Le attività pianificate e le code sono in laravelunits.go.

// quickLaravel è quanto può durare un comando mentre il pannello aspetta: si
// arrende dopo 30 secondi.
const quickLaravel = 20 * time.Second

// laravelProblem dice perché il sito non può usare la scheda, vuoto se può.
func (r *record) laravelProblem() string {
	switch {
	case r.Kind != "php":
		return "Laravel richiede un sito PHP."
	case r.User == "" || stack.Simulated():
		return "Serve l'nginx installato dall'App Store di Nyra."
	}
	return ""
}

// laravelDir trova la cartella del progetto. Prima quella che lo scheduler o le
// code stanno già usando, poi quella che contiene la cartella pubblica: può essere
// un collegamento, come in "current/public".
func (r *record) laravelDir() (dir string, found bool) {
	root, err := os.OpenRoot(r.Root)
	if err != nil {
		return "", false
	}
	defer root.Close()
	candidates := []string{}
	if r.Laravel.active() {
		candidates = append(candidates, r.Laravel.Path)
	}
	if path.Base(r.PublicDir) == "public" {
		candidates = append(candidates, strings.Trim(strings.TrimSuffix(r.PublicDir, "public"), "/"))
	}
	projects, _ := r.composerProjects()
	for _, project := range projects {
		candidates = append(candidates, project.Path)
	}
	for _, dir := range candidates {
		if requires(root, dir, "laravel/framework") && isRegular(root, path.Join(dir, "artisan")) {
			return dir, true
		}
	}
	return "", false
}

func isRegular(root *os.Root, name string) bool {
	info, err := root.Stat(name)
	return err == nil && info.Mode().IsRegular()
}

// requires: il composer.json della cartella chiede quel pacchetto.
func requires(root *os.Root, dir, name string) bool {
	content, err := readSmall(root, path.Join(dir, "composer.json"))
	if err != nil {
		return false
	}
	var parsed struct {
		Require map[string]json.RawMessage `json:"require"`
	}
	return json.Unmarshal(content, &parsed) == nil && parsed.Require[name] != nil
}

// laravelProject è il sito con il suo progetto, per le operazioni che ne hanno bisogno.
func laravelProject(domain string) (r *record, dir string, err error) {
	if r = readRecord(domain); r == nil {
		return nil, "", errNotFound
	}
	if problem := r.laravelProblem(); problem != "" {
		return nil, "", errors.New(problem)
	}
	dir, found := r.laravelDir()
	if !found {
		return nil, "", errors.New("nella cartella del sito non c'è un progetto Laravel")
	}
	return r, dir, nil
}

// ---------------------------------------------------------------- lettura

var (
	laravelVersion = regexp.MustCompile(`const\s+VERSION\s*=\s*'([0-9A-Za-z.-]{1,30})'`)
	dotenvLine     = regexp.MustCompile(`(?m)^[ \t]*(?:export[ \t]+)?([A-Z][A-Z0-9_]*)[ \t]*=[ \t]*("[^"\r\n]*"|'[^'\r\n]*'|[^\r\n#]*)`)
)

// dotenv legge solo i valori semplici, che bastano per il riepilogo. Come in
// Laravel, di un nome ripetuto vale il primo.
func dotenv(content []byte) map[string]string {
	out := map[string]string{}
	for _, match := range dotenvLine.FindAllSubmatch(content, -1) {
		name := string(match[1])
		if _, found := out[name]; !found {
			out[name] = strings.Trim(strings.TrimSpace(string(match[2])), `"'`)
		}
	}
	return out
}

type laravelMaintenance struct {
	Supported bool    `json:"supported"`
	Enabled   bool    `json:"enabled"`
	Secret    *string `json:"secret"`
}

func readMaintenance(root *os.Root, dir string, env map[string]string) laravelMaintenance {
	driver := env["APP_MAINTENANCE_DRIVER"]
	out := laravelMaintenance{Supported: driver == "" || driver == "file"}
	content, err := readSmall(root, path.Join(dir, "storage/framework/down"))
	if !out.Supported || err != nil {
		return out
	}
	out.Enabled = true
	var down struct {
		Secret *string `json:"secret"`
	}
	if json.Unmarshal(content, &down) == nil && down.Secret != nil && *down.Secret != "" {
		out.Secret = down.Secret
	}
	return out
}

func readVersion(root *os.Root, dir string) string {
	content, err := readSmall(root, path.Join(dir, "vendor/laravel/framework/src/Illuminate/Foundation/Application.php"))
	if err != nil {
		return ""
	}
	if match := laravelVersion.FindSubmatch(content); match != nil {
		return string(match[1])
	}
	return ""
}

func ReadLaravel(request *protocol.Request) (any, error) {
	r := readRecord(request.Operation.Payload.String("domain"))
	if r == nil {
		return nil, errNotFound
	}
	type environment struct {
		Exists          bool   `json:"exists"`
		Name            string `json:"name"`
		Debug           bool   `json:"debug"`
		Key             bool   `json:"key"`
		QueueConnection string `json:"queueConnection"`
	}
	type assets struct {
		Install   string `json:"install"`
		Build     string `json:"build"`
		Installed bool   `json:"installed"`
	}
	type result struct {
		Problem      *string            `json:"problem"`
		Path         *string            `json:"path"`
		Version      *string            `json:"version"`
		PHP          *string            `json:"phpVersion"`
		Env          environment        `json:"env"`
		ConfigCached bool               `json:"configCached"`
		Maintenance  laravelMaintenance `json:"maintenance"`
		Horizon      bool               `json:"horizon"`
		Assets       *assets            `json:"assets"`
		Scheduler    schedulerStatus    `json:"scheduler"`
		Queue        queueStatus        `json:"queue"`
		JobID        *string            `json:"jobId"`
	}
	out := result{PHP: r.PHPVersion, Queue: queueStatus{laravelQueue: r.laravelSettings().Queue, State: "stopped"}}
	if problem := r.laravelProblem(); problem != "" {
		out.Problem = &problem
		return out, nil
	}
	out.Scheduler, out.Queue = r.laravelStatus()
	out.JobID = laravelJobs.running(r.Domain)
	dir, found := r.laravelDir()
	if !found {
		return out, nil
	}
	root, err := os.OpenRoot(r.Root)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	out.Path = &dir
	if version := readVersion(root, dir); version != "" {
		out.Version = &version
	}
	content, err := readSmall(root, path.Join(dir, ".env"))
	env := dotenv(content)
	debug := strings.ToLower(env["APP_DEBUG"])
	out.Env = environment{err == nil, env["APP_ENV"], debug == "true" || debug == "(true)" || debug == "1", env["APP_KEY"] != "", env["QUEUE_CONNECTION"]}
	out.ConfigCached = isRegular(root, path.Join(dir, "bootstrap/cache/config.php"))
	out.Maintenance = readMaintenance(root, dir, env)
	if request.Identity.Role == "viewer" {
		out.Maintenance.Secret = nil
	}
	out.Horizon = requires(root, dir, "laravel/horizon")
	if p := r.projectIn(dir); p != nil && p.Build != nil {
		out.Assets = &assets{p.Install, *p.Build, p.Installed}
	}
	return out, nil
}

// ----------------------------------------------------------------- comandi

type laravelMeta struct {
	Domain  string `json:"domain"`
	Task    string `json:"task"`
	Command string `json:"command"`
	unit    string // servizio che lo esegue
}

// siteJobs ha un esecutore per sito: un comando lungo non ferma gli altri siti.
type siteJobs struct {
	mu      sync.Mutex
	runners map[string]*jobs.Runner[laravelMeta]
}

var laravelJobs = siteJobs{runners: map[string]*jobs.Runner[laravelMeta]{}}

func (s *siteJobs) of(domain string) *jobs.Runner[laravelMeta] {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.runners[domain] == nil {
		s.runners[domain] = jobs.NewRunner[laravelMeta]("su questo sito è già in corso un comando: attendi che finisca o interrompilo")
	}
	return s.runners[domain]
}

func (s *siteJobs) get(id string) (jobs.Status, laravelMeta, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, runner := range s.runners {
		if status, meta, err := runner.Get(id); err == nil {
			return status, meta, nil
		}
	}
	return jobs.Status{}, laravelMeta{}, errors.New("comando non trovato (potrebbe essere scaduto)")
}

func (s *siteJobs) running(domain string) *string {
	if id, _, ok := s.of(domain).Running(); ok {
		return &id
	}
	return nil
}

// stop interrompe ciò che gira su un sito che sta per sparire.
func (s *siteJobs) stop(domain string) {
	if _, meta, ok := s.of(domain).Running(); ok {
		system.Exec(nil, "systemctl", "stop", meta.unit)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.runners, domain)
}

// RunLaravel avvia un comando Artisan o la compilazione degli asset. Artisan
// può eseguire qualsiasi codice: come il terminale, è per gli admin.
func RunLaravel(request *protocol.Request) (any, error) {
	payload := request.Operation.Payload
	r, dir, err := laravelProject(payload.String("domain"))
	if err != nil {
		return nil, err
	}
	meta := laravelMeta{Domain: r.Domain, Task: payload.String("task"), unit: gitUnitName()}
	commands := []string{}
	if meta.Task == "assets" {
		p := r.projectIn(dir)
		if p == nil || p.Build == nil {
			return nil, errors.New("nel package.json del progetto non c'è uno script build")
		}
		commands = append(commands, p.Install, *p.Build)
		meta.Command = *p.Build
	} else {
		if command := payload.OptionalString("command"); command != nil {
			meta.Command = strings.TrimSpace(*command)
		}
		if meta.Command == "" {
			return nil, errors.New("scrivi un comando")
		}
		// le opzioni prima del comando: dopo potrebbero finire tra i suoi argomenti
		commands = append(commands, "php artisan --no-interaction --no-ansi "+meta.Command)
	}
	steps := []jobs.Step{{Label: "preparo i comandi", Run: func(func(string)) error {
		if err := r.prepareTools(); err != nil {
			return err
		}
		if meta.Task == "assets" && !exists(filepath.Join(cliDir(r.User), "bin", "npm")) {
			return errors.New("Node.js non è installato: installalo dall'App Store")
		}
		return nil
	}}}
	for _, command := range commands {
		steps = append(steps, jobs.Step{Label: command, Run: func(logLine func(string)) error {
			unit := r.laravelUnit(dir)
			unit.name, unit.description, unit.timeout = meta.unit, "Laravel di "+r.Domain+" (Nyra)", scriptTimeout
			unit.script = "exec 2>&1\n" + command
			output := &lineWriter{line: logLine}
			cmd := unit.command()
			cmd.Stdout, cmd.Stderr = output, output
			err := cmd.Run()
			output.flush()
			if err != nil {
				return errors.New("il comando non è riuscito o è stato interrotto: il motivo è nel log")
			}
			return nil
		}})
	}
	return start(laravelJobs.of(r.Domain).Start(meta, steps, nil))
}

func (r *record) laravelUnit(dir string) gitUnit {
	unit := r.gitUnit()
	unit.tools, unit.folder = cliDir(r.User), filepath.Join(r.Root, filepath.FromSlash(dir))
	return unit
}

func LaravelJob(request *protocol.Request) (any, error) {
	status, meta, err := laravelJobs.get(request.Operation.Payload.String("jobId"))
	if err != nil {
		return nil, err
	}
	return struct {
		jobs.Status
		laravelMeta
	}{status, meta}, nil
}

func CancelLaravel(request *protocol.Request) (any, error) {
	status, meta, err := laravelJobs.get(request.Operation.Payload.String("jobId"))
	if err != nil {
		return nil, err
	}
	if status.State != "running" {
		return nil, errors.New("il comando è già finito")
	}
	return nil, systemctl("stop", meta.unit)
}

// libraryNotice è un avviso innocuo del sistema, a ogni avvio di PHP.
var libraryNotice = regexp.MustCompile(`(?m)^.*: no version information available \(required by .*\n?`)

var errLaravel = errors.New("il comando non è riuscito")

// quick esegue uno script nel progetto e aspetta il risultato. Non va chiamata
// tenendo mu.
func (r *record) quick(dir, script string, timeout time.Duration) (stdout string, err error) {
	return r.quickAs("Laravel", dir, script, timeout)
}

func (r *record) quickAs(tool, dir, script string, timeout time.Duration) (stdout string, err error) {
	if err := r.prepareTools(); err != nil {
		return "", err
	}
	unit := r.laravelUnit(dir)
	unit.name, unit.description, unit.timeout = gitUnitName(), tool+" di "+r.Domain+" (Nyra)", timeout
	unit.env = []string{"COLUMNS=110"} // altrimenti Artisan tronca a 80 caratteri
	unit.script = script
	messages := &tailBuffer{}
	stdout, err = unit.run(messages)
	if err == nil || errors.Is(err, errGitTimeout) {
		return stdout, err
	}
	// Artisan scrive gli errori un po' in uno e un po' nell'altro
	text := strings.TrimSpace(libraryNotice.ReplaceAllString(stdout+"\n"+string(messages.data), ""))
	if len(text) > 2000 {
		text = "…" + strings.ToValidUTF8(text[len(text)-2000:], "")
	}
	if text == "" {
		return stdout, errLaravel
	}
	return stdout, fmt.Errorf("%w:\n%s", errLaravel, text)
}

// tailBuffer tiene la fine di un output.
type tailBuffer struct{ data []byte }

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.data = append(t.data, p...)
	if excess := len(t.data) - 64<<10; excess > 0 {
		t.data = append([]byte(nil), t.data[excess:]...)
	}
	return len(p), nil
}

// LaravelCommands elenca i comandi del progetto, compresi quelli scritti dal sito.
func LaravelCommands(request *protocol.Request) (any, error) {
	r, dir, err := laravelProject(request.Operation.Payload.String("domain"))
	if err != nil {
		return nil, err
	}
	stdout, err := r.quick(dir, "php artisan list --format=json --no-ansi", quickLaravel)
	if err != nil {
		return nil, err
	}
	commands, err := parseCommands(stdout)
	if err != nil {
		return nil, err
	}
	return map[string]any{"commands": commands}, nil
}

type laravelCommand struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Usage       string `json:"usage"`
}

func parseCommands(output string) ([]laravelCommand, error) {
	var parsed struct {
		Commands []struct {
			Name        string   `json:"name"`
			Description string   `json:"description"`
			Usage       []string `json:"usage"`
			Hidden      bool     `json:"hidden"`
		} `json:"commands"`
	}
	// prima del JSON può esserci un avviso di PHP
	if start := strings.Index(output, `{"`); start < 0 || json.NewDecoder(strings.NewReader(output[start:])).Decode(&parsed) != nil {
		return nil, errors.New("Artisan non ha restituito l'elenco dei comandi")
	}
	out := []laravelCommand{}
	for _, command := range parsed.Commands {
		if command.Hidden || strings.HasPrefix(command.Name, "_") {
			continue
		}
		item := laravelCommand{Name: command.Name, Description: command.Description}
		if len(command.Usage) > 0 {
			item.Usage = command.Usage[0]
		}
		out = append(out, item)
	}
	return out, nil
}

// LaravelSchedule mostra le attività scritte nel codice.
func LaravelSchedule(request *protocol.Request) (any, error) {
	r, dir, err := laravelProject(request.Operation.Payload.String("domain"))
	if err != nil {
		return nil, err
	}
	stdout, err := r.quick(dir, "php artisan schedule:list --no-ansi", quickLaravel)
	if err != nil {
		return nil, err
	}
	return map[string]string{"schedule": strings.Trim(strings.ToValidUTF8(stdout, "�"), "\r\n")}, nil
}

// SetLaravelMaintenance chiude o riapre il sito ai visitatori. Il codice segreto
// permette a chi lo conosce di vederlo lo stesso.
func SetLaravelMaintenance(request *protocol.Request) (any, error) {
	payload := request.Operation.Payload
	r, dir, err := laravelProject(payload.String("domain"))
	if err != nil {
		return nil, err
	}
	command := "php artisan up --no-ansi"
	if payload.Bool("enabled", false) {
		command = "php artisan down --no-ansi --retry=60"
		root, err := os.OpenRoot(r.Root)
		if err != nil {
			return nil, err
		}
		major, _, _ := strings.Cut(readVersion(root, dir), ".")
		root.Close()
		if number, err := strconv.Atoi(major); err == nil && number >= 8 {
			command += " --secret=" + strings.ToLower(rand.Text())
		}
	}
	_, err = r.quick(dir, command, quickLaravel)
	return nil, err
}

// -------------------------------------------------------------------- .env

func envRevision(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

func readLaravelEnv(r *record, dir string) (content []byte, exists bool, err error) {
	root, err := os.OpenRoot(r.Root)
	if err != nil {
		return nil, false, err
	}
	defer root.Close()
	content, err = readSmall(root, path.Join(dir, ".env"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, errors.New("il file .env non si può leggere: è troppo grande, non è un file normale o porta fuori dal sito")
	}
	return content, true, nil
}

func ReadLaravelEnv(request *protocol.Request) (any, error) {
	r, dir, err := laravelProject(request.Operation.Payload.String("domain"))
	if err != nil {
		return nil, err
	}
	content, found, err := readLaravelEnv(r, dir)
	if err != nil {
		return nil, err
	}
	revision := envRevision(content)
	if !found {
		if root, err := os.OpenRoot(r.Root); err == nil {
			content, _ = readSmall(root, path.Join(dir, ".env.example"))
			root.Close()
		}
	}
	return map[string]any{"exists": found, "content": string(content), "revision": revision}, nil
}

// envInvalid precede il messaggio della libreria che legge .env.
const envInvalid = "NYRA_ENV_INVALID: "

// envSnippet è il pezzo del file che quella libreria mette nel messaggio: può
// essere una password, e gli errori finiscono nel registro delle operazioni.
var envSnippet = regexp.MustCompile(`(?s)\s+at \[.*\]`)

// envScript controlla il contenuto con la stessa libreria di Laravel e poi lo
// scrive con l'utente del sito. Non sostituisce il file, che può essere un
// collegamento e deve tenere i suoi permessi.
func envScript(content string) string {
	return `set -eu
umask 077
printf %s ` + quote(content) + ` >/tmp/nyra-env
if [ -f vendor/autoload.php ]; then
    status=0
    php -r ` + quote(`require "vendor/autoload.php";
if (method_exists("Dotenv\\Dotenv", "parse")) {
    try { Dotenv\Dotenv::parse(stream_get_contents(STDIN)); }
    catch (Dotenv\Exception\InvalidFileException $e) { fwrite(STDERR, "\n`+envInvalid+`".$e->getMessage()."\n"); exit(43); }
}`) + ` </tmp/nyra-env >/dev/null || status=$?
    [ "$status" != 43 ] || exit 1
fi
cat /tmp/nyra-env >.env
`
}

func WriteLaravelEnv(request *protocol.Request) (any, error) {
	payload := request.Operation.Payload
	r, dir, err := laravelProject(payload.String("domain"))
	if err != nil {
		return nil, err
	}
	current, _, err := readLaravelEnv(r, dir)
	if err != nil {
		return nil, err
	}
	if envRevision(current) != payload.String("revision") {
		return nil, errors.New("intanto il file .env è cambiato: ricaricalo e rifai le modifiche")
	}
	content := strings.ReplaceAll(payload.String("content"), "\r\n", "\n")
	if _, err := r.quick(dir, envScript(content), 10*time.Second); err != nil {
		if _, reason, found := strings.Cut(err.Error(), envInvalid); found {
			return nil, errors.New("il file .env non è valido e non è stato salvato: " + strings.TrimSpace(envSnippet.ReplaceAllString(reason, "")) +
				" Un valore con spazi va tra virgolette.")
		}
		// il messaggio di bash potrebbe citare il contenuto
		return nil, errors.New("il file .env non è stato salvato: controlla spazio su disco e permessi")
	}

	warning := ""
	if exists(filepath.Join(r.Root, filepath.FromSlash(dir), "bootstrap/cache/config.php")) {
		// finché c'è la cache Laravel non legge .env
		if _, err := r.quick(dir, "php artisan config:cache --no-ansi", 15*time.Second); err != nil {
			warning = "Il file è salvato, ma la cache della configurazione non si è rigenerata: " + err.Error()
		}
	}
	if err := restartWorker(r.Domain, func(string) {}); err != nil {
		warning = strings.TrimSpace(warning + "\nL'app non si è riavviata: " + err.Error())
	}
	return result(warning), nil
}

// --------------------------------------------------------------------- log

var laravelLog = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9_.-]*\.log$`)

const maxLaravelLogs = 30

// laravelLogs sono i file in storage/logs, dal più recente.
func laravelLogs(root *os.Root, dir string) []string {
	folder, err := root.Open(path.Join(dir, "storage/logs"))
	if err != nil {
		return []string{}
	}
	defer folder.Close()
	entries, _ := folder.ReadDir(1000)
	type file struct {
		name     string
		modified time.Time
	}
	files := []file{}
	for _, entry := range entries {
		if info, err := entry.Info(); err == nil && info.Mode().IsRegular() && laravelLog.MatchString(entry.Name()) {
			files = append(files, file{entry.Name(), info.ModTime()})
		}
	}
	slices.SortFunc(files, func(a, b file) int {
		if order := b.modified.Compare(a.modified); order != 0 {
			return order
		}
		return strings.Compare(b.name, a.name)
	})
	out := []string{}
	for _, file := range files[:min(len(files), maxLaravelLogs)] {
		out = append(out, file.name)
	}
	return out
}

func LaravelLogs(request *protocol.Request) (any, error) {
	payload := request.Operation.Payload
	type output struct {
		Logs  string   `json:"logs"`
		Files []string `json:"files"`
	}
	domain, source, lines := payload.String("domain"), payload.String("source"), payloadLines(payload)
	if source != "app" {
		r := readRecord(domain)
		if r == nil {
			return nil, errNotFound
		}
		if problem := r.laravelProblem(); problem != "" {
			return nil, errors.New(problem)
		}
		return output{journal(lines, r.laravelJournal(source)), []string{}}, nil
	}
	r, dir, err := laravelProject(domain)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(r.Root)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	out := output{Files: laravelLogs(root, dir)}
	name := ""
	if wanted := payload.OptionalString("file"); wanted != nil {
		name = *wanted
	} else if len(out.Files) > 0 {
		name = out.Files[0]
	}
	if name == "" {
		return out, nil
	}
	file, err := root.OpenFile(path.Join(dir, "storage/logs", name), openNoWait, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	if info, err := file.Stat(); err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("non è un file di log")
	}
	out.Logs, err = system.LastLines(file, lines)
	return out, err
}
