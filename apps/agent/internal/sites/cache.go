package sites

import (
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"

	"nyra/agent/internal/protocol"
	"nyra/agent/internal/stack"
)

// La cache delle pagine di OpenLiteSpeed (LSCache), accesa sito per sito. Salva
// solo le risposte per cui l'applicazione lo chiede con X-LiteSpeed-Cache-Control,
// di solito tramite un plugin, oppure quelle ammesse dalle regole (cacherules.go).
// Ogni sito ha la sua cartella, che leggono solo i web server.

const cacheFolder = "cachedata"

// cacheProblem dice perché il sito non può usare la cache, vuoto se può.
func (r *record) cacheProblem() string {
	if r.Kind == "static" {
		return "Un sito statico non ne ha bisogno: le sue pagine sono già pronte."
	}
	if !r.usesLSPHP() {
		if r.User == "" {
			return "Serve l'nginx di Nyra: installalo dall'App Store."
		}
		return "" // la salva nginx, che tiene separati HTTP e HTTPS
	}
	// OpenLiteSpeed salva una copia sola per HTTP e HTTPS: il rinvio a HTTPS
	// deciso dall'applicazione arriverebbe anche a chi ci è già, all'infinito
	if r.certificateReady() && !r.SSL.RedirectHTTP {
		return "Il sito risponde sia in HTTP sia in HTTPS e la cache li confonderebbe: attiva il redirect a HTTPS nella scheda SSL."
	}
	return ""
}

// usesCache riguarda LSCache; per nginx c'è usesNginxCache.
func (r *record) usesCache() bool { return r.usesLSPHP() && r.Cache && r.cacheProblem() == "" }

// cacheServer è l'app che tiene la cache del sito.
func (r *record) cacheServer() string {
	if r.usesLSPHP() {
		return "openlitespeed"
	}
	return "nginx"
}

// cacheName cambia con HTTPS: le pagine salvate prima contengono indirizzi http.
func (r *record) cacheName() string {
	if !r.usesLSPHP() {
		return r.User + "-" + r.nginxCacheID()
	}
	name := r.User
	if r.certificateReady() {
		name += "-https"
	}
	if r.usesCacheRules() {
		name += "-" + r.cacheRulesID()
	}
	return name
}

func (r *record) cacheConf(server stack.Instance) string {
	if !r.usesCache() {
		return ""
	}
	cookies := ""
	if r.usesCacheRules() { // una risposta che imposta un cookie di solito è personale
		cookies = "    respCookieCache 0\n"
	}
	return fmt.Sprintf(`  module cache {
    ls_enabled 1
    storagePath %s
    checkPublicCache 1
    checkPrivateCache 1
    enableCache 0
    enablePrivateCache 0
%s  }
`, server.Data(filepath.Join(cacheFolder, r.cacheName())), cookies)
}

// cacheRoot apre la cartella con le cache di tutti i siti. È dell'utente dei web
// server: con os.Root un collegamento messo lì non porta l'agent altrove.
func cacheRoot(server stack.Instance) (*os.Root, error) {
	if err := os.MkdirAll(server.Data(cacheFolder), 0o755); err != nil {
		return nil, err
	}
	return os.OpenRoot(server.Data(cacheFolder))
}

// prepareCaches crea le cartelle prima che OpenLiteSpeed le usi: se mancano
// quando si avvia, non salva niente e non avvisa.
func prepareCaches(server stack.Instance, sites []*record) error {
	var root *os.Root
	for _, r := range sites {
		if !r.usesCache() {
			continue
		}
		if root == nil {
			var err error
			if root, err = cacheRoot(server); err != nil {
				return err
			}
			defer root.Close()
		}
		uid, gid, err := ids(stack.WebUser)
		if err != nil {
			return err
		}
		if err := root.Mkdir(r.cacheName(), 0o750); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
		if err := root.Lchown(r.cacheName(), uid, gid); err != nil {
			return err
		}
	}
	return nil
}

// dropCaches toglie quelle che nessun sito usa più. Le altre cartelle possono
// essere di una cache accesa a mano per tutto il server.
func dropCaches(server stack.Instance, sites []*record) error {
	used := map[string]bool{}
	for _, r := range sites {
		if r.usesCache() {
			used[r.cacheName()] = true
		}
	}
	return dropFolders(server, used)
}

func dropFolders(server stack.Instance, used map[string]bool) error {
	if !exists(server.Data(cacheFolder)) {
		return nil
	}
	root, err := cacheRoot(server)
	if err != nil {
		return err
	}
	defer root.Close()
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "site-") && !used[entry.Name()] {
			err = errors.Join(err, root.RemoveAll(entry.Name()))
		}
	}
	return err
}

// emptyCache toglie i file. A nginx basta: se una pagina manca la richiede. I processi
// di OpenLiteSpeed invece tengono in memoria quelli già letti, finché non si ricarica.
func (r *record) emptyCache(server stack.Instance) error {
	root, err := cacheRoot(server)
	if err != nil {
		return err
	}
	defer root.Close()
	entries, err := fs.ReadDir(root.FS(), r.cacheName())
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	for _, entry := range entries {
		err = errors.Join(err, removeBusy(root, r.cacheName()+"/"+entry.Name()))
	}
	return err
}

// removeBusy riprova: intanto OpenLiteSpeed può aggiungere file.
func removeBusy(root *os.Root, name string) (err error) {
	for range 5 {
		if err = root.RemoveAll(name); err == nil {
			return nil
		}
	}
	return err
}

// cacheBytes è lo spazio delle pagine, senza i file nascosti in cui OpenLiteSpeed
// tiene il suo indice. I file possono sparire durante il conto.
func (r *record) cacheBytes(server stack.Instance) int64 {
	root, err := cacheRoot(server)
	if err != nil {
		return 0
	}
	defer root.Close()
	var total int64
	_ = fs.WalkDir(root.FS(), r.cacheName(), func(_ string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if info, err := entry.Info(); err == nil && info.Mode().IsRegular() && !strings.HasPrefix(entry.Name(), ".") {
			total += info.Size()
		}
		return nil
	})
	return total
}

// isPrestaShop: il suo modulo per la cache conta su ESI, che OpenLiteSpeed non ha.
// Provato con la 1.6.2: un cliente riceve le pagine con il nome di un altro.
func (r *record) isPrestaShop() bool {
	return r.Rewrite == "prestashop" || exists(filepath.Join(r.Root, "classes", "PrestaShopCollection.php"))
}

func ReadCache(request *protocol.Request) (any, error) {
	mu.Lock()
	defer mu.Unlock()
	r := readRecord(request.Operation.Payload.String("domain"))
	if r == nil {
		return nil, errNotFound
	}
	out := struct {
		Server     string  `json:"server"`
		Enabled    bool    `json:"enabled"`
		Problem    *string `json:"problem"`
		Bytes      int64   `json:"bytes"`
		PrestaShop bool    `json:"prestashop"`
		WordPress  bool    `json:"wordpress"`

		Rules        cacheRules `json:"rules"`
		RulesProblem *string    `json:"rulesProblem"`

		Browser        bool    `json:"browser"`
		BrowserProblem *string `json:"browserProblem"`
	}{Server: r.cacheServer(), Browser: r.BrowserCache, Enabled: r.Cache, PrestaShop: r.isPrestaShop(), WordPress: r.isWordPress(), Rules: r.cacheRules()}
	if problem := r.cacheRulesProblem(); problem != "" {
		out.RulesProblem = &problem
	}
	if problem := r.cacheProblem(); problem != "" {
		out.Problem = &problem
	}
	if problem := r.browserCacheProblem(); problem != "" {
		out.BrowserProblem = &problem
	}
	if r.usesCache() || r.usesNginxCache() {
		server, err := stack.Installed(r.cacheServer(), "")
		if err != nil {
			return nil, err
		}
		if server != nil {
			out.Bytes = r.cacheBytes(*server)
		}
	}
	return out, nil
}

func WriteCache(request *protocol.Request) (any, error) {
	return changeCache(request, func(r *record) error {
		r.Cache = request.Operation.Payload.Bool("enabled", false)
		if problem := r.cacheProblem(); r.Cache && problem != "" {
			return errors.New(problem)
		}
		return nil
	})
}

// changeCache applica una modifica alla cache di un sito, in OpenLiteSpeed o in nginx.
func changeCache(request *protocol.Request, change func(r *record) error) (any, error) {
	mu.Lock()
	defer mu.Unlock()
	domain := request.Operation.Payload.String("domain")
	previous, r := readRecord(domain), readRecord(domain)
	if r == nil || previous == nil {
		return nil, errNotFound
	}
	if !r.usesLSPHP() {
		return changeNginx(request, "la scelta varrà quando lo riattivi", change)
	}
	if err := change(r); err != nil {
		return nil, err
	}
	if err := r.saveSettings(); err != nil {
		return nil, err
	}
	if !isEnabled(domain) {
		return result("Il sito è sospeso: la scelta varrà quando lo riattivi."), nil
	}
	warning, err := syncEngines()
	if err != nil {
		return nil, rollback(err, previous.saveSettings())
	}
	return result(warning), nil
}

// clearCache svuota la cache del sito, se la usa.
func (r *record) clearCache() (warning string, err error) {
	server, err := stack.Installed(r.cacheServer(), "")
	if err != nil {
		return "", err
	}
	if server == nil {
		return "", fmt.Errorf("%s non è installato: installalo dall'App Store", r.cacheServer())
	}
	if err := r.emptyCache(*server); err != nil {
		return "", fmt.Errorf("la cache non è stata svuotata del tutto: %w", err)
	}
	if !r.usesLSPHP() {
		return "", nil
	}
	if err := server.Reload(); err != nil {
		log.Printf("cache of %s: %v", r.Domain, err)
		return fmt.Sprintf("OpenLiteSpeed non si è ricaricato (è in esecuzione?) e può mostrare ancora pagine vecchie: %v", err), nil
	}
	return "", nil
}

func (r *record) cacheActive() bool {
	return (r.usesCache() || r.usesNginxCache()) && isEnabled(r.Domain)
}

func ClearCache(request *protocol.Request) (any, error) {
	mu.Lock()
	defer mu.Unlock()
	r := readRecord(request.Operation.Payload.String("domain"))
	if r == nil {
		return nil, errNotFound
	}
	if !r.cacheActive() {
		return nil, errors.New("la cache di questo sito non è attiva")
	}
	warning, err := r.clearCache()
	if err != nil {
		return nil, err
	}
	return result(warning), nil
}
