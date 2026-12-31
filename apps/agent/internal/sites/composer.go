package sites

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"nyra/agent/internal/jobs"
	"nyra/agent/internal/protocol"
	"nyra/agent/internal/stack"
	"nyra/agent/internal/system"
)

// La scheda Composer di un sito PHP: installa o aggiorna le dipendenze come farebbe
// uno script di deploy, con l'utente del sito e le stesse protezioni.

func init() { stack.ComposerChanged = composerChanged }

// composerChanged dà il comando a chi lo usa via SSH. Terminale e deploy
// preparano i comandi ogni volta.
func composerChanged() {
	mu.Lock()
	defer mu.Unlock()
	if !currentFrontend().managed {
		return
	}
	for _, r := range records() {
		if err := r.syncCLI(); err != nil {
			log.Printf("ssh tools of %s: %v", r.Domain, err)
		}
	}
}

type composerMeta struct {
	Domain string `json:"domain"`
	Path   string `json:"path"`
	Action string `json:"action"`
	unit   string // servizio che lo esegue
}

// una alla volta: composer update può usare molta memoria
var composerRunner = jobs.NewRunner[composerMeta]("Composer sta già lavorando su un sito: attendi che finisca")

type composerProject struct {
	Path string `json:"path"` // vuoto per la cartella del sito
	Name string `json:"name"`
	// PHP è la versione richiesta, come sta scritta ("^8.2")
	PHP      string `json:"php"`
	Lock     bool   `json:"lock"`
	Vendor   bool   `json:"vendor"`
	Packages int    `json:"packages"` // dipendenze dirette, senza quelle di sviluppo
}

// composerProblem dice perché il sito non può usare Composer, vuoto se può.
func (r *record) composerProblem() string {
	switch {
	case r.Kind != "php":
		return "Composer serve solo ai siti PHP."
	case r.User == "" || stack.Simulated():
		return "Serve l'nginx installato dall'App Store di Nyra."
	}
	return ""
}

func ReadComposer(request *protocol.Request) (any, error) {
	r := readRecord(request.Operation.Payload.String("domain"))
	if r == nil {
		return nil, errNotFound
	}
	type result struct {
		Problem  *string           `json:"problem"`
		PHP      *string           `json:"phpVersion"`
		Version  *string           `json:"version"` // null finché non è stato scaricato
		Projects []composerProject `json:"projects"`
		JobID    *string           `json:"jobId"` // in corso su questo sito
	}
	out := result{Projects: []composerProject{}}
	if problem := r.composerProblem(); problem != "" {
		out.Problem = &problem
		return out, nil
	}
	instance, err := stack.Installed(r.phpApp(), *r.PHPVersion)
	if err != nil {
		return nil, err
	}
	if instance == nil {
		problem := "La versione di PHP del sito non è installata."
		out.Problem = &problem
		return out, nil
	}
	out.PHP = &instance.Version
	_, version, err := instance.ComposerFor()
	if err != nil {
		return nil, err
	}
	if version != "" {
		out.Version = &version
	}
	if out.Projects, err = r.composerProjects(); err != nil {
		return nil, err
	}
	if id, meta, ok := composerRunner.Running(); ok && meta.Domain == r.Domain {
		out.JobID = &id
	}
	return out, nil
}

// le stesse cartelle che accetta lo schema (SitePublicDir)
var composerFolder = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9_.-]*$`)

const (
	composerDepth   = 2 // "app/api"
	maxComposer     = 20
	maxComposerDir  = 500
	maxComposerJSON = 1 << 20
)

// composerProjects cerca i composer.json, senza entrare nelle cartelle di un
// progetto già trovato: lì ci sono le dipendenze. Quelle in cui pubblica Git si
// guardano sempre. I file sono del sito, che potrebbe metterci dei collegamenti:
// os.Root non ne segue nessuno fuori dalla cartella.
func (r *record) composerProjects() ([]composerProject, error) {
	root, err := os.OpenRoot(r.Root)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	out := []composerProject{}
	add := func(dir string) bool {
		if slices.ContainsFunc(out, func(p composerProject) bool { return p.Path == dir }) {
			return true
		}
		project, ok := readComposer(root, dir)
		if ok && len(out) < maxComposer {
			out = append(out, project)
		}
		return ok
	}
	var search func(dir string, depth int)
	search = func(dir string, depth int) {
		if add(dir) || depth == composerDepth {
			return
		}
		folder, err := root.Open(path.Join(".", dir))
		if err != nil {
			return
		}
		entries, _ := folder.ReadDir(maxComposerDir)
		folder.Close()
		slices.SortFunc(entries, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
		for _, entry := range entries {
			name := entry.Name()
			if entry.IsDir() && composerFolder.MatchString(name) && name != "vendor" && name != "node_modules" {
				search(path.Join(dir, name), depth+1)
			}
		}
	}
	search("", 0)
	repos, err := readRepos(r.Domain)
	if err != nil {
		return nil, err
	}
	for _, repo := range repos {
		add(repo.Path)
	}
	return out, nil
}

// readComposer: ok è false se nella cartella non c'è un composer.json.
func readComposer(root *os.Root, dir string) (project composerProject, ok bool) {
	regular := func(name string) bool {
		info, err := root.Stat(path.Join(dir, name))
		return err == nil && info.Mode().IsRegular() // una pipe bloccherebbe chi la apre
	}
	if !regular("composer.json") {
		return project, false
	}
	project = composerProject{Path: dir, Lock: regular("composer.lock"), Vendor: regular("vendor/autoload.php")}
	file, err := root.Open(path.Join(dir, "composer.json"))
	if err != nil {
		return project, true
	}
	defer file.Close()
	content, err := io.ReadAll(io.LimitReader(file, maxComposerJSON))
	if err != nil {
		return project, true
	}
	// un file scritto male si mostra lo stesso: l'errore lo spiega Composer
	var parsed struct {
		Name    string                     `json:"name"`
		Require map[string]json.RawMessage `json:"require"`
	}
	if json.Unmarshal(content, &parsed) != nil {
		return project, true
	}
	project.Name = parsed.Name
	for name, version := range parsed.Require {
		if name == "php" {
			_ = json.Unmarshal(version, &project.PHP)
		}
		if strings.Contains(name, "/") { // le altre sono PHP e le sue estensioni
			project.Packages++
		}
	}
	return project, true
}

// RunComposer avvia "composer install" o "composer update". Può eseguire i
// comandi scritti nel composer.json: per questo, come il terminale, è per gli admin.
func RunComposer(request *protocol.Request) (any, error) {
	payload := request.Operation.Payload
	r := readRecord(payload.String("domain"))
	if r == nil {
		return nil, errNotFound
	}
	if problem := r.composerProblem(); problem != "" {
		return nil, errors.New(problem)
	}
	meta := composerMeta{Domain: r.Domain, Action: payload.String("action"), unit: gitUnitName()}
	if folder := payload.OptionalString("path"); folder != nil {
		meta.Path = *folder
	}
	root, err := os.OpenRoot(r.Root)
	if err != nil {
		return nil, err
	}
	_, found := readComposer(root, meta.Path)
	root.Close()
	if !found {
		return nil, errors.New("in questa cartella non c'è un composer.json")
	}
	if deploys.busy(r.Domain) {
		return nil, errors.New("è in corso un deploy di questo sito: attendi che finisca")
	}

	unit := r.gitUnit()
	unit.name, unit.description = meta.unit, "Composer di "+r.Domain+" (Nyra)"
	unit.timeout, unit.tools = scriptTimeout, cliDir(r.User)
	unit.folder = filepath.Join(r.Root, filepath.FromSlash(meta.Path))
	unit.script = composerCommand(meta.Action, payload.Bool("dev", false)) + " >&2"
	return composerRunner.Start(meta, []jobs.Step{
		{Label: "preparo Composer", Run: func(logLine func(string)) error {
			if err := stack.EnsureComposer(logLine); err != nil {
				// se una versione c'è già si usa quella
				logLine("controllo di Composer non riuscito: " + err.Error())
			}
			if err := r.prepareTools(); err != nil {
				return err
			}
			if !exists(filepath.Join(cliDir(r.User), "bin", "composer")) {
				return errors.New("Composer non è disponibile per la versione di PHP del sito")
			}
			return nil
		}},
		{Label: composerCommand(meta.Action, payload.Bool("dev", false)), Run: func(logLine func(string)) error {
			output := &lineWriter{line: logLine}
			_, err := unit.run(output)
			output.flush()
			if errors.Is(err, errGitTimeout) {
				return err
			}
			if err != nil {
				return errors.New("Composer non è riuscito: il motivo è nel log")
			}
			return nil
		}},
		{Label: "applico al sito", Run: func(logLine func(string)) error { return restartWorker(r.Domain, logLine) }},
	}, nil)
}

// composerCommand: senza pacchetti di sviluppo il sito è in produzione, e
// conviene anche l'elenco delle classi già pronto.
func composerCommand(action string, dev bool) string {
	command := "composer " + action + " --no-interaction --no-progress --no-ansi"
	if !dev {
		command += " --no-dev --optimize-autoloader"
	}
	return command
}

// restartWorker: un'app FrankenPHP in modalità worker e le code di Laravel tengono
// il codice in memoria.
func restartWorker(domain string, logLine func(string)) error {
	mu.Lock()
	defer mu.Unlock()
	r := readRecord(domain)
	if r != nil && r.runsQueue() {
		logLine("riavvio le code di Laravel")
		if err := r.reloadLaravel(); err != nil {
			logLine("attenzione: " + err.Error())
		}
	}
	if r == nil || r.workerScript() == "" || !isEnabled(domain) {
		logLine("fatto")
		return nil
	}
	logLine("riavvio l'app")
	warning, err := r.restartFrankenPHP()
	if warning != "" {
		logLine("attenzione: " + warning)
	}
	return err
}

func ComposerJob(request *protocol.Request) (any, error) {
	status, meta, err := composerRunner.Get(request.Operation.Payload.String("jobId"))
	if err != nil {
		return nil, err
	}
	return struct {
		jobs.Status
		composerMeta
	}{status, meta}, nil
}

// stopComposer interrompe ciò che sta girando su un sito che sta per sparire.
func stopComposer(domain string) {
	if _, meta, ok := composerRunner.Running(); ok && meta.Domain == domain {
		system.Exec(nil, "systemctl", "stop", meta.unit)
	}
}
