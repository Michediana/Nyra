package sites

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"nyra/agent/internal/jobs"
	"nyra/agent/internal/protocol"
	"nyra/agent/internal/stack"
	"nyra/agent/internal/system"
)

// Repository Git collegate ai siti. Git e gli script di deploy girano sempre con
// l'utente del sito (vedi gitrun.go), i deploy uno alla volta (gitdeploy.go).
//
// Impostazioni e credenziali stanno in git.json, nella cartella di configurazione
// del sito, leggibile solo da root. La copia della repository sta nella home del
// sito, fuori dalla cartella pubblicata: .git non può finire sul web.

const (
	gitHistory    = 30 // deploy, commit e webhook conservati
	gitTimeFormat = "2006-01-02T15:04:05.000Z"
	gitUser       = "nyra-git" // per leggere i rami prima che ci sia un sito
	draftKeyLife  = 7 * 24 * time.Hour
)

type gitCommit struct {
	ID      string `json:"id"`
	Author  string `json:"author"`
	Date    string `json:"date"`
	Message string `json:"message"`
}

type gitDeployment struct {
	ID         string  `json:"id"`
	Kind       string  `json:"kind"`
	Trigger    string  `json:"trigger"`
	Username   string  `json:"username"`
	State      string  `json:"state"`
	Commit     string  `json:"commit"`
	Message    string  `json:"message"`
	StartedAt  string  `json:"startedAt"`
	FinishedAt *string `json:"finishedAt"`
	Error      *string `json:"error"`
}

type gitDelivery struct {
	At       string   `json:"at"`
	Provider string   `json:"provider"`
	Refs     []string `json:"refs"`
	Outcome  string   `json:"outcome"`
}

type gitCredentials struct {
	Auth       string `json:"auth"`
	Username   string `json:"username"`
	Token      string `json:"token,omitempty"`
	PublicKey  string `json:"publicKey"`
	PrivateKey string `json:"privateKey,omitempty"`
}

type gitRepo struct {
	ID     string `json:"id"`
	Source string `json:"source"`
	URL    string `json:"url"`
	gitCredentials
	Branch       string   `json:"branch"`
	Path         string   `json:"path"`
	Mode         string   `json:"mode"`
	Script       string   `json:"script"`
	IgnoredPaths []string `json:"ignoredPaths"`
	WebhookToken string   `json:"webhookToken"`

	Commits   []gitCommit `json:"commits"`
	FetchedAt *string     `json:"fetchedAt"`
	// il commit che c'è nella cartella del sito; Complete se anche lo script è riuscito
	DeployedCommit string          `json:"deployedCommit"`
	Complete       bool            `json:"complete"`
	Deployments    []gitDeployment `json:"deployments"`
	Webhooks       []gitDelivery   `json:"webhooks"`
	CreatedAt      string          `json:"createdAt"`
}

// gitMu protegge i file git.json. Si può prendere tenendo mu, non il contrario.
var gitMu sync.Mutex

func gitNow() string { return time.Now().UTC().Format(gitTimeFormat) }

func gitFile(domain string) string        { return filepath.Join(siteDir(domain), "git.json") }
func gitLogs(domain string) string        { return filepath.Join(siteDir(domain), "git") }
func gitLogFile(domain, id string) string { return filepath.Join(gitLogs(domain), id+".log") }

// gitDir è la copia della repository, nella home del sito.
func gitDir(account, id string) string { return filepath.Join(siteData(account), "git", id+".git") }

func (r *record) hasGit() bool { return exists(gitFile(r.Domain)) }

func readRepos(domain string) ([]*gitRepo, error) {
	content, err := os.ReadFile(gitFile(domain))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var repos []*gitRepo
	if err := json.Unmarshal(content, &repos); err != nil {
		return nil, fmt.Errorf("%s non è leggibile: %w", gitFile(domain), err)
	}
	return repos, nil
}

func writeRepos(domain string, repos []*gitRepo) error {
	if len(repos) == 0 {
		return errors.Join(remove(gitFile(domain)), os.RemoveAll(gitLogs(domain)))
	}
	content, err := json.MarshalIndent(repos, "", "  ")
	if err != nil {
		return err
	}
	return system.WriteAtomic(gitFile(domain), content, 0o600)
}

var errNoRepo = errors.New("repository non trovata")

func findRepo(domain, id string) (*gitRepo, error) {
	gitMu.Lock()
	defer gitMu.Unlock()
	repos, err := readRepos(domain)
	if err != nil {
		return nil, err
	}
	for _, repo := range repos {
		if repo.ID == id {
			return repo, nil
		}
	}
	return nil, errNoRepo
}

func changeRepo(domain, id string, change func(*gitRepo)) error {
	gitMu.Lock()
	defer gitMu.Unlock()
	repos, err := readRepos(domain)
	if err != nil {
		return err
	}
	for _, repo := range repos {
		if repo.ID == id {
			change(repo)
			return writeRepos(domain, repos)
		}
	}
	return errNoRepo
}

func newest[T any](list []T) []T { return list[:min(len(list), gitHistory)] }

// ---------------------------------------------------------------- requisiti

func gitBinary() string { return firstExisting("NYRA_GIT_BIN", "/usr/bin/git") }

// gitMissing dice perché Git non si può usare, "" se si può.
func gitMissing(f frontend) (message string, installable bool) {
	switch {
	case runtime.GOOS != "linux" || stack.Simulated():
		return "il collegamento a Git è disponibile solo su Linux", false
	case !f.managed:
		return "il collegamento a Git richiede l'nginx installato dall'App Store di Nyra: con quello di sistema i siti non hanno un utente proprio", false
	case gitBinary() == "" || !exists("/usr/bin/ssh"):
		return "git non è installato su questo server", exists("/usr/bin/apt-get")
	}
	return "", false
}

func requireGit() error {
	if message, _ := gitMissing(currentFrontend()); message != "" {
		return errors.New(message)
	}
	return nil
}

func InstallGit(*protocol.Request) (any, error) {
	message, installable := gitMissing(currentFrontend())
	if !installable {
		if message == "" {
			message = "git è già installato"
		}
		return nil, errors.New(message)
	}
	return start(runner.Start(jobMeta{Kind: "git.install"}, []jobs.Step{
		{Label: "apt-get update", Binary: "apt-get", Args: []string{"update"}, AllowFailure: true},
		{Label: "apt-get install git", Binary: "apt-get", Args: []string{"-o", "DPkg::Lock::Timeout=300",
			"install", "-y", "--no-install-recommends", "git", "openssh-client", "ca-certificates"}},
	}, nil))
}

// ------------------------------------------------------------------ lettura

type gitRepoInfo struct {
	ID             string          `json:"id"`
	Source         string          `json:"source"`
	URL            string          `json:"url"`
	Auth           string          `json:"auth"`
	Username       string          `json:"username"`
	PublicKey      string          `json:"publicKey"`
	Branch         string          `json:"branch"`
	Path           string          `json:"path"`
	Mode           string          `json:"mode"`
	Script         *string         `json:"script"`
	IgnoredPaths   []string        `json:"ignoredPaths"`
	WebhookToken   *string         `json:"webhookToken"`
	PushPath       *string         `json:"pushPath"`
	Commits        []gitCommit     `json:"commits"`
	FetchedAt      *string         `json:"fetchedAt"`
	DeployedCommit string          `json:"deployedCommit"`
	Deployments    []gitDeployment `json:"deployments"`
	Webhooks       []gitDelivery   `json:"webhooks"`
	CreatedAt      string          `json:"createdAt"`
}

// Git elenca le repository di un sito. Senza dominio dice solo se si può usare.
func Git(request *protocol.Request) (any, error) {
	out := struct {
		Supported    bool          `json:"supported"`
		Message      *string       `json:"message"`
		Installable  bool          `json:"installable"`
		Repositories []gitRepoInfo `json:"repositories"`
	}{Repositories: []gitRepoInfo{}}
	message, installable := gitMissing(currentFrontend())
	out.Supported, out.Installable = message == "", installable
	if message != "" {
		out.Message = &message
	}
	domain := request.Operation.Payload.OptionalString("domain")
	if domain == nil {
		return out, nil
	}
	r := readRecord(*domain)
	if r == nil {
		return nil, errNotFound
	}
	gitMu.Lock()
	repos, err := readRepos(*domain)
	gitMu.Unlock()
	if err != nil {
		return nil, err
	}
	for _, repo := range repos {
		info := gitRepoInfo{repo.ID, repo.Source, repo.URL, repo.Auth, repo.Username, repo.PublicKey, repo.Branch,
			repo.Path, repo.Mode, nil, repo.IgnoredPaths, nil, nil, repo.Commits, repo.FetchedAt, repo.DeployedCommit,
			deploys.merge(repo), repo.Webhooks, repo.CreatedAt}
		if request.Identity.Role == "admin" {
			info.Script, info.WebhookToken = &repo.Script, &repo.WebhookToken
		}
		if repo.Source == "push" {
			dir := gitDir(r.User, repo.ID)
			info.PushPath = &dir
		}
		out.Repositories = append(out.Repositories, info)
	}
	return out, nil
}

// GitRefs elenca rami e tag: è anche la prova che l'accesso funziona.
func GitRefs(request *protocol.Request) (any, error) {
	if err := requireGit(); err != nil {
		return nil, err
	}
	payload := request.Operation.Payload
	var previous *gitRepo
	if domain, id := payload.OptionalString("domain"), payload.OptionalString("id"); domain != nil && id != nil {
		var err error
		if previous, err = findRepo(*domain, *id); err != nil {
			return nil, err
		}
	}
	url := payload.String("url")
	credentials, err := gitCredentialsOf(payload, url, previous)
	if err != nil {
		return nil, err
	}
	if err := stack.EnsureUser(gitUser); err != nil {
		return nil, err
	}
	output, err := listRefs(url, credentials)
	if err != nil {
		return nil, err
	}
	return parseRefs(output), nil
}

type gitRefs struct {
	DefaultBranch *string  `json:"defaultBranch"`
	Branches      []string `json:"branches"`
	Tags          []string `json:"tags"`
}

// parseRefs legge l'output di git ls-remote --symref.
func parseRefs(output string) gitRefs {
	const limit = 1000
	out := gitRefs{Branches: []string{}, Tags: []string{}}
	for line := range strings.Lines(output) {
		left, name, ok := strings.Cut(strings.TrimSpace(line), "\t")
		if !ok {
			continue
		}
		if target, ok := strings.CutPrefix(left, "ref: refs/heads/"); ok && name == "HEAD" {
			out.DefaultBranch = &target
		} else if branch, ok := strings.CutPrefix(name, "refs/heads/"); ok && len(out.Branches) < limit {
			out.Branches = append(out.Branches, branch)
		} else if tag, ok := strings.CutPrefix(name, "refs/tags/"); ok && !strings.HasSuffix(tag, "^{}") {
			out.Tags = append(out.Tags, tag)
		}
	}
	slices.Reverse(out.Tags) // git li dà in ordine alfabetico: le versioni nuove stanno in fondo
	out.Tags = out.Tags[:min(len(out.Tags), limit)]
	return out
}

// ------------------------------------------------------------------- chiavi

type draftKey struct{ Public, Private string }

func draftKeys() string             { return filepath.Join(system.Home(), "panel", "git-keys") }
func draftKeyFile(id string) string { return filepath.Join(draftKeys(), id+".json") }

// CreateGitKey crea una deploy key: chi collega la repository la aggiunge su
// GitHub prima ancora che il sito esista.
func CreateGitKey(*protocol.Request) (any, error) {
	if err := requireGit(); err != nil {
		return nil, err
	}
	public, private, err := newKeyPair()
	if err != nil {
		return nil, err
	}
	key := draftKey{public + " nyra", private}
	content, err := json.Marshal(key)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(draftKeys(), 0o700); err != nil {
		return nil, err
	}
	id := rand.Text()
	if err := system.WriteAtomic(draftKeyFile(id), content, 0o600); err != nil {
		return nil, err
	}
	return map[string]string{"keyId": id, "publicKey": key.Public}, nil
}

func cleanDraftKeys() {
	entries, _ := os.ReadDir(draftKeys())
	for _, entry := range entries {
		if info, err := entry.Info(); err == nil && time.Since(info.ModTime()) > draftKeyLife {
			if err := os.Remove(filepath.Join(draftKeys(), entry.Name())); err != nil {
				log.Printf("cannot delete an unused git key: %v", err)
			}
		}
	}
}

// gitCredentialsOf unisce le credenziali della richiesta a quelle già salvate,
// che il pannello non può rileggere.
func gitCredentialsOf(payload protocol.Object, url string, previous *gitRepo) (gitCredentials, error) {
	out := gitCredentials{Auth: "none"}
	if auth := payload.OptionalString("auth"); auth != nil {
		out.Auth = *auth
	}
	web := strings.HasPrefix(url, "http://") || strings.HasPrefix(url, "https://")
	switch out.Auth {
	case "none":
		if !web {
			return out, errors.New("un indirizzo SSH richiede una deploy key: sceglila, oppure usa l'indirizzo HTTPS")
		}
	case "token":
		if !strings.HasPrefix(url, "https://") {
			return out, errors.New("il token si può usare solo con un indirizzo https://")
		}
		if username := payload.OptionalString("username"); username != nil {
			out.Username = *username
		}
		if token := payload.OptionalString("token"); token != nil {
			out.Token = *token
		} else if previous != nil && previous.Auth == "token" {
			out.Token = previous.Token
		}
		if out.Token == "" {
			return out, errors.New("manca il token di accesso")
		}
	case "key":
		if web {
			return out, errors.New("la deploy key si usa solo con l'indirizzo SSH, ad esempio git@github.com:utente/progetto.git")
		}
		if id := payload.OptionalString("keyId"); id != nil {
			content, err := os.ReadFile(draftKeyFile(*id))
			if err != nil {
				return out, errors.New("la deploy key è scaduta: creane un'altra")
			}
			var key draftKey
			if err := json.Unmarshal(content, &key); err != nil {
				return out, err
			}
			out.PublicKey, out.PrivateKey = key.Public, key.Private
		} else if previous != nil && previous.Auth == "key" {
			out.PublicKey, out.PrivateKey = previous.PublicKey, previous.PrivateKey
		} else {
			return out, errors.New("manca la deploy key")
		}
	}
	return out, nil
}

// --------------------------------------------------------------- modifiche

// SaveGit collega una repository o ne cambia le impostazioni.
func SaveGit(request *protocol.Request) (any, error) {
	if err := requireGit(); err != nil {
		return nil, err
	}
	payload := request.Operation.Payload
	domain := payload.String("domain")
	var previous *gitRepo
	if id := payload.OptionalString("id"); id != nil {
		var err error
		if previous, err = findRepo(domain, *id); err != nil {
			return nil, err
		}
	}
	repo := &gitRepo{ID: rand.Text(), Source: "remote", Mode: "auto", WebhookToken: rand.Text(), CreatedAt: gitNow(),
		Commits: []gitCommit{}, Deployments: []gitDeployment{}, Webhooks: []gitDelivery{}}
	if previous != nil {
		repo.ID, repo.Source = previous.ID, previous.Source
	} else if source := payload.OptionalString("source"); source != nil {
		repo.Source = *source
	}
	repo.Branch, repo.IgnoredPaths = payload.String("branch"), payload.Strings("ignoredPaths")
	for field, value := range map[string]*string{"path": &repo.Path, "mode": &repo.Mode, "script": &repo.Script} {
		if text := payload.OptionalString(field); text != nil {
			*value = *text
		}
	}
	repo.Script = strings.ReplaceAll(repo.Script, "\r\n", "\n")
	repo.Auth = "none"
	if repo.Source == "remote" {
		url := payload.OptionalString("url")
		if url == nil {
			return nil, errors.New("manca l'indirizzo della repository")
		}
		repo.URL = *url
		var err error
		if repo.gitCredentials, err = gitCredentialsOf(payload, repo.URL, previous); err != nil {
			return nil, err
		}
	}

	account, err := gitAccount(domain)
	if err != nil {
		return nil, err
	}
	if repo.Source == "push" && previous == nil {
		if err := initPushRepo(account, repo.ID); err != nil {
			return nil, err
		}
	}
	if err := storeRepo(domain, repo, previous != nil); err != nil {
		return nil, err
	}
	if id := payload.OptionalString("keyId"); id != nil && repo.Auth == "key" {
		if err := remove(draftKeyFile(*id)); err != nil {
			log.Printf("cannot delete a used git key: %v", err)
		}
	}
	refreshPushes()
	out := struct {
		ID    string  `json:"id"`
		JobID *string `json:"jobId"`
	}{ID: repo.ID}
	if payload.Bool("deploy", false) && repo.Source == "remote" {
		job, err := deploys.add(&gitTask{domain: domain, repo: repo.ID, deployment: gitDeployment{
			Kind: "deploy", Trigger: "user", Username: request.Identity.Username}})
		if err != nil {
			return nil, err
		}
		out.JobID = &job
	}
	return out, nil
}

// gitAccount restituisce l'utente del sito. Un sito creato con l'nginx di sistema
// non lo ha ancora.
func gitAccount(domain string) (string, error) {
	mu.Lock()
	defer mu.Unlock()
	r := readRecord(domain)
	if r == nil {
		return "", errNotFound
	}
	if r.Kind == "proxy" {
		return "", errors.New("un reverse proxy non ha file da pubblicare")
	}
	first := r.User == ""
	if err := r.isolate(currentFrontend()); err != nil {
		return "", err
	}
	if first {
		return r.User, r.saveSettings()
	}
	return r.User, nil
}

func storeRepo(domain string, repo *gitRepo, update bool) error {
	gitMu.Lock()
	defer gitMu.Unlock()
	repos, err := readRepos(domain)
	if err != nil {
		return err
	}
	for _, other := range repos {
		if other.ID != repo.ID && other.Path == repo.Path {
			return errors.New("c'è già una repository che pubblica in questa cartella: indicane un'altra")
		}
	}
	if err := os.MkdirAll(gitLogs(domain), 0o700); err != nil {
		return err
	}
	if !update {
		return writeRepos(domain, append(repos, repo))
	}
	for index, old := range repos {
		if old.ID != repo.ID {
			continue
		}
		// ciò che un deploy può aver cambiato nel frattempo resta com'è
		repo.WebhookToken, repo.CreatedAt = old.WebhookToken, old.CreatedAt
		repo.Deployments, repo.Webhooks = old.Deployments, old.Webhooks
		if repo.URL == old.URL && repo.Branch == old.Branch {
			repo.Commits, repo.FetchedAt = old.Commits, old.FetchedAt
		}
		if repo.Path == old.Path {
			repo.DeployedCommit = old.DeployedCommit
			repo.Complete = old.Complete && repo.Script == old.Script && repo.Branch == old.Branch
		}
		repos[index] = repo
		return writeRepos(domain, repos)
	}
	return errNoRepo
}

// RemoveGit scollega la repository. I file pubblicati restano.
func RemoveGit(request *protocol.Request) (any, error) {
	domain, id := request.Operation.Payload.String("domain"), request.Operation.Payload.String("id")
	if _, err := findRepo(domain, id); err != nil {
		return nil, err
	}
	if err := deploys.drop(domain, id); err != nil {
		return nil, err
	}
	gitMu.Lock()
	repos, err := readRepos(domain)
	if err == nil {
		for _, repo := range repos {
			if repo.ID == id {
				for _, deployment := range repo.Deployments {
					err = errors.Join(err, remove(gitLogFile(domain, deployment.ID)))
				}
			}
		}
		repos = slices.DeleteFunc(repos, func(repo *gitRepo) bool { return repo.ID == id })
		err = errors.Join(err, writeRepos(domain, repos))
	}
	gitMu.Unlock()
	refreshPushes()
	if err != nil {
		return nil, err
	}
	if r := readRecord(domain); r != nil && r.User != "" {
		// la cartella è del sito, che potrebbe averla sostituita con un collegamento
		home, err := os.OpenRoot(siteData(r.User))
		if err != nil {
			return nil, err
		}
		defer home.Close()
		return nil, home.RemoveAll(filepath.Join("git", id+".git"))
	}
	return nil, nil
}

func ResetGitWebhook(request *protocol.Request) (any, error) {
	return nil, changeRepo(request.Operation.Payload.String("domain"), request.Operation.Payload.String("id"), func(repo *gitRepo) {
		repo.WebhookToken, repo.Webhooks = rand.Text(), []gitDelivery{}
	})
}

// ------------------------------------------------------------------ webhook

// GitWebhook riceve la notifica di un push. Chi la manda non è un utente del
// pannello: conta solo il codice segreto nell'indirizzo.
func GitWebhook(request *protocol.Request) (any, error) {
	payload := request.Operation.Payload
	domain, repo := repoByToken(payload.String("token"))
	if repo == nil {
		return nil, errors.New("webhook non trovato")
	}
	refs := payload.Strings("refs")
	var outcome string
	switch payload.String("event") {
	case "ping":
		outcome = "prova di collegamento riuscita"
	case "push":
		outcome = pushed(domain, repo, refs, "webhook", payload.String("provider"))
	default:
		outcome = "ignorato: non è un push"
	}
	delivery := gitDelivery{gitNow(), payload.String("provider"), refs[:min(len(refs), 5)], outcome}
	err := changeRepo(domain, repo.ID, func(repo *gitRepo) {
		repo.Webhooks = newest(append([]gitDelivery{delivery}, repo.Webhooks...))
	})
	return map[string]string{"message": outcome}, err
}

func repoByToken(token string) (string, *gitRepo) {
	gitMu.Lock()
	defer gitMu.Unlock()
	entries, _ := os.ReadDir(system.SitesRoot())
	for _, entry := range entries {
		repos, err := readRepos(entry.Name())
		if err != nil {
			log.Printf("git webhook: %v", err)
			continue
		}
		for _, repo := range repos {
			if subtle.ConstantTimeCompare([]byte(repo.WebhookToken), []byte(token)) == 1 {
				return entry.Name(), repo
			}
		}
	}
	return "", nil
}

// pushed decide cosa fare quando la repository è cambiata. Senza refs non si sa
// quale ramo sia: si controlla comunque.
func pushed(domain string, repo *gitRepo, refs []string, trigger, username string) string {
	if repo.Mode == "off" {
		return "ignorato: i deploy automatici sono spenti"
	}
	if len(refs) > 0 && !slices.Contains(refs, "refs/heads/"+repo.Branch) && !slices.Contains(refs, "refs/tags/"+repo.Branch) {
		return "ignorato: riguarda un altro ramo"
	}
	kind, outcome := "deploy", "deploy avviato"
	if repo.Mode == "manual" {
		kind, outcome = "fetch", "novità scaricate, da pubblicare a mano"
	}
	if _, err := deploys.add(&gitTask{domain: domain, repo: repo.ID, deployment: gitDeployment{
		Kind: kind, Trigger: trigger, Username: username}}); err != nil {
		return "non riuscito: " + err.Error()
	}
	return outcome
}

// ------------------------------------------------------------ push via SSH

// Le repository a cui si fa push stanno nella home del sito. Il loro hook gira
// nella gabbia SSH e non può parlare con l'agent: scrive in un file i rami
// aggiornati, e qui lo si controlla ogni pochi secondi.

const pushMarker = "nyra-push"

type pushTarget struct{ domain, account, id string }

var pushes struct {
	sync.Mutex
	list []pushTarget
}

func refreshPushes() {
	list := []pushTarget{}
	for _, r := range records() {
		gitMu.Lock()
		repos, err := readRepos(r.Domain)
		gitMu.Unlock()
		if err != nil {
			log.Printf("git: %v", err)
		}
		for _, repo := range repos {
			if repo.Source == "push" {
				list = append(list, pushTarget{r.Domain, r.User, repo.ID})
			}
		}
	}
	pushes.Lock()
	defer pushes.Unlock()
	pushes.list = list
}

// WatchPushes non ritorna mai.
func WatchPushes() {
	refreshPushes()
	for {
		time.Sleep(3 * time.Second)
		pushes.Lock()
		list := pushes.list
		pushes.Unlock()
		for _, target := range list {
			if refs := target.collect(); len(refs) > 0 {
				if repo, err := findRepo(target.domain, target.id); err == nil {
					pushed(target.domain, repo, refs, "push", "git push")
				}
			}
		}
	}
}

// collect legge e toglie il file dell'hook. Lo scrive il sito: ci si fida solo
// per confrontarlo con il nome del ramo.
func (t pushTarget) collect() []string {
	home, err := os.OpenRoot(siteData(t.account))
	if err != nil {
		return nil
	}
	defer home.Close()
	name := filepath.Join("git", t.id+".git", pushMarker)
	if info, err := home.Lstat(name); err != nil || !info.Mode().IsRegular() {
		return nil
	}
	file, err := home.OpenFile(name, openNoWait, 0)
	if err != nil {
		return nil
	}
	defer file.Close()
	// prima di leggere: un push che arriva adesso crea un file nuovo
	if home.Remove(name) != nil {
		return nil
	}
	content := make([]byte, 64<<10)
	count, _ := file.Read(content)
	refs := []string{}
	for line := range strings.Lines(string(content[:count])) {
		if fields := strings.Fields(line); len(fields) == 3 { // vecchio, nuovo, ramo
			refs = append(refs, fields[2])
		}
	}
	return refs
}
