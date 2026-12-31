package sites

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"nyra/agent/internal/protocol"
	"nyra/agent/internal/stack"
)

// La cache delle pagine in nginx, per i siti senza OpenLiteSpeed. Salva solo ciò che
// ammettono le regole (cacherules.go). Le richieste ammesse passano a una location
// apposta; tutte le altre seguono la strada di sempre, come se la cache non ci fosse.
//
// Diversamente da LSCache l'applicazione ha l'ultima parola: nginx non salva le
// risposte con Set-Cookie o con Cache-Control private, no-cache o no-store, tiene
// copie diverse secondo Vary e segue la durata indicata dal sito, se c'è.

const (
	nginxCacheMB = 256
	// nginxCacheFreeMB: con meno spazio libero di così nginx toglie le pagine più vecchie
	nginxCacheFreeMB = 512
)

// usesNginxCache: senza regole non c'è niente da salvare.
func (r *record) usesNginxCache() bool {
	rules := r.cacheRules()
	return r.Cache && !r.usesLSPHP() && r.cacheProblem() == "" &&
		rules.Enabled && len(rules.Paths) > 0 && r.cacheRulesProblem() == ""
}

// upstreamModule è il modulo di nginx che passa le pagine al sito.
func (r *record) upstreamModule() string {
	if r.Kind == "php" && r.Engine == "nginx" {
		return "fastcgi"
	}
	return "proxy"
}

// nginxCacheID cambia con le regole, come per LSCache, e con il modulo: per nginx la
// stessa zona non può passare dall'uno all'altro.
func (r *record) nginxCacheID() string {
	sum := sha256.Sum256([]byte(r.upstreamModule() + r.cacheRulesID()))
	return hex.EncodeToString(sum[:4])
}

// uncacheable sono le intestazioni che una richiesta ammessa non deve avere: accessi,
// richieste di script, pezzi di file, e quelle con cui un visitatore potrebbe far
// scrivere al sito indirizzi suoi in una pagina che poi vedono tutti.
var uncacheable = []string{"authorization", "x_requested_with", "upgrade", "range", "forwarded", "x_forwarded_host",
	"x_forwarded_server", "x_forwarded_prefix", "x_forwarded_scheme", "x_host", "x_original_url", "x_rewrite_url",
	"x_http_method_override", "x_method_override"}

// oddURI è oddPath per $request_uri; qui escono anche i caratteri non codificati, che
// eviterebbero un'esclusione scritta con quelli codificati.
const oddURI = `[^?]*(?:%[0-7]|//|/\.|[\\;]|[^\x21-\x7e])`

// assetPath sono i file: non sono pagine, e quelli grandi riempirebbero la cache.
const assetPath = `[^?]*\.(?:css|m?js|map|png|jpe?g|gif|webp|avif|svg|ico|woff2?|ttf|otf|eot|mp4|webm|mp3|pdf|zip|gz)(?:\?|$)`

type nginxCache struct {
	outside string // fuori dal blocco server
	inside  string // nel blocco server
	gate    string // nella location che passa le richieste al sito
	pages   string // le location con la cache
}

// nginxCacheConf: pass sono le direttive con cui la location passa le richieste.
func (r *record) nginxCacheConf(f frontend, pass string) (nginxCache, error) {
	if !f.managed || !r.usesNginxCache() {
		return nginxCache{}, nil
	}
	server, err := stack.Installed("nginx", "")
	if err != nil || server == nil {
		return nginxCache{}, err
	}
	return r.nginxCacheText(server.Data(cacheFolder+"/"+r.cacheName()), pass), nil
}

func (r *record) nginxCacheText(folder, pass string) nginxCache {
	rules, module, id := r.cacheRules(), r.upstreamModule(), siteHash(r.Domain)
	zone := "nyra_" + id + "_" + r.nginxCacheID()
	durations, longest := []int{}, 24*3600
	for _, rule := range rules.Paths {
		if !slices.Contains(durations, rule.Seconds) {
			durations = append(durations, rule.Seconds)
		}
		longest = max(longest, rule.Seconds)
	}

	var out strings.Builder
	fmt.Fprintf(&out, "%s_cache_path %s levels=1:2 keys_zone=%s:1m inactive=%ds max_size=%dm min_free=%dm use_temp_path=off;\n",
		module, folder, zone, longest, nginxCacheMB, nginxCacheFreeMB)
	headers := ""
	for _, name := range uncacheable {
		headers += "|$http_" + name
	}
	fmt.Fprintf(&out, "map \"$request_method%s\" $nyra_plain_%s {\n    default \"\";\n    \"GET%s\" 1;\n}\n",
		headers, id, strings.Repeat("|", len(uncacheable)))
	// nginx non prova le espressioni su un valore vuoto: chi non ha cookie va scritto a parte
	fmt.Fprintf(&out, "map $http_cookie $nyra_anonymous_%s {\n    default \"\";\n    \"\" 1;\n    %s 1;\n}\n", id, nginxQuote("~"+rules.harmlessCookie()))
	// solo per le statistiche: perché nginx non salva una risposta ammessa
	fmt.Fprintf(&out, "map \"$upstream_http_cache_control|$upstream_http_set_cookie\" $nyra_refused_%s {\n    default \"\";\n    %s 1;\n    %s 1;\n}\n",
		id, nginxQuote(`~*^[^|]*(?:private|no-store|no-cache|max-age=0)`), nginxQuote(`~^[^|]*\|.`))
	// vince la prima che corrisponde
	fmt.Fprintf(&out, "map \"$nyra_plain_%[1]s$nyra_anonymous_%[1]s|$request_uri\" $nyra_cache_%[1]s {\n    default \"\";\n", id)
	line := func(flags, expression, value string) {
		fmt.Fprintf(&out, "    %s \"%s\";\n", nginxQuote(flags+`^11\|`+expression), value)
	}
	line("~", oddURI, "")
	line("~*", assetPath, "")
	for _, path := range rules.Exclude {
		line("~*", requestPath(path)+`(?:\?.*)?$`, "")
	}
	for _, rule := range rules.Paths {
		query := ""
		if rule.Query {
			query = `(?:\?.*)?`
		}
		line("~*", requestPath(rule.Path)+query+"$", fmt.Sprintf("@nyra_cache_%d", rule.Seconds))
	}
	out.WriteString("}\n")

	stale := "updating error timeout invalid_header http_500 http_503"
	if module == "proxy" {
		stale += " http_502 http_504"
	}
	var pages strings.Builder
	for _, seconds := range durations {
		// cache_lock: di tante richieste insieme una sola arriva al sito. Dura poco
		// perché farebbe aspettare anche per le pagine che poi non si possono salvare
		fmt.Fprintf(&pages, `    location @nyra_cache_%[1]d {
%[2]s        %[3]s_cache %[4]s;
        %[3]s_cache_key "$scheme|$host|$http_x_forwarded_proto|$http_x_forwarded_port|$request_uri";
        %[3]s_cache_valid 200 %[1]ds;
        %[3]s_cache_lock on;
        %[3]s_cache_lock_timeout 2s;
        %[3]s_cache_use_stale %[5]s;
        %[3]s_cache_background_update on;
    }
`, seconds, pass, module, zone, stale)
	}
	return nginxCache{
		outside: out.String(),
		// add_header qui e non nelle location: lì toglierebbe quelli scritti a mano
		inside: fmt.Sprintf("    error_page 418 = $nyra_cache_%s;\n    add_header X-Nyra-Cache $upstream_cache_status;\n", id),
		gate: fmt.Sprintf(`        recursive_error_pages on;
        if ($nyra_cache_%s) {
            return 418;
        }
`, id),
		pages: pages.String(),
	}
}

// cachingSites sono i siti accesi che usano la cache di nginx.
func cachingSites() []*record {
	return slices.DeleteFunc(records(), func(r *record) bool { return !r.usesNginxCache() || !isEnabled(r.Domain) })
}

// prepareNginxCaches: nginx crea la cartella di ogni sito, non quella che le contiene.
func prepareNginxCaches(sites []*record) error {
	if len(sites) == 0 {
		return nil
	}
	server, err := stack.Installed("nginx", "")
	if err != nil || server == nil {
		return err
	}
	return os.MkdirAll(server.Data(cacheFolder), 0o755)
}

// dropNginxCaches va chiamata dopo il reload: prima nginx le usa ancora.
func dropNginxCaches(sites []*record) error {
	server, err := stack.Installed("nginx", "")
	if err != nil || server == nil {
		return err
	}
	used := map[string]bool{}
	for _, r := range sites {
		used[r.cacheName()] = true
	}
	return dropFolders(*server, used)
}

// ------------------------------------------------------- cache del browser

// browserCacheProblem dice perché Nyra non può decidere la durata dei file.
func (r *record) browserCacheProblem() string {
	if r.isProxy() {
		return "I file di questo sito li serve la tua app: quanto tenerli lo decide lei, con l'intestazione Cache-Control."
	}
	return ""
}

func (r *record) usesBrowserCache() bool { return r.BrowserCache && r.browserCacheProblem() == "" }

// versioned sono i file che cambiano indirizzo quando cambiano contenuto: con un
// codice nel nome (app.3f2a9c1b.js, index-DiwrgT4a.js) o la versione tra i parametri.
// Nel dubbio non lo sono: un file tenuto per errore un anno non si aggiorna più.
const (
	versionedHex   = `[^?]*[.-](?=[0-9a-f]*[a-f])(?=[0-9a-f]*[0-9])[0-9a-f]{8,64}\.(?:[a-z0-9]+\.)?(?:css|m?js|png|jpe?g|gif|webp|avif|svg|ico|woff2?|ttf|otf|eot|mp4|webm|mp3)(?:\?|$)`
	versionedVite  = `[^?]*-(?=[A-Za-z0-9_-]*[A-Z])(?=[A-Za-z0-9_-]*[a-z])(?=[A-Za-z0-9_-]*[0-9])[A-Za-z0-9_-]{8}\.(?:css|m?js)(?:\?|$)`
	versionedQuery = `[^?]*\.(?:css|m?js|png|jpe?g|gif|webp|avif|svg|ico|woff2?|ttf|otf|eot|mp4|webm|mp3)\?(?:[^#]*&)?(?:v|ver|version|rev|id|h|hash)=[\w.-]+`
	mediaFiles     = `[^?]*\.(?:png|jpe?g|gif|webp|avif|svg|ico|woff2?|ttf|otf|eot|mp4|webm|mp3)(?:\?|$)`
	codeFiles      = `[^?]*\.(?:css|m?js)(?:\?|$)`
)

// browserCacheConf usa expires: non tocca gli add_header scritti a mano e vale solo
// per le risposte riuscite. Una durata decisa dal sito vince sempre.
func (r *record) browserCacheConf() (outside, inside string) {
	if !r.usesBrowserCache() {
		return "", ""
	}
	name := "$nyra_expires_" + siteHash(r.Domain)
	decided := "$upstream_http_cache_control$upstream_http_expires$upstream_http_set_cookie"
	if r.servesFiles() { // ciò che arriva da PHP non è un file
		decided = "$upstream_status" + decided
	}
	var out strings.Builder
	fmt.Fprintf(&out, "map \"%s|$request_uri\" %s {\n    default off;\n", decided, name)
	for _, item := range []struct{ flags, expression, value string }{
		{"~", versionedHex, "365d"}, {"~", versionedVite, "365d"}, {"~*", versionedQuery, "365d"},
		{"~*", mediaFiles, "1d"}, {"~*", codeFiles, "1h"},
	} {
		fmt.Fprintf(&out, "    %s %s;\n", nginxQuote(item.flags+`^\|`+item.expression), item.value)
	}
	out.WriteString("}\n")
	return out.String(), "    expires " + name + ";\n"
}

func WriteBrowserCache(request *protocol.Request) (any, error) {
	mu.Lock()
	defer mu.Unlock()
	return changeNginx(request, "la scelta varrà quando lo attivi", func(r *record) error {
		r.BrowserCache = request.Operation.Payload.Bool("enabled", false)
		if problem := r.browserCacheProblem(); r.BrowserCache && problem != "" {
			return errors.New(problem)
		}
		return nil
	})
}

// changeNginx applica una modifica che cambia la configurazione di nginx del sito.
func changeNginx(request *protocol.Request, later string, change func(r *record) error) (any, error) {
	domain := request.Operation.Payload.String("domain")
	previous, r := readRecord(domain), readRecord(domain)
	if r == nil || previous == nil {
		return nil, errNotFound
	}
	if err := change(r); err != nil {
		return nil, err
	}
	if err := r.save(); err != nil {
		return nil, errors.Join(err, previous.save())
	}
	if !isEnabled(domain) {
		return result("Il sito è spento: " + later + "."), nil
	}
	warning, err := testAndReload()
	if err != nil {
		return nil, rollback(err, previous.save())
	}
	return result(warning), nil
}
