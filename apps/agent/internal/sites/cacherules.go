package sites

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"nyra/agent/internal/protocol"
)

// Le regole salvano le pagine di un'applicazione che non sa usare LSCache. Nyra
// non sa quali sono personali, quindi ammette solo le richieste che non possono
// esserlo: senza cookie, a parte quelli innocui, e senza credenziali.

type cacheRules struct {
	Enabled bool        `json:"enabled"`
	Paths   []cachePath `json:"paths"`
	Exclude []string    `json:"exclude"`
	Cookies []string    `json:"cookies"` // innocui, oltre a harmlessCookies
}

type cachePath struct {
	Path    string `json:"path"`
	Seconds int    `json:"seconds"`
	Query   bool   `json:"query"` // anche con parametri: una copia per ogni combinazione
}

// harmlessCookies li scrivono statistiche e Cloudflare, il sito non li legge. Non
// ci sono quelli del consenso: alcuni siti ne fanno dipendere la pagina.
var harmlessCookies = []string{"_ga", "_ga_*", "_gid", "_gat*", "_gcl_*", "_fbp", "_fbc", "_pk_*", "_hj*",
	"_clck", "_clsk", "_uetsid", "_uetvid", "__utm*", "__cf_bm", "_cfuvid", "cf_clearance"}

func (r *record) cacheRules() cacheRules {
	if r.CacheRules == nil {
		return cacheRules{Paths: []cachePath{}, Exclude: []string{}, Cookies: []string{}}
	}
	return *r.CacheRules
}

// cacheRulesProblem dice perché il sito non può usare le regole, vuoto se può.
func (r *record) cacheRulesProblem() string {
	if r.isPrestaShop() {
		return "Con PrestaShop le regole non si possono usare: prezzi, carrello e accesso dipendono dal visitatore."
	}
	return ""
}

func (r *record) usesCacheRules() bool {
	return r.usesCache() && r.cacheRules().Enabled && r.cacheRulesProblem() == ""
}

// cacheRulesID cambia con le regole: le pagine salvate con le precedenti
// potrebbero non essere più ammesse.
func (r *record) cacheRulesID() string {
	content, _ := json.Marshal(r.cacheRules())
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:4])
}

// wildcard traduce un nome che può finire con * in un'espressione regolare.
func wildcard(name, rest string) string {
	if prefix, ok := strings.CutSuffix(name, "*"); ok {
		return regexp.QuoteMeta(prefix) + rest
	}
	return regexp.QuoteMeta(name)
}

// requestPath scrive un percorso come arriva in una richiesta: "è" diventa %C3%A8.
func requestPath(path string) string {
	var out strings.Builder
	for _, b := range []byte(path) {
		if b < 0x80 {
			out.WriteByte(b)
		} else {
			fmt.Fprintf(&out, "%%%02X", b)
		}
	}
	return wildcard(out.String(), `[^?\s]*`)
}

// harmlessCookie è l'espressione di un'intestazione Cookie con solo cookie innocui.
func (c cacheRules) harmlessCookie() string {
	names := []string{}
	for _, name := range append(append([]string{}, harmlessCookies...), c.Cookies...) {
		names = append(names, wildcard(name, `[^=;]*`))
	}
	return `^(?:\s*(?:` + strings.Join(names, "|") + `)=[^;]*(?:;|$))*$`
}

// check rifiuta ciò che toglierebbe la protezione delle sessioni di PHP.
func (c cacheRules) check() error {
	if c.Enabled && len(c.Paths) == 0 {
		return errors.New("indica almeno un percorso da salvare")
	}
	harmless := regexp.MustCompile(c.harmlessCookie())
	for _, name := range []string{"PHPSESSID", "laravel_session", "connect.sid"} {
		if harmless.MatchString(name + "=x") {
			return fmt.Errorf("tra i cookie innocui c'è %s, che identifica il visitatore: le sue pagine finirebbero agli altri", name)
		}
	}
	return nil
}

// oddPath: percorsi che OpenLiteSpeed o l'applicazione leggono diversamente da
// come sono scritti (/%61dmin, /a/../admin) e che eviterebbero le esclusioni.
const oddPath = `^\S+\s[^?\s]*(?:%[0-7]|//|/\.|\\)`

// cacheRulesConf valuta la richiesta originale (THE_REQUEST): i .htaccess di solito la
// riscrivono verso index.php. Di chi non è ammesso non basta non salvare la risposta,
// riceverebbe comunque la copia degli altri: con "vary" ne cerca una che non c'è mai.
func (r *record) cacheRulesConf() string {
	if !r.usesCacheRules() {
		return ""
	}
	rules := r.cacheRules()
	excluded := []string{}
	for _, path := range rules.Exclude {
		excluded = append(excluded, requestPath(path))
	}
	var conf strings.Builder
	conf.WriteString("    rules <<<END_rules\n")
	for i, rule := range rules.Paths {
		conf.WriteString("RewriteCond %{REQUEST_METHOD} ^GET$\nRewriteCond %{HTTP:Authorization} ^$\nRewriteCond %{HTTP:X-Requested-With} ^$\n")
		fmt.Fprintf(&conf, "RewriteCond %%{HTTP_COOKIE} %s\n", rules.harmlessCookie())
		fmt.Fprintf(&conf, "RewriteCond %%{THE_REQUEST} !%s\n", oddPath)
		if len(excluded) > 0 {
			fmt.Fprintf(&conf, "RewriteCond %%{THE_REQUEST} !^\\S+\\s(?:%s)(?:\\?\\S*)?\\s [NC]\n", strings.Join(excluded, "|"))
		}
		query := ""
		if rule.Query {
			query = `(?:\?\S*)?`
		}
		fmt.Fprintf(&conf, "RewriteCond %%{THE_REQUEST} ^\\S+\\s%s%s\\s [NC]\n", requestPath(rule.Path), query)
		fmt.Fprintf(&conf, "RewriteRule .* - [E=Cache-Control:max-age=%d,S=%d]\n", rule.Seconds, len(rules.Paths)-i)
	}
	conf.WriteString("RewriteRule .* - [E=Cache-Control:no-cache,E=Cache-Control:vary=nyra-php]\n    END_rules\n")
	return conf.String()
}

func (r *record) isWordPress() bool {
	return r.Rewrite == "wordpress" || exists(filepath.Join(r.Root, "wp-includes", "version.php"))
}

func WriteCacheRules(request *protocol.Request) (any, error) {
	content, err := json.Marshal(request.Operation.Payload["rules"])
	if err != nil {
		return nil, err
	}
	rules := cacheRules{Paths: []cachePath{}, Exclude: []string{}, Cookies: []string{}}
	if err := json.Unmarshal(content, &rules); err != nil {
		return nil, err
	}
	return changeCache(request, func(r *record) error {
		if problem := r.cacheRulesProblem(); rules.Enabled && problem != "" {
			return errors.New(problem)
		}
		r.CacheRules = &rules
		return rules.check()
	})
}
