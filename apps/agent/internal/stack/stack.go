// Package stack installa le app sotto /nyra: scarica i pacchetti ufficiali
// firmati e li estrae senza installarli, così più serie della stessa app
// convivono. Ogni serie è un'istanza con dati, porta e servizio propri.
//
//	/nyra/server/<app>/<serie>/<versione>  programma; "current" indica quella attiva
//	/nyra/data/<app>/<serie>               dati
//	/nyra/etc/<app>/<serie>                configurazione
//	/nyra/logs/<app>/<serie>               log
//
// I web server hanno una sola versione installata e nei percorsi non c'è la
// serie: /nyra/server/nginx/<versione>, /nyra/etc/nginx.
package stack

import (
	"errors"
	"fmt"
	"log"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"nyra/agent/internal/jobs"
	"nyra/agent/internal/packages"
	"nyra/agent/internal/protocol"
)

type Version struct {
	Version       string  `json:"version"`
	Series        string  `json:"series"`
	Support       string  `json:"support"` // lts, stable, rolling, eol
	SupportEndsAt *string `json:"supportEndsAt"`
	ReleasedAt    *string `json:"releasedAt"`
	Prerelease    bool    `json:"prerelease"`

	source source
	// extensions sono quelle pubblicate per questa serie, solo per PHP
	extensions []string
}

type Instance struct {
	ID           string  `json:"id"`
	App          string  `json:"app"`
	Name         string  `json:"name"`
	Series       string  `json:"series"`
	Version      string  `json:"version"`
	Port         int     `json:"port"`
	Installed    bool    `json:"installed"`
	ServiceState *string `json:"serviceState"`
	// Extensions sono le estensioni di PHP aggiunte dal pannello, in ordine
	Extensions []string `json:"extensions"`
	Health
}

type listResult struct {
	Supported bool      `json:"supported"`
	Message   *string   `json:"message"`
	Apps      []*recipe `json:"apps"`
	Instances []listed  `json:"instances"`
	// CheckedAt, Checking e CheckFailed riguardano la ricerca di aggiornamenti
	CheckedAt   *string  `json:"checkedAt"`
	Checking    bool     `json:"checking"`
	CheckFailed []string `json:"checkFailed"`
	// Composer è vuoto senza un PHP, o finché non lo si è scaricato
	Composer []Composer `json:"composer"`
}

// plan è un'operazione pronta da eseguire.
type plan struct {
	steps []jobs.Step
	// discard toglie i file temporanei se il job non parte nemmeno
	discard func()
	// finally viene chiamata alla fine del job, con l'eventuale errore
	finally func(error)
}

// backend è il sistema reale (Linux) oppure la simulazione.
type backend interface {
	message() string // avviso da mostrare nel pannello, vuoto se non serve
	versions(app *recipe) ([]Version, error)
	instances() ([]Instance, error)
	install(app *recipe, version Version) (plan, error)
	// copyData: se l'aggiornamento di un database fallisce tornano i dati di prima.
	// to può essere la versione già installata, per cambiare le estensioni
	upgrade(app *recipe, from Instance, to Version, copyData bool, extensions []string) (plan, error)
	// modules sono quelli che un PHP carica
	modules(instance Instance) ([]string, error)
	remove(app *recipe, instance Instance, deleteData bool) (plan, error)
	service(instance Instance, action string) error
	composers() ([]Composer, error)
	// syncComposer: vedi linux.syncComposer
	syncComposer(upgrade bool, logLine func(string)) error
}

var current = sync.OnceValues(func() (backend, error) {
	switch {
	case packages.Simulated() || runtime.GOOS == "windows":
		return newSimulated(), nil
	case runtime.GOOS != "linux":
		return nil, errors.New("le installazioni sotto /nyra sono disponibili solo su Linux")
	}
	if _, err := os.Stat("/usr/bin/apt-get"); err != nil {
		return nil, errors.New("questa distribuzione non è supportata: serve apt (Debian/Ubuntu)")
	}
	if _, err := os.Stat("/run/systemd/system"); err != nil {
		return nil, errors.New("systemd non è in esecuzione: i servizi non possono essere gestiti")
	}
	return linux{}, nil
})

func List(*protocol.Request) (any, error) {
	b, unsupported := current()
	if unsupported != nil {
		message := unsupported.Error()
		return listResult{Message: &message, Apps: []*recipe{}, Instances: []listed{}, CheckFailed: []string{}, Composer: []Composer{}}, nil
	}
	instances, err := b.instances()
	if err != nil {
		return nil, err
	}
	result := listResult{Supported: true, Apps: recipes, Instances: describe(instances), Checking: checking.Load(), Composer: Composers()}
	result.CheckedAt, result.CheckFailed = checkState(instances)
	if composerFailed.Load() {
		result.CheckFailed = append(result.CheckFailed, "Composer")
	}
	if message := b.message(); message != "" {
		result.Message = &message
	}
	return result, nil
}

// Instances elenca le istanze installate. Vuoto dove non è supportato.
func Instances() ([]Instance, error) {
	b, unsupported := current()
	if unsupported != nil {
		return nil, nil
	}
	all, err := b.instances()
	return slices.DeleteFunc(all, func(i Instance) bool { return !i.Installed }), err
}

const versionsTTL = time.Hour

type knownVersions struct {
	list []Version
	at   time.Time
}

type cachedVersions struct {
	mu sync.Mutex // chi arriva durante una lettura ne aspetta il risultato
	// known è l'ultimo elenco letto, nil se non c'è. Si legge anche senza mu.
	known atomic.Pointer[knownVersions]
	// failed: l'ultima lettura è fallita
	failed atomic.Bool
}

var cache = func() map[string]*cachedVersions {
	out := map[string]*cachedVersions{}
	for _, app := range recipes {
		out[app.ID] = &cachedVersions{}
	}
	return out
}()

func versionsOf(b backend, app *recipe) ([]Version, error) {
	list, err := refresh(b, app, versionsTTL)
	if err != nil && list != nil { // meglio un elenco vecchio che nessun elenco
		log.Print(err)
		return list, nil
	}
	return list, err
}

// refresh rilegge l'elenco se è più vecchio di maxAge. In caso di errore
// restituisce anche quello che c'era, se c'era.
func refresh(b backend, app *recipe, maxAge time.Duration) ([]Version, error) {
	c := cache[app.ID]
	c.mu.Lock()
	defer c.mu.Unlock()
	known := c.known.Load()
	if known != nil && time.Since(known.at) < maxAge {
		return known.list, nil
	}
	list, err := b.versions(app)
	c.failed.Store(err != nil)
	if err != nil {
		err = fmt.Errorf("impossibile leggere le versioni di %s: %w", app.Name, err)
		if known != nil {
			return known.list, err
		}
		return nil, err
	}
	slices.SortFunc(list, func(a, b Version) int { return compare(b.Version, a.Version) })
	c.known.Store(&knownVersions{list, time.Now()})
	return list, nil
}

func Versions(request *protocol.Request) (any, error) {
	b, err := current()
	if err != nil {
		return nil, err
	}
	list, err := versionsOf(b, recipeOf(request))
	if err != nil {
		return nil, err
	}
	return map[string]any{"versions": list}, nil
}

type jobMeta struct {
	App    string `json:"app"`
	Series string `json:"series"`
	Action string `json:"action"`
}

var runner = jobs.NewRunner[jobMeta]("un'altra operazione su app o database è già in corso: attendi che finisca")

func start(p plan, meta jobMeta) (any, error) {
	started, err := runner.Start(meta, p.steps, p.finally)
	if err != nil {
		if p.discard != nil {
			p.discard()
		}
		return nil, err
	}
	return started, nil
}

// StartJob esegue i backup insieme alle installazioni, uno alla volta: un
// aggiornamento non deve fermare il database mentre lo si copia. L'unico errore
// possibile è che un altro job sia in corso.
func StartJob(i Instance, action string, steps []jobs.Step, finally func(error)) (any, error) {
	return start(plan{steps: steps, finally: finally}, jobMeta{i.App, i.Series, action})
}

func Job(request *protocol.Request) (any, error) {
	status, meta, err := runner.Get(request.Operation.Payload.String("jobId"))
	if err != nil {
		return nil, err
	}
	return struct {
		jobs.Status
		jobMeta
	}{status, meta}, nil
}

func Install(request *protocol.Request) (any, error) {
	b, app, version, existing, err := target(request)
	if err != nil {
		return nil, err
	}
	if existing != nil && existing.Installed {
		return nil, fmt.Errorf("%s è già installato (versione %s)", existing.Name, existing.Version)
	}
	// i dati conservati possono essere già nel formato della versione più nuova
	if existing != nil && app.Category == "database" && compare(version.Version, existing.Version) < 0 {
		return nil, fmt.Errorf("i dati conservati sono della versione %s: installa quella o una più recente", existing.Version)
	}
	p, err := b.install(app, version)
	if err != nil {
		return nil, err
	}
	return start(p, jobMeta{app.ID, version.Series, "install"})
}

func Upgrade(request *protocol.Request) (any, error) {
	b, app, version, existing, err := target(request)
	if err != nil {
		return nil, err
	}
	if existing == nil || !existing.Installed {
		return nil, fmt.Errorf("%s %s non è installato", app.Name, version.Series)
	}
	if compare(version.Version, existing.Version) <= 0 {
		return nil, fmt.Errorf("%s è già alla versione %s", existing.Name, existing.Version)
	}
	p, err := b.upgrade(app, *existing, version, request.Operation.Payload.Bool("copyData", true), existing.Extensions)
	if err != nil {
		return nil, err
	}
	return start(p, jobMeta{app.ID, version.Series, "upgrade"})
}

func Remove(request *protocol.Request) (any, error) {
	b, err := current()
	if err != nil {
		return nil, err
	}
	instance, err := requested(b, request)
	if err != nil {
		return nil, err
	}
	deleteData := request.Operation.Payload.Bool("deleteData", false)
	if !instance.Installed && !deleteData {
		return nil, fmt.Errorf("%s non è installato", instance.Name)
	}
	if instance.App == "redis" {
		users, err := sessionsIn(instance.Series)
		if err != nil {
			return nil, err
		}
		if len(users) > 0 {
			return nil, fmt.Errorf("%s conserva le sessioni di %s: scegli prima un altro posto, nella scheda Sessioni della sua configurazione",
				instance.Name, strings.Join(users, ", "))
		}
	}
	if sites := InUse(instance.App, instance.Series); len(sites) > 0 {
		return nil, fmt.Errorf("%s serve ancora dei siti: %s. Spostali o eliminali prima di rimuoverlo",
			instance.Name, strings.Join(sites, ", "))
	}
	p, err := b.remove(recipeOf(request), *instance, deleteData)
	if err != nil {
		return nil, err
	}
	return start(p, jobMeta{instance.App, instance.Series, "remove"})
}

func Service(request *protocol.Request) (any, error) {
	b, err := current()
	if err != nil {
		return nil, err
	}
	instance, err := requested(b, request)
	if err != nil {
		return nil, err
	}
	if !instance.Installed {
		return nil, fmt.Errorf("%s non è installato", instance.Name)
	}
	if recipeOf(request).unit == nil {
		return nil, fmt.Errorf("%s non è un servizio: si avviano le app che lo usano", instance.Name)
	}
	return nil, b.service(*instance, request.Operation.Payload.String("action"))
}

// target legge app e versione: la versione deve essere nell'indice ufficiale.
// existing è l'istanza che ne prenderebbe il posto, nil se non c'è.
func target(request *protocol.Request) (b backend, app *recipe, version Version, existing *Instance, err error) {
	if b, err = current(); err != nil {
		return
	}
	app = recipeOf(request)
	list, err := versionsOf(b, app)
	if err != nil {
		return
	}
	wanted := request.Operation.Payload.String("version")
	index := slices.IndexFunc(list, func(v Version) bool { return v.Version == wanted })
	if index < 0 {
		err = fmt.Errorf("%s %s non è pubblicato per questo sistema", app.Name, wanted)
		return
	}
	version = list[index]
	existing, err = find(b, app, version.Series)
	return
}

func requested(b backend, request *protocol.Request) (*Instance, error) {
	app, series := recipeOf(request), request.Operation.Payload.String("series")
	instance, err := find(b, app, series)
	if err == nil && instance == nil {
		err = fmt.Errorf("%s %s non è installato", app.Name, series)
	}
	return instance, err
}

func find(b backend, app *recipe, series string) (*Instance, error) {
	all, err := b.instances()
	if err != nil {
		return nil, err
	}
	for _, instance := range all {
		if instance.App == app.ID && (app.Single || instance.Series == series) {
			return &instance, nil
		}
	}
	return nil, nil
}

func newInstance(app *recipe, version string, port int) Instance {
	series := app.seriesOf(version)
	instance := Instance{
		ID: app.ID + "@" + series, App: app.ID, Name: app.Name + " " + series,
		Series: series, Version: version, Port: port, Extensions: []string{},
	}
	if app.Single {
		instance.ID, instance.Name = app.ID, app.Name
	}
	return instance
}

func (app *recipe) seriesOf(version string) string {
	if app.major {
		version, _, _ = strings.Cut(version, ".")
	}
	return seriesOf(version)
}

// seriesOf: "11.4.14" appartiene alla serie "11.4".
func seriesOf(version string) string {
	parts := strings.SplitN(version, ".", 3)
	return strings.Join(parts[:min(2, len(parts))], ".")
}

// Older: la serie (o versione) a viene prima di b.
func Older(a, b string) bool { return compare(a, b) < 0 }

// compare ordina versioni numeriche ("11.4.9" < "11.4.14"), anche doppie come
// quelle di FrankenPHP ("8.5.14-1.14.3").
func compare(a, b string) int {
	numbers := func(version string) (out []int) {
		for _, part := range strings.FieldsFunc(version, func(r rune) bool { return r == '.' || r == '-' }) {
			n, _ := strconv.Atoi(part)
			out = append(out, n)
		}
		return out
	}
	return slices.Compare(numbers(a), numbers(b))
}
