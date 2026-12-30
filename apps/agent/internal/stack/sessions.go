package stack

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"nyra/agent/internal/system"
)

// Dove una versione di PHP tiene le sessioni dei suoi siti. Cosa scrivere nella
// configurazione di ogni sito lo decide il modulo sites; qui ci sono la scelta,
// accanto al php.ini, e gli utenti di Redis.

// PHPApps sono le app che eseguono il PHP dei siti.
var PHPApps = []string{"php", "lsphp", "frankenphp"}

type SessionStore struct {
	Store string  `json:"store"` // disk, memory o redis
	Redis *string `json:"redis"` // la serie di Redis
}

const sessionsFile = "sessions.json"

func (i Instance) SessionStore() (SessionStore, error) {
	out := SessionStore{Store: "disk"}
	content, err := os.ReadFile(i.Config(sessionsFile))
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err == nil {
		err = json.Unmarshal(content, &out)
	}
	return out, err
}

func (i Instance) SetSessionStore(store SessionStore) error {
	content, err := json.Marshal(store)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(i.Config(sessionsFile)), 0o755); err != nil { // manca solo nella simulazione
		return err
	}
	return system.WriteAtomic(i.Config(sessionsFile), content, 0o644)
}

// sessionsIn elenca le versioni di PHP che tengono le sessioni in questo Redis.
func sessionsIn(series string) ([]string, error) {
	out := []string{}
	for _, app := range PHPApps {
		installed, err := Series(app)
		if err != nil {
			return nil, err
		}
		for _, version := range installed {
			i, err := Installed(app, version)
			if err != nil {
				return nil, err
			}
			if i == nil { // rimossa nel frattempo
				continue
			}
			store, err := i.SessionStore()
			if err != nil {
				return nil, err
			}
			if store.Store == "redis" && store.Redis != nil && *store.Redis == series {
				out = append(out, i.Name)
			}
		}
	}
	return out, nil
}

// Modules sono quelli che questo PHP carica.
func (i Instance) Modules() ([]string, error) {
	b, err := current()
	if err != nil {
		return nil, err
	}
	return b.modules(i)
}

// SessionUser è l'utente di Redis di un sito.
type SessionUser struct {
	Name   string
	Hash   string // SHA-256 della password
	Prefix string // delle sue chiavi
}

// rules: solo le proprie chiavi e i comandi che servono alle sessioni e al loro
// blocco. Niente SCAN o KEYS: i nomi delle chiavi degli altri siti contengono i
// codici di sessione dei loro visitatori.
func (u SessionUser) rules() string {
	return "on #" + u.Hash + " ~" + u.Prefix + "* resetchannels -@all +@string +del +unlink +expire +exists +ttl +eval +evalsha +@connection -@dangerous"
}

const sessionUsersFile = "sessions.conf"

// SetSessionUsers sostituisce gli utenti dei siti. Quelli tolti si possono ancora
// usare fino a DropSessionUsers: il PHP di un sito potrebbe non averli ancora
// lasciati. L'avviso c'è se Redis non risponde: li leggerà quando riparte.
func (i Instance) SetSessionUsers(users []SessionUser) (warning string, err error) {
	previous, err := os.ReadFile(i.Config(sessionUsersFile))
	missing := errors.Is(err, fs.ErrNotExist)
	if err != nil && !missing {
		return "", err
	}
	if missing && len(users) == 0 {
		return "", nil
	}
	content, commands := "# Generato da Nyra: gli utenti con cui i siti conservano le sessioni di PHP.\n", []string{}
	for _, u := range users {
		content += "user " + u.Name + " " + u.rules() + "\n"
		commands = append(commands, "ACL SETUSER "+u.Name+" reset "+u.rules())
	}
	app, p := recipeByID(i.App), pathsOf(i)
	if string(previous) != content {
		if err := writeConfig(app, p, sessionUsersFile, content); err != nil {
			return "", err
		}
	}
	// dopo il file, senza il quale Redis non partirebbe
	included, err := p.includeSessionUsers(app)
	if err != nil || string(previous) == content && !included {
		return "", err
	}
	if err := i.redisCommands(commands); err != nil {
		return fmt.Sprintf("%s non risponde: finché è fermo i siti che vi tengono le sessioni non funzionano (%v)", i.Name, err), nil
	}
	return "", nil
}

func (p paths) includeSessionUsers(app *recipe) (added bool, err error) {
	content, err := os.ReadFile(p.config("redis.conf"))
	if err != nil {
		return false, err
	}
	line := "include " + p.config(sessionUsersFile)
	if regexp.MustCompile(`(?mi)^[ \t]*` + regexp.QuoteMeta(line) + `[ \t\r]*$`).Match(content) {
		return false, nil
	}
	return true, writeConfig(app, p, "redis.conf", strings.TrimRight(string(content), "\n")+
		"\n\n# Gli utenti con cui i siti conservano le sessioni di PHP, riscritti dal pannello.\n"+line+"\n")
}

// DropSessionUsers toglie da Redis gli utenti dei siti che non sono in keep.
func (i Instance) DropSessionUsers(prefix string, keep []SessionUser) error {
	if _, err := os.Stat(i.Config(sessionUsersFile)); err != nil || serviceState(pathsOf(i).service()) != "active" {
		return nil // da fermo li ha già dimenticati
	}
	output, err := i.redis("ACL USERS\n")
	if err != nil {
		return err
	}
	commands := []string{}
	for name := range strings.FieldsSeq(output) {
		if strings.HasPrefix(name, prefix) && !slices.ContainsFunc(keep, func(u SessionUser) bool { return u.Name == name }) {
			commands = append(commands, "ACL DELUSER "+name)
		}
	}
	if len(commands) == 0 {
		return nil
	}
	_, err = i.redis(strings.Join(commands, "\n") + "\n")
	return err
}

// redisCommands esegue comandi che rispondono OK.
func (i Instance) redisCommands(commands []string) error {
	if len(commands) == 0 {
		return nil
	}
	output, err := i.redis(strings.Join(commands, "\n") + "\n")
	if err != nil {
		return err
	}
	for line := range strings.Lines(output) {
		if line = strings.TrimSpace(line); line != "" && line != "OK" {
			return errors.New(line)
		}
	}
	return nil
}

// redis passa tutto dallo stdin: tra gli argomenti la password la vedrebbero
// tutti gli utenti del sistema.
func (i Instance) redis(input string) (string, error) {
	password, err := i.RedisPassword()
	if err != nil {
		return "", err
	}
	if password != "" {
		input = "AUTH " + password + "\n" + input
	}
	stdout, stderr, err := system.Exec([]byte(input), i.Client("redis-cli"), "-s", i.Socket())
	if err != nil {
		return "", errors.New(strings.TrimSpace(stderr + "\n" + err.Error()))
	}
	return stdout, nil
}
