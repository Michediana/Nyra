package sites

import (
	"crypto/rand"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"

	"nyra/agent/internal/protocol"
	"nyra/agent/internal/stack"
	"nyra/agent/internal/system"
)

const (
	gitTimeout    = 15 * time.Minute
	scriptTimeout = 30 * time.Minute
	maxGitLog     = 500_000
	maxGitQueue   = 100
)

var errGitCanceled = errors.New("annullato")

// gitTask è un deploy, o un semplice scaricamento, in coda o in corso.
type gitTask struct {
	domain, repo string
	commit       string // vuoto per l'ultimo del ramo
	// da qui in poi protetti da deploys
	deployment gitDeployment
	log        []byte
	unit       string // servizio in corso
	canceled   bool
	done       chan struct{}
}

// deployQueue esegue un deploy alla volta su tutto il server: due build insieme
// possono esaurire la memoria.
type deployQueue struct {
	sync.Mutex
	tasks   []*gitTask // il primo è quello in corso
	working bool
}

var deploys deployQueue

// add mette in coda e restituisce l'id del deploy. Se ce n'è già uno uguale che
// aspetta basta quello: scaricherà comunque l'ultima versione.
func (q *deployQueue) add(task *gitTask) (string, error) {
	q.Lock()
	defer q.Unlock()
	if len(q.tasks) >= maxGitQueue {
		return "", errors.New("troppi deploy in coda")
	}
	for index, other := range q.tasks {
		if index > 0 && other.repo == task.repo && other.deployment.Kind == task.deployment.Kind &&
			other.commit == "" && task.commit == "" {
			return other.deployment.ID, nil
		}
	}
	task.deployment.ID, task.deployment.State, task.deployment.StartedAt = rand.Text(), "queued", gitNow()
	task.deployment.Commit = task.commit
	task.done = make(chan struct{})
	q.tasks = append(q.tasks, task)
	if !q.working {
		q.working = true
		go q.work()
	}
	return task.deployment.ID, nil
}

func (q *deployQueue) work() {
	for {
		q.Lock()
		if len(q.tasks) == 0 {
			q.working = false
			q.Unlock()
			return
		}
		task := q.tasks[0]
		task.deployment.State = "running"
		q.Unlock()

		task.finish(task.run())

		q.Lock()
		q.tasks = q.tasks[1:]
		close(task.done)
		q.Unlock()
	}
}

func (q *deployQueue) find(id string) *gitTask {
	for _, task := range q.tasks {
		if task.deployment.ID == id {
			return task
		}
	}
	return nil
}

// busy: c'è un deploy del sito in coda o in corso.
func (q *deployQueue) busy(domain string) bool {
	q.Lock()
	defer q.Unlock()
	return slices.ContainsFunc(q.tasks, func(t *gitTask) bool { return t.domain == domain })
}

// merge unisce i deploy in corso allo storico, dal più recente.
func (q *deployQueue) merge(repo *gitRepo) []gitDeployment {
	q.Lock()
	defer q.Unlock()
	out := []gitDeployment{}
	for _, task := range slices.Backward(q.tasks) {
		if task.repo == repo.ID && !slices.ContainsFunc(repo.Deployments, func(d gitDeployment) bool { return d.ID == task.deployment.ID }) {
			out = append(out, task.deployment)
		}
	}
	return append(out, repo.Deployments...)
}

// cancel interrompe un deploy o lo toglie dalla coda.
func (q *deployQueue) cancel(task *gitTask) {
	q.Lock()
	task.canceled = true
	if index := slices.Index(q.tasks, task); index > 0 {
		q.tasks = slices.Delete(q.tasks, index, index+1)
		q.Unlock()
		task.finish(errGitCanceled)
		close(task.done)
		return
	}
	q.Unlock()
	go func() {
		// il servizio potrebbe essere appena stato chiesto e non esserci ancora
		for {
			q.Lock()
			unit := task.unit
			q.Unlock()
			if unit != "" {
				system.Exec(nil, "systemctl", "stop", unit)
			}
			select {
			case <-task.done:
				return
			case <-time.After(500 * time.Millisecond):
			}
		}
	}()
}

// drop annulla tutto ciò che riguarda un sito, o una sua repository, e aspetta.
func (q *deployQueue) drop(domain, repo string) error {
	q.Lock()
	tasks := []*gitTask{}
	for _, task := range q.tasks {
		if task.domain == domain && (repo == "" || task.repo == repo) {
			tasks = append(tasks, task)
		}
	}
	q.Unlock()
	for _, task := range slices.Backward(tasks) { // per ultimo quello in corso
		q.cancel(task)
	}
	timeout := time.After(20 * time.Second)
	for _, task := range tasks {
		select {
		case <-task.done:
		case <-timeout:
			return errors.New("un deploy è ancora in corso e non si riesce a interromperlo: riprova tra poco")
		}
	}
	return nil
}

// --------------------------------------------------------------- operazioni

func DeployGit(request *protocol.Request) (any, error) {
	return queueGit(request, "deploy")
}

func FetchGit(request *protocol.Request) (any, error) {
	return queueGit(request, "fetch")
}

func queueGit(request *protocol.Request, kind string) (any, error) {
	if err := requireGit(); err != nil {
		return nil, err
	}
	payload := request.Operation.Payload
	task := &gitTask{domain: payload.String("domain"), repo: payload.String("id"),
		deployment: gitDeployment{Kind: kind, Trigger: "user", Username: request.Identity.Username}}
	if commit := payload.OptionalString("commit"); commit != nil {
		task.commit = *commit
	}
	if _, err := findRepo(task.domain, task.repo); err != nil {
		return nil, err
	}
	id, err := deploys.add(task)
	if err != nil {
		return nil, err
	}
	return map[string]string{"jobId": id}, nil
}

func CancelGit(request *protocol.Request) (any, error) {
	deploys.Lock()
	task := deploys.find(request.Operation.Payload.String("jobId"))
	deploys.Unlock()
	if task == nil {
		return nil, errors.New("il deploy è già finito")
	}
	deploys.cancel(task)
	return nil, nil
}

// GitDeployment restituisce stato e log di un deploy, anche finito.
func GitDeployment(request *protocol.Request) (any, error) {
	type result struct {
		gitDeployment
		Log string `json:"log"`
	}
	id := request.Operation.Payload.String("jobId")
	deploys.Lock()
	if task := deploys.find(id); task != nil {
		defer deploys.Unlock()
		text := string(task.log)
		if task.deployment.State == "queued" {
			text = "In coda: i deploy partono uno alla volta.\n"
		}
		return result{task.deployment, text}, nil
	}
	deploys.Unlock()

	gitMu.Lock()
	defer gitMu.Unlock()
	entries, _ := os.ReadDir(system.SitesRoot())
	for _, entry := range entries {
		repos, err := readRepos(entry.Name())
		if err != nil {
			continue
		}
		for _, repo := range repos {
			for _, deployment := range repo.Deployments {
				if deployment.ID == id {
					content, _ := os.ReadFile(gitLogFile(entry.Name(), id))
					return result{deployment, string(content)}, nil
				}
			}
		}
	}
	return nil, errors.New("deploy non trovato: si conservano solo gli ultimi")
}

// ---------------------------------------------------------------- esecuzione

// Write riceve l'output dei comandi.
func (t *gitTask) Write(p []byte) (int, error) {
	deploys.Lock()
	defer deploys.Unlock()
	t.log = append(t.log, p...)
	if excess := len(t.log) - maxGitLog; excess > 0 {
		t.log = append([]byte(nil), t.log[excess:]...)
	}
	return len(p), nil
}

func (t *gitTask) say(format string, args ...any) { fmt.Fprintf(t, format+"\n", args...) }

// exec esegue un passo, se nel frattempo il deploy non è stato annullato.
func (t *gitTask) exec(unit gitUnit) (string, error) {
	unit.name = gitUnitName()
	deploys.Lock()
	if t.canceled {
		deploys.Unlock()
		return "", errGitCanceled
	}
	t.unit = unit.name
	deploys.Unlock()
	stdout, err := unit.run(t)
	deploys.Lock()
	defer deploys.Unlock()
	t.unit = ""
	if t.canceled {
		return "", errGitCanceled
	}
	return stdout, err
}

var errGitSkipped = errors.New("niente da pubblicare")

// finish scrive il log e aggiunge il deploy allo storico.
func (t *gitTask) finish(err error) {
	if err != nil && !errors.Is(err, errGitSkipped) {
		t.say("\nERRORE: %v", err)
	}
	deploys.Lock()
	finished := gitNow()
	d := &t.deployment
	d.State, d.FinishedAt = "success", &finished
	if errors.Is(err, errGitSkipped) {
		d.State = "skipped"
	} else if err != nil {
		message, _, _ := strings.Cut(err.Error(), "\n")
		d.State, d.Error = "error", &message
	}
	deployment, content := *d, strings.ToValidUTF8(string(t.log), "�")
	deploys.Unlock()

	err = changeRepo(t.domain, t.repo, func(repo *gitRepo) {
		if err := system.WriteAtomic(gitLogFile(t.domain, deployment.ID), []byte(content), 0o600); err != nil {
			log.Printf("git log of %s: %v", t.domain, err)
		}
		repo.Deployments = append([]gitDeployment{deployment}, repo.Deployments...)
		for _, old := range repo.Deployments[len(newest(repo.Deployments)):] {
			remove(gitLogFile(t.domain, old.ID))
		}
		repo.Deployments = newest(repo.Deployments)
	})
	if err != nil && !errors.Is(err, errNoRepo) {
		log.Printf("git deployment of %s: %v", t.domain, err)
	}
}

func (t *gitTask) run() (err error) {
	defer func() { // un panic qui fermerebbe tutto l'agent
		if p := recover(); p != nil {
			log.Printf("panic in git deployment of %s: %v\n%s", t.domain, p, debug.Stack())
			err = errors.New("internal agent error")
		}
	}()
	r := readRecord(t.domain)
	if r == nil {
		return errNotFound
	}
	repo, err := findRepo(t.domain, t.repo)
	if err != nil {
		return err
	}
	if r.User == "" {
		return errors.New("il sito non ha un utente proprio")
	}
	commits, err := t.fetch(r, repo)
	if err != nil {
		return err
	}
	if len(commits) == 0 {
		return errors.New("il ramo non contiene commit")
	}
	target := gitCommit{ID: t.commit}
	if t.commit == "" {
		target = commits[0]
	} else if index := slices.IndexFunc(commits, func(c gitCommit) bool { return c.ID == t.commit }); index >= 0 {
		target = commits[index]
	} else if index := slices.IndexFunc(repo.Deployments, func(d gitDeployment) bool { return d.Commit == t.commit }); index >= 0 {
		target.Message = repo.Deployments[index].Message
	}
	deploys.Lock()
	t.deployment.Commit, t.deployment.Message = target.ID, target.Message
	automatic := t.deployment.Trigger != "user"
	deploys.Unlock()
	if t.deployment.Kind == "fetch" {
		return nil
	}
	if automatic && repo.Complete && repo.DeployedCommit == target.ID {
		t.say("\nLa versione %.8s è già pubblicata.", target.ID)
		return errGitSkipped
	}
	previous := repo.DeployedCommit
	if err := t.checkout(r, repo, target.ID, automatic && repo.Complete); err != nil {
		return err
	}
	if err := t.script(r, repo, target.ID, previous); err != nil {
		return fmt.Errorf("lo script di deploy non è riuscito: %w", err)
	}
	if err := changeRepo(t.domain, t.repo, func(repo *gitRepo) { repo.Complete = true }); err != nil {
		return err
	}
	t.restartApp()
	emptyAfterChange(t.domain, func(line string) { t.say("%s", line) })
	return nil
}

func (r *record) gitUnit() gitUnit {
	return gitUnit{account: r.User, writable: []string{siteData(r.User), r.Root}}
}

// commitFormat separa i campi con un carattere che nei messaggi non c'è.
const commitFormat = "%H%x1f%an%x1f%aI%x1f%s"

// fetch scarica il ramo e ne restituisce gli ultimi commit. Bastano i più
// recenti: tutta la storia di un progetto può occupare molto spazio.
func (t *gitTask) fetch(r *record, repo *gitRepo) ([]gitCommit, error) {
	unit := r.gitUnit()
	unit.timeout = gitTimeout
	unit.script = gitPrelude(repo.URL, repo.gitCredentials) +
		"export GIT_DIR=" + quote(gitDir(r.User, repo.ID)) + "\n"
	if repo.Source == "push" {
		t.say("==> Ultimi commit di %s", repo.Branch)
		unit.script += "ref=" + quote(repo.Branch) + `
if git rev-parse -q --verify "refs/heads/$ref^{commit}" >/dev/null; then full=refs/heads/$ref
elif git rev-parse -q --verify "refs/tags/$ref^{commit}" >/dev/null; then full=refs/tags/$ref
else echo "Il ramo $ref non c'è ancora: fai prima un git push." >&2; exit 1; fi
`
	} else {
		t.say("==> Scarico %s da %s", repo.Branch, repo.URL)
		unit.script += "url=" + quote(repo.URL) + " ref=" + quote(repo.Branch) + `
if [ ! -d "$GIT_DIR" ]; then mkdir -p "$HOME/git"; git init -q --bare "$GIT_DIR" >&2; fi
git config gc.autoDetach false
found=$(remote ls-remote "$url" "refs/heads/$ref" "refs/tags/$ref" | cut -f2)
if grep -qxF "refs/heads/$ref" <<<"$found"; then from=refs/heads/$ref
elif grep -qxF "refs/tags/$ref" <<<"$found"; then from=refs/tags/$ref
else echo "Nella repository non c'è un ramo o un tag chiamato $ref." >&2; exit 1; fi
full=refs/nyra/head
remote fetch --depth=100 --no-tags --force "$url" "+$from:$full" >&2
`
	}
	unit.script += fmt.Sprintf(`git log -n %d --format=%s "$full^{commit}" --`, gitHistory, quote(commitFormat))
	output, err := t.git(unit)
	if err != nil {
		return nil, err
	}
	commits := parseCommits(output)
	if len(commits) > 0 {
		t.say("Ultimo commit: %.8s %s", commits[0].ID, commits[0].Message)
	}
	fetched := gitNow()
	return commits, changeRepo(t.domain, t.repo, func(repo *gitRepo) {
		repo.Commits, repo.FetchedAt = commits, &fetched
	})
}

// git esegue un passo di git. Se fallisce l'errore è un consiglio o l'ultima riga
// scritta: il resto è già nel log.
func (t *gitTask) git(unit gitUnit) (string, error) {
	deploys.Lock()
	before := len(t.log)
	deploys.Unlock()
	stdout, err := t.exec(unit)
	if err == nil || errors.Is(err, errGitCanceled) || errors.Is(err, errGitTimeout) {
		return stdout, err
	}
	deploys.Lock()
	output := string(t.log[min(before, len(t.log)):])
	deploys.Unlock()
	if hint := gitHint(output); hint != "" {
		return "", errors.New(hint)
	}
	if output = strings.TrimSpace(output); output != "" {
		return "", errors.New(output[strings.LastIndex(output, "\n")+1:])
	}
	return "", err
}

func parseCommits(output string) []gitCommit {
	out := []gitCommit{}
	for line := range strings.Lines(strings.ToValidUTF8(output, "�")) {
		if fields := strings.SplitN(strings.TrimRight(line, "\r\n"), "\x1f", 4); len(fields) == 4 {
			message := []rune(fields[3])
			out = append(out, gitCommit{fields[0], fields[1], fields[2], string(message[:min(len(message), 200)])})
		}
	}
	return out
}

// checkout mette nel sito i file del commit. Quelli che git non conosce (.env,
// file caricati, vendor) restano; quelli tolti dalla repository spariscono.
func (t *gitTask) checkout(r *record, repo *gitRepo, commit string, skippable bool) error {
	target := filepath.Join(r.Root, filepath.FromSlash(repo.Path))
	t.say("\n==> Pubblico %.8s in %s", commit, target)
	unit := r.gitUnit()
	unit.timeout = gitTimeout
	unit.script = gitPrelude(repo.URL, repo.gitCredentials) + fmt.Sprintf(`
export GIT_DIR=%s GIT_WORK_TREE=%s
url=%s commit=%s
mkdir -p "$GIT_WORK_TREE"
cd "$GIT_WORK_TREE"
if ! git cat-file -e "$commit^{commit}" 2>/dev/null; then
    [ -n "$url" ] && remote fetch --depth=1 --no-tags --force "$url" "$commit" >&2 ||
        { echo "Il commit $commit non si può più scaricare." >&2; exit 1; }
fi
`, quote(gitDir(r.User, repo.ID)), quote(target), quote(repo.URL), quote(commit))
	if skippable && len(repo.IgnoredPaths) > 0 && repo.DeployedCommit != "" {
		unit.script += fmt.Sprintf(`if git cat-file -e %[1]s 2>/dev/null && git diff --quiet %[1]s "$commit" -- .%[2]s; then
    echo ignored
    exit 0
fi
`, quote(repo.DeployedCommit+"^{commit}"), excluded(repo.IgnoredPaths))
	}
	// la cartella può contenere i segnaposto di Nyra: uno rimasto coprirebbe il sito vero
	if repo.DeployedCommit == "" {
		unit.script += r.placeholderCleanup()
	}
	unit.script += `git -c advice.detachedHead=false checkout --force --detach "$commit" >&2
if [ -f .gitmodules ]; then
    # da qui partono gli indirizzi relativi dei sottomoduli
    [ -z "$url" ] || git config remote.origin.url "$url"
    remote submodule sync --recursive >&2
    remote submodule update --init --recursive --force >&2
fi
`
	output, err := t.git(unit)
	if err != nil {
		return err
	}
	if strings.TrimSpace(output) == "ignored" {
		t.say("Sono cambiati solo percorsi da ignorare: il sito resta com'è.")
		return errGitSkipped
	}
	return changeRepo(t.domain, t.repo, func(repo *gitRepo) {
		repo.DeployedCommit, repo.Complete = commit, false
	})
}

// excluded sono gli argomenti che tolgono da git diff i percorsi da ignorare.
func excluded(paths []string) string {
	out := ""
	for _, path := range paths {
		out += " " + quote(":(exclude)"+path)
	}
	return out
}

// placeholderCleanup toglie le pagine create da Nyra, se nessuno le ha cambiate.
func (r *record) placeholderCleanup() string {
	page := fmt.Sprintf(placeholder, r.Domain, r.Domain)
	out := ""
	for name, content := range map[string]string{
		filepath.Join(r.docRoot(), "index.html"): page,
		filepath.Join(r.Root, "server.js"):       nodePlaceholder(page),
	} {
		out += fmt.Sprintf("if [ -f %[1]s ] && printf '%%s' %[2]s | cmp -s - %[1]s; then rm -f %[1]s; fi\n", quote(name), quote(content))
	}
	return out
}

// script esegue i comandi scelti dall'utente. Qui le credenziali della
// repository non ci sono più.
func (t *gitTask) script(r *record, repo *gitRepo, commit, previous string) error {
	if strings.TrimSpace(repo.Script) == "" {
		return nil
	}
	t.say("\n==> Script di deploy")
	if err := r.prepareTools(); err != nil {
		return err
	}
	unit := r.gitUnit()
	unit.timeout = scriptTimeout
	unit.folder = filepath.Join(r.Root, filepath.FromSlash(repo.Path))
	unit.tools = cliDir(r.User)
	unit.env = []string{"NYRA_DOMAIN=" + r.Domain, "NYRA_BRANCH=" + repo.Branch, "NYRA_COMMIT=" + commit,
		"NYRA_PREVIOUS_COMMIT=" + previous, "NYRA_TRIGGER=" + t.deployment.Trigger}
	unit.script = r.readEnv().exports() + "printf '%s\\n' " + quote(repo.Script) + " >/tmp/nyra-deploy.sh\nbash -e /tmp/nyra-deploy.sh >&2"
	_, err := t.exec(unit)
	return err
}

// prepareTools aggiorna i comandi php, node e mysql, che possono essere cambiati.
func (r *record) prepareTools() error {
	mu.Lock()
	defer mu.Unlock()
	// il punto in cui il servizio li monta
	return errors.Join(os.MkdirAll(filepath.Join(system.Home(), "cli"), 0o755), r.writeCLI())
}

// emptyAfterChange svuota la cache delle pagine quando è cambiato il codice, e dopo un
// eventuale riavvio: prima si salverebbero ancora pagine della versione vecchia. Un
// problema qui non annulla ciò che è riuscito.
func emptyAfterChange(domain string, say func(string)) {
	mu.Lock()
	r := readRecord(domain)
	active := r != nil && r.cacheActive()
	mu.Unlock()
	if !active {
		return
	}
	say("\n==> Svuoto la cache")
	if r.Kind == "php" { // OPcache si accorge dei file cambiati ogni due secondi
		time.Sleep(3 * time.Second)
	}
	mu.Lock()
	defer mu.Unlock()
	if r = readRecord(domain); r == nil || !r.cacheActive() {
		return
	}
	warning, err := r.clearCache()
	if err != nil {
		warning = err.Error()
	}
	if warning != "" {
		say("attenzione: " + warning)
	}
}

func (t *gitTask) restartApp() {
	mu.Lock()
	r := readRecord(t.domain)
	if r != nil && r.runsQueue() {
		t.say("\n==> Riavvio le code di Laravel")
		if err := r.reloadLaravel(); err != nil {
			t.say("attenzione: %s", err)
		}
	}
	skip := r == nil || r.Kind != "node" && r.workerScript() == "" || !isEnabled(r.Domain) || stack.Simulated()
	if skip || r.Kind == "node" {
		mu.Unlock()
		if !skip && !r.appSettings().Stopped {
			t.say("\n==> Riavvio l'app")
			restarts.request(t.domain)
			restarts.report(t.domain, func(line string) { t.say("%s", line) })
		}
		return
	}
	defer mu.Unlock()
	t.say("\n==> Riavvio l'app")
	warning, err := r.restartFrankenPHP()
	if err != nil {
		warning = err.Error()
	}
	if warning != "" {
		t.say("attenzione: %s", warning)
	}
}
