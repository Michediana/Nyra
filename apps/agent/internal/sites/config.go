package sites

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"nyra/agent/internal/protocol"
	"nyra/agent/internal/stack"
	"nyra/agent/internal/system"
)

// Le direttive che un admin aggiunge a quelle generate stanno in file a parte,
// nella cartella del sito: i salvataggi dal pannello non le toccano.

func init() {
	stack.Configuring = func(run func() error) error {
		mu.Lock()
		defer mu.Unlock()
		if err := run(); err != nil {
			return err
		}
		if currentFrontend().managed { // il php.ini di LSPHP e FrankenPHP parte da quello comune
			if warning, err := syncPHPServices(true); err != nil || warning != "" {
				log.Print(warning, err)
			}
		}
		for _, r := range records() { // la riga di comando usa lo stesso php.ini
			if err := r.syncCLI(); err != nil {
				log.Printf("ssh tools of %s: %v", r.Domain, err)
			}
		}
		return nil
	}
}

var customFiles = map[string]string{"nginx": "custom.conf", "php": "custom-php.conf"}

func (r *record) customFile(name string) string {
	return filepath.Join(siteDir(r.Domain), customFiles[name])
}

// custom sono le direttive aggiunte, vuoto se non ce ne sono.
func (r *record) custom(name string) (string, error) {
	content, err := os.ReadFile(r.customFile(name))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	return string(content), err
}

func (r *record) writeCustom(name, content string) error {
	if content == "" {
		return remove(r.customFile(name))
	}
	return system.WriteAtomic(r.customFile(name), []byte(content), 0o600)
}

// includeCustom sta prima delle altre location: tra quelle con un'espressione
// regolare vince la prima. È un file incluso, quindi una graffa di troppo è un
// errore invece di chiudere il blocco del sito.
func (r *record) includeCustom() (string, error) {
	content, err := r.custom("nginx")
	if content == "" || err != nil {
		return "", err
	}
	return "    include " + r.customFile("nginx") + ";\n", nil
}

// reservedPool: da questi dipende l'isolamento tra i siti.
var reservedPool = regexp.MustCompile(`(?mi)^\s*(\[|(?:include|user|group|listen[a-z._]*|prefix|chroot)\s*=)`)

// hasPool: il sito ha un suo gruppo di processi PHP.
func (r *record) hasPool() bool { return r.Kind == "php" && currentFrontend().managed }

func ReadConfig(request *protocol.Request) (any, error) {
	mu.Lock()
	defer mu.Unlock()
	r := readRecord(request.Operation.Payload.String("domain"))
	if r == nil {
		return nil, errNotFound
	}
	var out struct {
		Nginx     string  `json:"nginx"`
		PHP       *string `json:"php"`
		Generated string  `json:"generated"`
	}
	var err error
	if out.Nginx, err = r.custom("nginx"); err != nil {
		return nil, err
	}
	if r.hasPool() {
		text, err := r.custom("php")
		if err != nil {
			return nil, err
		}
		out.PHP = &text
	}
	generated, err := os.ReadFile(confFile(r.Domain))
	out.Generated = string(generated)
	return out, err
}

func WriteConfig(request *protocol.Request) (any, error) {
	mu.Lock()
	defer mu.Unlock()
	r := readRecord(request.Operation.Payload.String("domain"))
	if r == nil {
		return nil, errNotFound
	}
	name := request.Operation.Payload.String("name")
	content, err := stack.CleanConfig(request.Operation.Payload.String("content"))
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(content) == "" {
		content = ""
	}
	if name == "php" {
		if !r.hasPool() {
			return nil, errors.New("il sito non ha una configurazione di PHP propria")
		}
		if match := reservedPool.FindString(content); match != "" {
			return nil, fmt.Errorf("%q non si può usare qui: lo imposta Nyra per tenere separati i siti", strings.TrimSpace(match))
		}
	}
	previous, err := r.custom(name)
	if err != nil {
		return nil, err
	}
	if err := errors.Join(r.writeCustom(name, content), r.save()); err != nil {
		return nil, errors.Join(err, r.writeCustom(name, previous), r.save())
	}
	if !isEnabled(r.Domain) {
		return result("Il sito è sospeso: la configurazione verrà verificata quando lo riattivi."), nil
	}
	warning, err := testAndReload()
	if err != nil {
		return nil, rollback(err, r.writeCustom(name, previous), r.save())
	}
	if name == "nginx" && content != "" && currentFrontend().pending {
		warning = strings.TrimSpace(warning + "\nNginx non è ancora installato: le direttive verranno verificate quando lo installi.")
	}
	return result(warning), nil
}
