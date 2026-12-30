package stack

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"nyra/agent/internal/jobs"
	"nyra/agent/internal/protocol"
	"nyra/agent/internal/system"
)

// Composer è un programma solo, comune a tutti i siti, che gira con il PHP di
// ognuno. Arriva da sé con il primo PHP e sta in:
//
//	/nyra/server/composer/latest/composer.phar  l'ultima versione stabile
//	/nyra/server/composer/2.2/composer.phar     la LTS, solo se c'è un PHP troppo vecchio per l'altra
//	/nyra/server/composer/releases.json         le versioni di ognuna
//
// I percorsi non contengono la versione completa: un aggiornamento vale subito
// per tutti i siti.

// Chiave 161DFBE342889F01DDAC4E61CBB3D576F2A0946F, "Packagist Conductors". Firma
// i .asc pubblicati accanto a ogni versione su https://getcomposer.org/download.
//
//go:embed keys/composer.asc
var composerKey []byte

const composerSite = "https://getcomposer.org"

type composerRelease struct {
	Version string `json:"version"`
	MinPHP  int    `json:"min-php"` // nel formato di PHP_VERSION_ID, 70205
	LTS     bool   `json:"lts"`
	// SupportEndsAt è YYYY-MM-DD, nil se non è decisa
	SupportEndsAt *string `json:"maintenance-until"`
}

func (r composerRelease) folder() string {
	if r.LTS {
		return seriesOf(r.Version)
	}
	return "latest"
}

// Composer è una versione installata, come la vede il pannello.
type Composer struct {
	Version       string  `json:"version"`
	Update        *string `json:"update"`
	SupportEndsAt *string `json:"supportEndsAt"`
}

var (
	composerMu     sync.Mutex // un download alla volta
	composerKnown  atomic.Pointer[[]composerRelease]
	composerFailed atomic.Bool
	// recheck anticipa il prossimo controllo periodico
	recheck = make(chan struct{}, 1)
)

// ComposerChanged viene chiamata quando cambiano le versioni installate. La
// imposta il modulo dei siti, che prepara il comando per ognuno.
var ComposerChanged = func() {}

func composerDir() string { return filepath.Join(system.Home(), "server", "composer") }

func composerFile(folder string) string {
	return filepath.Join(composerDir(), folder, "composer.phar")
}

func composerRecord() string { return filepath.Join(composerDir(), "releases.json") }

// installedComposers sono le versioni presenti, per cartella.
func installedComposers() (map[string]composerRelease, error) {
	out := map[string]composerRelease{}
	content, err := os.ReadFile(composerRecord())
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(content, &out); err != nil {
		return nil, fmt.Errorf("%s: %w", composerRecord(), err)
	}
	maps.DeleteFunc(out, func(folder string, _ composerRelease) bool {
		_, err := os.Stat(composerFile(folder))
		return err != nil
	})
	return out, nil
}

// phpID: "8.5.14-1.14.3" (FrankenPHP) diventa 80514.
func phpID(version string) int {
	version, _, _ = strings.Cut(version, "-")
	id := 0
	for i, part := range append(strings.Split(version, "."), "0", "0")[:3] {
		n, _ := strconv.Atoi(part)
		id += n * []int{10000, 100, 1}[i]
	}
	return id
}

// newestComposer è la versione più recente che funziona con quel PHP.
func newestComposer(releases []composerRelease, php int) (best composerRelease, ok bool) {
	for _, release := range releases {
		if release.MinPHP <= php && (!ok || compare(release.Version, best.Version) > 0) {
			best, ok = release, true
		}
	}
	return best, ok
}

// ComposerFor restituisce il programma e la versione adatti a un PHP, vuoti se
// Composer non c'è ancora.
func (i Instance) ComposerFor() (program, version string, err error) {
	installed, err := installedComposers()
	if err != nil {
		return "", "", err
	}
	best, ok := newestComposer(slices.Collect(maps.Values(installed)), phpID(i.Version))
	if !ok {
		return "", "", nil
	}
	return composerFile(best.folder()), best.Version, nil
}

var composerVersion = regexp.MustCompile(`^\d{1,4}(\.\d{1,4}){2}$`)

func composerReleases() ([]composerRelease, error) {
	var published struct {
		Stable []composerRelease `json:"stable"`
	}
	if err := fetchJSON(composerSite+"/versions", &published); err != nil {
		return nil, err
	}
	// la versione finisce in un indirizzo e in un percorso
	out := slices.DeleteFunc(published.Stable, func(r composerRelease) bool { return !composerVersion.MatchString(r.Version) })
	if len(out) == 0 {
		return nil, errors.New("getcomposer.org non elenca nessuna versione stabile")
	}
	return out, nil
}

// syncComposer scarica ciò che manca ai PHP installati. Una versione già
// presente si aggiorna solo con upgrade; senza più PHP, Composer sparisce.
func (l linux) syncComposer(upgrade bool, logLine func(string)) (err error) {
	composerMu.Lock()
	changed := false
	defer func() {
		composerMu.Unlock()
		composerFailed.Store(err != nil)
		if changed {
			ComposerChanged()
		}
	}()
	instances, err := l.instances()
	if err != nil {
		return err
	}
	versions := []int{}
	for _, instance := range instances {
		if instance.Installed && recipeByID(instance.App).Category == "php" {
			versions = append(versions, phpID(instance.Version))
		}
	}
	installed, err := installedComposers()
	if err != nil {
		return err
	}
	if len(versions) == 0 {
		changed = len(installed) > 0
		return os.RemoveAll(composerDir())
	}
	releases, err := composerReleases()
	if err != nil {
		return err
	}
	composerKnown.Store(&releases)

	wanted := map[string]composerRelease{}
	for _, php := range versions {
		if release, ok := newestComposer(releases, php); ok {
			wanted[release.folder()] = release
		}
	}
	for folder, release := range wanted {
		if have, ok := installed[folder]; ok && (!upgrade || compare(release.Version, have.Version) <= 0) {
			continue
		}
		if err := downloadComposer(release, logLine); err != nil {
			return err
		}
		installed[folder] = release
		changed = true
		if err := saveComposers(installed); err != nil {
			return err
		}
	}
	if !upgrade {
		return nil
	}
	for folder := range installed { // non serve più a nessun PHP
		if _, ok := wanted[folder]; !ok {
			delete(installed, folder)
			changed = true
			if err := errors.Join(saveComposers(installed), os.RemoveAll(filepath.Join(composerDir(), folder))); err != nil {
				return err
			}
		}
	}
	return nil
}

func saveComposers(installed map[string]composerRelease) error {
	content, err := json.MarshalIndent(installed, "", "  ")
	if err != nil {
		return err
	}
	return system.WriteAtomic(composerRecord(), content, 0o644)
}

var composerConstant = regexp.MustCompile(`VERSION = '(\d[^']*)'`)

// downloadComposer scarica e verifica una versione, poi la mette al posto di
// quella che c'era. Chi la sta usando continua con il file che ha già aperto.
func downloadComposer(release composerRelease, logLine func(string)) error {
	dir, err := os.MkdirTemp("", "nyra-composer-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	url := composerSite + "/download/" + release.Version + "/composer.phar"
	logLine(url)
	file := filepath.Join(dir, "composer.phar")
	for suffix, limit := range map[string]int64{"": 32 << 20, ".asc": 1 << 20} {
		if err := download(url+suffix, file+suffix, limit); err != nil {
			return err
		}
	}
	keyring, err := keyringOf(composerKey, dir, logLine)
	if err != nil {
		return err
	}
	if err := execute(logLine, "", "gpgv", "--keyring", keyring, file+".asc", file); err != nil {
		return badSignature("composer.phar", err)
	}
	content, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	// la firma non copre la versione: potrebbe essere un file autentico ma vecchio
	if match := composerConstant.FindSubmatch(content); match == nil || string(match[1]) != release.Version {
		return fmt.Errorf("getcomposer.org ha dato una versione diversa dalla %s richiesta", release.Version)
	}
	target := composerFile(release.folder())
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	return system.WriteAtomic(target, content, 0o755)
}

// composerStep segue l'installazione di un PHP, che riesce anche senza Composer.
func composerStep(b backend) jobs.Step {
	return step("preparo Composer", func(logLine func(string)) error {
		if err := b.syncComposer(false, logLine); err != nil {
			logLine("Composer non è stato scaricato, Nyra riproverà tra poco: " + err.Error())
			time.AfterFunc(retryAfter, func() {
				select {
				case recheck <- struct{}{}:
				default:
				}
			})
		}
		return nil
	})
}

// EnsureComposer lo scarica se manca, per chi sta per usarlo.
func EnsureComposer(logLine func(string)) error {
	b, err := current()
	if err != nil {
		return err
	}
	return b.syncComposer(false, logLine)
}

func (linux) composers() ([]Composer, error) {
	installed, err := installedComposers()
	if err != nil {
		return nil, err
	}
	out := []Composer{}
	for _, folder := range slices.Sorted(maps.Keys(installed)) {
		out = append(out, describeComposer(installed[folder]))
	}
	slices.SortFunc(out, func(a, b Composer) int { return compare(b.Version, a.Version) })
	return out, nil
}

// describeComposer aggiunge ciò che dice l'ultimo controllo, senza usare la rete.
func describeComposer(have composerRelease) Composer {
	out := Composer{Version: have.Version, SupportEndsAt: have.SupportEndsAt}
	if known := composerKnown.Load(); known != nil {
		for _, release := range *known {
			if release.folder() != have.folder() {
				continue
			}
			out.SupportEndsAt = release.SupportEndsAt
			if compare(release.Version, have.Version) > 0 {
				out.Update = &release.Version
			}
		}
	}
	return out
}

// Composers elenca le versioni installate, senza usare la rete.
func Composers() []Composer {
	b, unsupported := current()
	if unsupported != nil {
		return []Composer{}
	}
	list, err := b.composers()
	if err != nil {
		log.Printf("composer: %v", err)
		return []Composer{}
	}
	return list
}

func UpgradeComposer(*protocol.Request) (any, error) {
	b, err := current()
	if err != nil {
		return nil, err
	}
	if len(Composers()) == 0 {
		return nil, errors.New("Composer non è installato: arriva insieme a PHP")
	}
	return start(plan{steps: []jobs.Step{step("aggiorno Composer", func(logLine func(string)) error {
		if err := b.syncComposer(true, logLine); err != nil {
			return err
		}
		for _, item := range Composers() {
			logLine("Composer " + item.Version)
		}
		return nil
	})}}, jobMeta{"composer", "", "upgrade"})
}
