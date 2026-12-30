package sites

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"nyra/agent/internal/jobs"
	"nyra/agent/internal/protocol"
	"nyra/agent/internal/stack"
	"nyra/agent/internal/system"
)

// Le sessioni di PHP possono stare sul disco, in RAM o in Redis. Si sceglie per
// ogni versione di PHP e vale per tutti i suoi siti, ma ogni sito vede solo le
// sue: ha una cartella sua o, in Redis, un utente che legge solo le sue chiavi.

const (
	// tutte le sessioni in RAM insieme; ne occupa solo quanta ne serve
	ramSessionsMB = 256
	// redisUsers è l'inizio del nome degli utenti di Redis dei siti
	redisUsers = "nyra-site-"
)

func ramSessions() string { return filepath.Join(system.SiteData(), "ramsessions") }

// sessionStore è dove il sito tiene le sessioni; redis è l'istanza, nil se non è lì.
func (r *record) sessionStore() (store string, redis *stack.Instance, err error) {
	instance, err := stack.Installed(r.phpApp(), *r.PHPVersion)
	if err != nil || instance == nil {
		return "disk", nil, err
	}
	saved, err := instance.SessionStore()
	if err != nil {
		return "", nil, err
	}
	if saved.Store == "redis" {
		// può essere stato tolto mentre anche questo PHP non era installato
		if redis, err = stack.Installed("redis", *saved.Redis); err != nil || redis == nil {
			return "disk", nil, err
		}
	}
	return saved.Store, redis, nil
}

type iniValue struct{ name, value string }

// sessionINI sono le direttive del sito. Una scritta a mano nella configurazione
// del sito vince, e allora le altre sono quelle per il disco.
func (r *record) sessionINI() ([]iniValue, error) {
	custom, err := r.custom("php")
	if err != nil {
		return nil, err
	}
	store, redis, err := r.sessionStore()
	if err != nil {
		return nil, err
	}
	byHand := customSessions(custom)
	if byHand {
		store = "disk"
	}
	out := []iniValue{{"session.save_handler", "files"}, {"session.save_path", siteData(r.User) + "/sessions"}}
	switch store {
	case "memory":
		out[1].value = filepath.Join(ramSessions(), r.User)
	case "redis":
		password, err := r.sessionPassword()
		if err != nil {
			return nil, err
		}
		user := r.sessionUser(password)
		out = []iniValue{{"session.save_handler", "redis"},
			{"session.save_path", fmt.Sprintf("unix://%s?auth[user]=%s&auth[pass]=%s&prefix=%s", redis.Socket(), user.Name, password, user.Prefix)},
			// come con i file, due richieste dello stesso visitatore non si
			// sovrascrivono i dati. Un blocco dimenticato scade da sé
			{"redis.session.locking_enabled", "1"},
			{"redis.session.lock_expire", "60"},
			{"redis.session.lock_wait_time", "20000"}, // microsecondi
			{"redis.session.lock_retries", "3500"}}
	}
	if byHand {
		out = slices.DeleteFunc(out, func(v iniValue) bool { return setsPHP(custom, v.name) })
	}
	return out, nil
}

func customSessions(custom string) bool {
	return setsPHP(custom, "session.save_handler") || setsPHP(custom, "session.save_path")
}

func (r *record) sessionUser(password string) stack.SessionUser {
	sum := sha256.Sum256([]byte(password))
	return stack.SessionUser{Name: "nyra-" + r.User, Hash: hex.EncodeToString(sum[:]), Prefix: "nyra:sessions:" + r.User + ":"}
}

// sessionPassword si ricava da un segreto di Nyra, così non va conservata.
func (r *record) sessionPassword() (string, error) {
	path := filepath.Join(system.Home(), "panel", "sessions.key")
	secret, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		secret = []byte(rand.Text() + rand.Text())
		if err = os.MkdirAll(filepath.Dir(path), 0o755); err == nil {
			err = system.WriteAtomic(path, secret, 0o600)
		}
	}
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(r.User))
	return hex.EncodeToString(mac.Sum(nil)), nil
}

// sessionNeeds è ciò che serve a tutti i siti, anche spenti: riaccendendoli i
// visitatori ritrovano le sessioni.
type sessionNeeds struct {
	memory []string // gli utenti dei siti
	redis  map[string][]stack.SessionUser
}

func readSessionNeeds() (out sessionNeeds, err error) {
	out.redis = map[string][]stack.SessionUser{}
	for _, r := range records() {
		if r.Kind != "php" || r.User == "" || r.PHPVersion == nil {
			continue
		}
		store, redis, err := r.sessionStore()
		if err != nil {
			return out, err
		}
		switch store {
		case "memory":
			out.memory = append(out.memory, r.User)
		case "redis":
			password, err := r.sessionPassword()
			if err != nil {
				return out, err
			}
			out.redis[redis.Series] = append(out.redis[redis.Series], r.sessionUser(password))
		}
	}
	return out, nil
}

// prepareSessions va chiamata prima che PHP usi la configurazione nuova,
// dropSessions quando non usa più quella vecchia.
func prepareSessions() (warning string, err error) {
	needs, err := readSessionNeeds()
	if err != nil {
		return "", err
	}
	if len(needs.memory) > 0 {
		if err := mountSessions(needs.memory); err != nil {
			return "", fmt.Errorf("la cartella in RAM per le sessioni non è pronta: %w", err)
		}
	}
	warnings := []string{}
	err = eachRedis(func(i *stack.Instance) error {
		warning, err := i.SetSessionUsers(needs.redis[i.Series])
		if warning != "" {
			warnings = append(warnings, warning)
		}
		return err
	})
	return strings.Join(warnings, "\n"), err
}

func dropSessions() error {
	needs, err := readSessionNeeds()
	if err != nil {
		return err
	}
	return errors.Join(cleanRAMSessions(needs.memory), eachRedis(func(i *stack.Instance) error {
		return i.DropSessionUsers(redisUsers, needs.redis[i.Series])
	}))
}

func eachRedis(run func(i *stack.Instance) error) error {
	installed, err := stack.Series("redis")
	if err != nil {
		return err
	}
	for _, series := range installed {
		instance, err := stack.Installed("redis", series)
		if err != nil {
			return err
		}
		if err := run(instance); err != nil {
			return fmt.Errorf("%s: %w", instance.Name, err)
		}
	}
	return nil
}

// ------------------------------------------------------------------- in RAM

const ramFolders = "/etc/tmpfiles.d/nyra-sessions.conf"

func ramMount() (string, error) {
	stdout, stderr, err := system.Exec(nil, "systemd-escape", "--path", "--suffix=mount", ramSessions())
	if err != nil {
		return "", errors.New(detail(stderr, err))
	}
	return strings.TrimSpace(stdout), nil
}

// mountSessions prepara una cartella in RAM con una dimensione massima: con le
// sessioni un sito non può esaurire la memoria del server. All'avvio la rifà
// systemd, anche senza l'agent.
func mountSessions(users []string) error {
	name, err := ramMount()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(ramSessions(), 0o711); err != nil {
		return err
	}
	changed, err := writeUnit("/etc/systemd/system/"+name, fmt.Sprintf(`# Creato da Nyra: viene riscritto dal pannello.
[Unit]
Description=Sessioni di PHP in RAM (Nyra)

[Mount]
What=nyra-sessions
Where=%s
Type=tmpfs
Options=size=%dm,mode=0711,nosuid,nodev,noexec

[Install]
WantedBy=local-fs.target
`, ramSessions(), ramSessionsMB))
	if err != nil {
		return err
	}
	if changed {
		if err := errors.Join(systemctl("daemon-reload"), systemctl("enable", name)); err != nil {
			return err
		}
	}
	if systemctl("is-active", "--quiet", name) != nil {
		if err := systemctl("start", name); err != nil {
			return err
		}
	}
	folders, missing := "# Creato da Nyra: viene riscritto dal pannello.\n", false
	for _, user := range users {
		folder := filepath.Join(ramSessions(), user)
		folders += fmt.Sprintf("d %s 0700 %s %s -\n", folder, user, user)
		missing = missing || !exists(folder)
	}
	if changed, err = writeUnit(ramFolders, folders); err != nil || !changed && !missing {
		return err
	}
	if _, stderr, err := system.Exec(nil, "systemd-tmpfiles", "--create", ramFolders); err != nil {
		return errors.New(detail(stderr, err))
	}
	return nil
}

// cleanRAMSessions toglie le cartelle che non servono più e, se non ne resta
// nessuna, anche il resto.
func cleanRAMSessions(users []string) error {
	if !exists(ramFolders) {
		return nil
	}
	name, err := ramMount()
	if err != nil {
		return err
	}
	if len(users) == 0 {
		// se qualcuno la sta ancora usando si riprova alla prossima modifica
		if err := systemctl("disable", "--now", name); err != nil {
			return err
		}
		return errors.Join(remove(ramFolders), remove("/etc/systemd/system/"+name), systemctl("daemon-reload"), remove(ramSessions()))
	}
	entries, err := os.ReadDir(ramSessions())
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !slices.Contains(users, entry.Name()) {
			if err := os.RemoveAll(filepath.Join(ramSessions(), entry.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

// ---------------------------------------------------------------- operazioni

type redisChoice struct {
	Series string `json:"series"`
	Name   string `json:"name"`
	Active bool   `json:"active"`
}

type sessionsResult struct {
	stack.SessionStore
	Sites []string `json:"sites"`
	// Custom sono i siti che hanno una loro scelta scritta a mano
	Custom   []string      `json:"custom"`
	Choices  []redisChoice `json:"choices"`
	MemoryMB int           `json:"memoryMb"`
}

// phpInstance è la versione di PHP indicata, insieme a tutte le app installate.
func phpInstance(payload protocol.Object) (*stack.Instance, []stack.Instance, error) {
	app, series := payload.String("app"), payload.String("series")
	if !slices.Contains(stack.PHPApps, app) {
		return nil, nil, errors.New("le sessioni si scelgono per le versioni di PHP")
	}
	all, err := stack.Instances()
	if err != nil {
		return nil, nil, err
	}
	index := slices.IndexFunc(all, func(i stack.Instance) bool { return i.App == app && i.Series == series })
	if index < 0 {
		return nil, nil, fmt.Errorf("%s %s non è installato", phpNames[app], series)
	}
	return &all[index], all, nil
}

func active(i stack.Instance) bool { return i.ServiceState != nil && *i.ServiceState == "active" }

func Sessions(request *protocol.Request) (any, error) {
	instance, all, err := phpInstance(request.Operation.Payload)
	if err != nil {
		return nil, err
	}
	out := sessionsResult{Sites: []string{}, Custom: []string{}, Choices: []redisChoice{}, MemoryMB: ramSessionsMB}
	if out.SessionStore, err = instance.SessionStore(); err != nil {
		return nil, err
	}
	for _, i := range all {
		if i.App == "redis" {
			out.Choices = append(out.Choices, redisChoice{i.Series, i.Name, active(i)})
		}
	}
	for _, r := range records() {
		if r.Kind != "php" || r.User == "" || r.phpApp() != instance.App || *r.PHPVersion != instance.Series {
			continue
		}
		custom, err := r.custom("php")
		if err != nil {
			return nil, err
		}
		if customSessions(custom) {
			out.Custom = append(out.Custom, r.Domain)
		} else {
			out.Sites = append(out.Sites, r.Domain)
		}
	}
	return out, nil
}

// WriteSessions sposta le sessioni dei siti di una versione di PHP. Quelle aperte
// restano dov'erano: i visitatori devono accedere di nuovo.
func WriteSessions(request *protocol.Request) (any, error) {
	payload := request.Operation.Payload
	instance, all, err := phpInstance(payload)
	if err != nil {
		return nil, err
	}
	store := stack.SessionStore{Store: payload.String("store")}
	label := map[string]string{"disk": "sul disco", "memory": "in RAM"}[store.Store]
	if store.Store == "redis" {
		store.Redis = payload.OptionalString("redis")
		index := slices.IndexFunc(all, func(i stack.Instance) bool {
			return i.App == "redis" && store.Redis != nil && i.Series == *store.Redis
		})
		switch {
		case index < 0:
			return nil, errors.New("scegli una versione di Redis installata")
		case !active(all[index]):
			return nil, fmt.Errorf("%s è fermo: avvialo prima di tenerci le sessioni", all[index].Name)
		}
		modules, err := instance.Modules()
		if err != nil {
			return nil, err
		}
		if !stack.Simulated() && !slices.Contains(modules, "redis") {
			return nil, fmt.Errorf("%s non carica l'estensione redis", instance.Name)
		}
		label = "in " + all[index].Name
	}
	return stack.StartJob(*instance, "config", []jobs.Step{{Label: "tengo le sessioni di " + instance.Name + " " + label,
		Run: func(logLine func(string)) error { return applySessions(*instance, store, logLine) }}}, nil)
}

func applySessions(instance stack.Instance, store stack.SessionStore, logLine func(string)) error {
	mu.Lock()
	defer mu.Unlock()
	previous, err := instance.SessionStore()
	if err != nil {
		return err
	}
	if err := instance.SetSessionStore(store); err != nil {
		return err
	}
	warning, err := syncEngines()
	if err != nil {
		logLine("rimetto la scelta di prima")
		return rollback(err, instance.SetSessionStore(previous))
	}
	for line := range strings.Lines(warning) {
		logLine("attenzione: " + strings.TrimSpace(line))
	}
	logLine("fatto")
	return nil
}

func logDropSessions() {
	if err := dropSessions(); err != nil {
		log.Printf("cleaning old sessions: %v", err)
	}
}
