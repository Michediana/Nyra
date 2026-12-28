package sites

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"nyra/agent/internal/protocol"
	"nyra/agent/internal/system"
)

// Il WAF di un sito sono direttive nel suo stesso file di nginx: nessun processo
// in più, e chi non lo usa non ne ha traccia. Guarda indirizzo e User-Agent, non
// il corpo delle richieste, che nginx da solo non sa leggere.
//
// Ogni gruppo di regole è una map che vale il nome del gruppo se la richiesta
// corrisponde. nginx le calcola solo quando servono, una volta per richiesta.

type wafSettings struct {
	Mode              string         `json:"mode"` // off, observe, block
	Rules             []string       `json:"rules"`
	RequestsPerSecond *int           `json:"requestsPerSecond"` // per indirizzo IP; nil senza limite
	LoginsPerMinute   *int           `json:"loginsPerMinute"`
	Allow             []string       `json:"allow"`
	Block             []string       `json:"block"`
	Exceptions        []wafException `json:"exceptions"`
	Cloudflare        bool           `json:"cloudflare"`
}

// wafException toglie una regola, o tutte con "", da un percorso; se finisce con
// "*" anche da quelli che iniziano così.
type wafException struct {
	Path string `json:"path"`
	Rule string `json:"rule"`
}

func wafDefaults() wafSettings {
	requests, logins := 20, 10
	return wafSettings{Mode: "off", Rules: []string{"files", "sqli", "xss", "traversal", "code", "scanner"},
		RequestsPerSecond: &requests, LoginsPerMinute: &logins, Allow: []string{}, Block: []string{}, Exceptions: []wafException{}}
}

func (r *record) waf() wafSettings {
	if r.WAF == nil {
		return wafDefaults()
	}
	return *r.WAF
}

// ---------------------------------------------------------------------- regole

// Pezzi delle espressioni: ogni carattere anche codificato, una o più volte
// ("'", "%27", "%2527").
const (
	wafSpace = `(?:%(?:25)*(?:20|0[9a-d])|[+\s]|/\*[^*]{0,60}\*/)`
	wafQuote = `(?:['"]|%(?:25)*2[27])`
	wafOpen  = `(?:\(|%(?:25)*28)`
	wafLess  = `(?:<|%(?:25)*3c)`
	wafEqual = `(?:=|%(?:25)*3d)`
	wafDot   = `(?:\.|%(?:25)*2e)`
	wafSlash = `(?:[/\\]|%(?:25)*(?:2f|5c))`
	wafColon = `(?::|%(?:25)*3a)`
	wafEnd   = `(?:;|\||%(?:25)*(?:3b|7c)|` + "`" + `|%(?:25)*60)`
	wafStart = `(?<![a-z_])`
)

// wafRules: ogni espressione si applica a "percorso|valore". Il percorso è quello
// decodificato, e serve anche alle eccezioni; il valore è in wafValues.
var wafRules = []struct {
	name  string
	value string
	any   []string
}{
	{"files", "$request_uri", []string{
		`^[^|]*/\.(?:env|git|svn|hg|aws|ssh|docker|npmrc|htpasswd|htaccess|ds_store|vscode|idea|bash_history)`,
		`^[^|]*\.(?:sql|sqlite3?|bak|old|orig|swp|swo|dump|tfstate|pem|ppk)(?:\.(?:gz|zip|bz2|xz|7z))?\|`,
		`^[^|]*/(?:backup[\w.-]*|dump[\w.-]*|db|database|www|public_html|htdocs|wwwroot)\.(?:zip|rar|7z|tar|tgz|gz|bz2)(?:\.(?:gz|bz2|xz))?\|`,
		`^[^|]*/(?:wp-config|configuration|config\.inc|parameters)\.(?:php|ya?ml)(?:[.~_-][^|/]*)\|`,
		`^[^|]*/wp-config\.php\|`,
		`^[^|]*/(?:phpinfo|c99|r57|wso|b374k|alfa|webshell|shell|cmd)\.php\|`,
		`^[^|]*/(?:composer\.(?:json|lock)|id_(?:rsa|dsa|ed25519))\|`,
		`^[^|]*/vendor/(?:phpunit|composer)/`,
	}},
	{"sqli", "$request_uri", []string{
		`union(?:` + wafSpace + `|` + wafOpen + `)+(?:(?:all|distinct)(?:` + wafSpace + `|` + wafOpen + `)+)?select`,
		`information_schema`,
		wafStart + `(?:benchmark|extractvalue|updatexml|load_file|pg_sleep)` + wafSpace + `*` + wafOpen,
		wafStart + `sleep` + wafSpace + `*` + wafOpen + wafSpace + `*\d`,
		wafQuote + `(?:` + wafSpace + `|\)|%(?:25)*29)*(?:or|and|\|\||%(?:25)*7c%(?:25)*7c)` + wafSpace + `(?:` + wafSpace + `|` + wafOpen + `)*(?:` + wafQuote + `|\d)`,
		`select` + wafSpace + `[^|]{1,80}?` + wafSpace + `from` + wafSpace + `+(?:wp_|ps_|mysql` + wafDot + `|users(?![a-z]))`,
		`into` + wafSpace + `+(?:out|dump)file`,
		`(?:;|%(?:25)*3b)` + wafSpace + `*(?:drop|alter|truncate)` + wafSpace + `+(?:table|database)`,
		`waitfor` + wafSpace + `+delay`,
		`xp_cmdshell`,
	}},
	{"xss", "$request_uri", []string{
		wafLess + wafSpace + `*(?:/|%(?:25)*2f)?(?:script|iframe|object|embed|applet|base|meta)(?![a-z])`,
		wafLess + wafSpace + `*[a-z]{1,12}(?![a-z]).{0,200}?[^a-z]on[a-z]{3,20}` + wafSpace + `*` + wafEqual,
		wafQuote + wafSpace + `*on(?:error|load|click|mouseover|focus|toggle)` + wafSpace + `*` + wafEqual,
		wafStart + `javascript` + wafSpace + `*` + wafColon + `.{0,80}?(?:` + wafOpen + `|` + wafEqual + `)`,
		wafStart + `document` + wafDot + `(?:cookie|domain)(?![a-z])`,
	}},
	{"traversal", "$request_uri", []string{
		`(?:` + wafDot + `{2}` + wafSlash + `){2}`,
		wafSlash + `etc` + wafSlash + `(?:passwd|shadow|group|hosts)(?![a-z])`,
		wafSlash + `proc` + wafSlash + `self` + wafSlash,
		wafSlash + `(?:win|boot)` + wafDot + `ini(?![a-z])`,
		wafStart + `(?:php|phar|expect|zip|glob)` + wafColon + wafSlash + `{2}`,
		`%(?:25)*00`,
	}},
	{"code", "$request_uri", []string{
		wafStart + `(?:base64_decode|shell_exec|passthru|proc_open|popen|phpinfo|assert|eval|system)` + wafOpen,
		`(?:\$|%(?:25)*24)(?:\{|%(?:25)*7b)` + wafSpace + `*(?:jndi|lower|upper|env)` + wafColon,
		wafEnd + wafSpace + `*(?:wget|curl|bash|sh|nc|python3?|perl|whoami|uname)(?:` + wafSpace + `|` + wafEnd + `|$)`,
		wafEnd + wafSpace + `*cat` + wafSpace + `+` + wafSlash,
		`allow_url_include|auto_prepend_file|invokefunction|eval-stdin` + wafDot + `php`,
		wafLess + `(?:\?|%(?:25)*3f)(?:php(?![a-z])|=|%(?:25)*3d)`,
		`^/cgi-bin/`,
		// lettere e cifre codificate: nessun browser lo fa, serve a nascondersi
		`(?:%(?:3[0-9]|[46][1-9a-f]|[57][0-9a]).{0,40}?){3}`,
	}},
	{"scanner", "$http_user_agent", []string{
		`^[^|]*\|.*(?:sqlmap|nikto|nuclei|wpscan|acunetix|netsparker|dirbuster|gobuster|feroxbuster|ffuf|wfuzz|havij|openvas|nessus|arachni|w3af|masscan|zgrab|nmap|commix|xsser|joomscan|whatweb|jaeles)`,
		`^[^|]*\|.*(?:\$\{jndi:|\(\)\s*\{)`,
	}},
	{"xmlrpc", "$request_uri", []string{`^/xmlrpc\.php\|`}},
}

// wafLogin sono le pagine di accesso più comuni, su "ip|metodo|percorso|argomenti".
const wafLogin = `^\|POST\|(?:(?:/[a-z]{2})?/(?:wp-login\.php|xmlrpc\.php|administrator/index\.php|(?:users?/|accounts?/|auth/|admin[^/|]*/)?(?:login|signin|sign-in))(?:/?\|)|.*[?&|]controller=(?:AdminLogin|authentication))`

// wafStatic non conta nel limite di richieste: una pagina ne chiede decine insieme.
const wafStatic = `\.(?:css|m?js|map|png|jpe?g|gif|webp|avif|svg|ico|woff2?|ttf|otf|eot|mp4|webm|mp3|pdf)\|$`

// Le reti da cui Cloudflare si collega: https://www.cloudflare.com/ips/
var cloudflareNetworks = strings.Fields(`173.245.48.0/20 103.21.244.0/22 103.22.200.0/22 103.31.4.0/22
	141.101.64.0/18 108.162.192.0/18 190.93.240.0/20 188.114.96.0/20 197.234.240.0/22 198.41.128.0/17 162.158.0.0/15
	104.16.0.0/13 104.24.0.0/14 172.64.0.0/13 131.0.72.0/22 2400:cb00::/32 2606:4700::/32 2803:f800::/32 2405:b500::/32
	2405:8100::/32 2a06:98c0::/29 2c0f:f248::/32`)

// -------------------------------------------------------------- configurazione

// nginxQuote scrive una stringa per nginx, che toglie le barre rovesciate.
func nginxQuote(text string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(text) + `"`
}

// except sono le righe delle eccezioni per una regola. In una map vince la prima
// espressione che corrisponde, quindi vanno in cima.
func (s wafSettings) except(rule, prefix string) string {
	var conf strings.Builder
	for _, exception := range s.Exceptions {
		if exception.Rule == "" || exception.Rule == rule {
			path, rest := strings.CutSuffix(exception.Path, "*")
			expression := regexp.QuoteMeta(path)
			if !rest {
				expression += `\|`
			}
			fmt.Fprintf(&conf, "    %s \"\";\n", nginxQuote("~^"+prefix+expression))
		}
	}
	return conf.String()
}

// conf sono le direttive da mettere fuori dal blocco server e quelle dentro.
// custom sono quelle scritte a mano: ripeterne una sarebbe un errore.
func (s wafSettings) conf(domain, logFile, custom string) (outside, inside string) {
	if s.Mode == "off" {
		return "", ""
	}
	sum := sha256.Sum256([]byte(domain))
	// nomi diversi per ogni sito: per nginx sono globali
	name := func(suffix string) string { return "waf_" + hex.EncodeToString(sum[:5]) + "_" + suffix }
	variable := func(suffix string) string { return "$" + name(suffix) }
	var out strings.Builder

	out.WriteString("geo " + variable("ip") + " {\n    default \"\";\n")
	for _, network := range s.Allow {
		fmt.Fprintf(&out, "    %s allow;\n", network)
	}
	for _, network := range s.Block {
		fmt.Fprintf(&out, "    %s block;\n", network)
	}
	out.WriteString("}\n")
	// $uri cambia con i reindirizzamenti interni, per esempio verso index.php;
	// una map invece si calcola una volta sola, all'arrivo
	fmt.Fprintf(&out, "map $uri %s {\n    default $uri;\n}\n", variable("path"))

	found := variable("ip")
	for _, rule := range wafRules {
		if !slices.Contains(s.Rules, rule.name) {
			continue
		}
		fmt.Fprintf(&out, "map \"%s|%s\" %s {\n    default \"\";\n%s", variable("path"), rule.value, variable(rule.name), s.except(rule.name, ""))
		for _, expression := range rule.any {
			fmt.Fprintf(&out, "    %s %s;\n", nginxQuote("~*"+expression), rule.name)
		}
		out.WriteString("}\n")
		found += "," + variable(rule.name)
	}
	others := "1"
	if s.Mode == "observe" {
		others = "0"
	}
	fmt.Fprintf(&out, `map "%s" %s {
    default "";
    "~^allow" "";
    "~^block" ip;
    "~^,+(?<%s>[a-z]+)" %s;
}
# un indirizzo IP bloccato a mano lo è anche mentre si osserva soltanto
map %s %s {
    default %s;
    "" 0;
    ip 1;
}
`, found, variable("rule"), name("first"), variable("first"), variable("rule"), variable("deny"), others)

	var in strings.Builder
	add := func(directive, value string) {
		if !regexp.MustCompile(`(?m)^\s*` + directive + `\s`).MatchString(custom) {
			fmt.Fprintf(&in, "    %s %s;\n", directive, value)
		}
	}
	if s.Cloudflare {
		for _, network := range cloudflareNetworks {
			fmt.Fprintf(&in, "    set_real_ip_from %s;\n", network)
		}
		add("real_ip_header", "CF-Connecting-IP")
	}
	fmt.Fprintf(&in, "    if (%s) {\n        return 403;\n    }\n", variable("deny"))
	limited := false
	limit := func(suffix, source, rate string, burst int, body string) {
		limited = true
		fmt.Fprintf(&out, "map \"%s\" %s {\n%s}\nlimit_req_zone %s zone=%s:2m rate=%s;\n",
			source, variable(suffix), body, variable(suffix), name(suffix), rate)
		fmt.Fprintf(&in, "    limit_req zone=%s burst=%d nodelay;\n", name(suffix), burst)
	}
	// una chiave vuota non viene contata
	if s.RequestsPerSecond != nil {
		limit("requests", variable("ip")+"|"+variable("path")+"|", fmt.Sprintf("%dr/s", *s.RequestsPerSecond), *s.RequestsPerSecond*5,
			"    default $binary_remote_addr;\n    \"~^allow\" \"\";\n"+s.except("rate", `\|`)+"    "+nginxQuote("~*"+wafStatic)+" \"\";\n")
	}
	if s.LoginsPerMinute != nil {
		limit("logins", variable("ip")+"|$request_method|"+variable("path")+"|$args", fmt.Sprintf("%dr/m", *s.LoginsPerMinute), max(1, *s.LoginsPerMinute/2),
			"    default \"\";\n"+s.except("rate", `\|POST\|`)+"    "+nginxQuote("~*"+wafLogin)+" $binary_remote_addr;\n")
	}
	status := ""
	if limited {
		status = "$limit_req_status"
		add("limit_req_status", "429")
		if s.Mode == "observe" {
			add("limit_req_dry_run", "on")
		}
	}
	fmt.Fprintf(&out, `map "%s|%s" %s {
    default 1;
    "~^\\|(PASSED|DELAYED)?$" 0;
}
log_format %s escape=json '{"time":"$time_iso8601","ip":"$remote_addr","rule":"%s","deny":"%s","limit":"%s","method":"$request_method","uri":"$request_uri","path":"%s","agent":"$http_user_agent"}';
`, variable("rule"), status, variable("log"), name("log"), variable("rule"), variable("deny"), status, variable("path"))
	fmt.Fprintf(&in, "    access_log %s %s if=%s;\n", logFile, name("log"), variable("log"))
	return out.String(), in.String()
}

func (r *record) wafLog() string { return filepath.Join(siteDir(r.Domain), "logs", "waf.log") }

func (r *record) wafConf() (outside, inside string, err error) {
	if r.WAF == nil {
		return "", "", nil
	}
	custom, err := r.custom("nginx")
	if err != nil {
		return "", "", err
	}
	outside, inside = r.WAF.conf(r.Domain, r.wafLog(), custom)
	return outside, inside, nil
}

// refreshWAF porta nei siti le regole di una versione nuova di Nyra.
func refreshWAF() {
	mu.Lock()
	defer mu.Unlock()
	for _, r := range records() {
		if r.WAF == nil || r.WAF.Mode == "off" {
			continue
		}
		previous, err := os.ReadFile(confFile(r.Domain))
		if err != nil {
			continue
		}
		current, err := r.nginxConf()
		if err != nil || current == string(previous) {
			continue
		}
		err = system.WriteAtomic(confFile(r.Domain), []byte(current), 0o644)
		if err == nil && isEnabled(r.Domain) {
			_, err = testAndReload()
		}
		if err != nil {
			log.Printf("waf of %s: %v", r.Domain, rollback(err, system.WriteAtomic(confFile(r.Domain), previous, 0o644)))
		}
	}
}

// ------------------------------------------------------------------ operazioni

type wafEvent struct {
	Time   string `json:"time"`
	IP     string `json:"ip"`
	Rule   string `json:"rule"` // un gruppo di regole, "ip" o "rate"
	Method string `json:"method"`
	URI    string `json:"uri"`
	Path   string `json:"path"`
	Agent  string `json:"agent"`
	// Blocked è false per ciò che è stato solo osservato
	Blocked bool `json:"blocked"`
}

const wafEvents = 200

func ReadWAF(request *protocol.Request) (any, error) {
	mu.Lock()
	r := readRecord(request.Operation.Payload.String("domain"))
	mu.Unlock()
	if r == nil {
		return nil, errNotFound
	}
	events, err := readWAFEvents(r.wafLog())
	if err != nil {
		return nil, err
	}
	return map[string]any{"settings": r.waf(), "events": events}, nil
}

// readWAFEvents restituisce gli ultimi, dal più recente.
func readWAFEvents(name string) ([]wafEvent, error) {
	out := []wafEvent{}
	file, err := os.Open(name)
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	text, err := system.LastLines(file, wafEvents)
	if err != nil {
		return nil, err
	}
	short := func(text string) string {
		if len(text) > 500 {
			return strings.ToValidUTF8(text[:500], "") + "…"
		}
		return text
	}
	for line := range strings.Lines(text) {
		var entry struct{ Time, IP, Rule, Deny, Limit, Method, URI, Path, Agent string }
		if json.Unmarshal([]byte(line), &entry) != nil {
			continue // la prima può essere tagliata
		}
		event := wafEvent{entry.Time, entry.IP, entry.Rule, entry.Method, short(entry.URI), short(entry.Path), short(entry.Agent), entry.Deny == "1"}
		if entry.Limit == "REJECTED" || event.Rule == "" {
			// in osservazione una richiesta può superare il limite e avere anche una regola
			if event.Rule == "" {
				event.Rule = "rate"
			}
			event.Blocked = event.Blocked || entry.Limit == "REJECTED"
		}
		out = append(out, event)
	}
	slices.Reverse(out)
	return out, nil
}

func WriteWAF(request *protocol.Request) (any, error) {
	mu.Lock()
	defer mu.Unlock()
	domain := request.Operation.Payload.String("domain")
	previous, r := readRecord(domain), readRecord(domain)
	if r == nil || previous == nil {
		return nil, errNotFound
	}
	payload, _ := request.Operation.Payload.Object("settings")
	settings, err := parseWAF(payload)
	if err != nil {
		return nil, err
	}
	r.WAF = settings
	if err := r.save(); err != nil {
		return nil, errors.Join(err, previous.save())
	}
	if !isEnabled(domain) {
		return result("Il sito è spento: il WAF varrà quando lo attivi."), nil
	}
	warning, err := testAndReload()
	if err != nil {
		return nil, rollback(err, previous.save())
	}
	return result(warning), nil
}

func parseWAF(payload protocol.Object) (*wafSettings, error) {
	s := &wafSettings{Mode: payload.String("mode"), Rules: payload.Strings("rules"),
		RequestsPerSecond: payload.OptionalInt("requestsPerSecond"), LoginsPerMinute: payload.OptionalInt("loginsPerMinute"),
		Exceptions: []wafException{}, Cloudflare: payload.Bool("cloudflare", false)}
	seen := map[string]bool{}
	networks := func(name string) ([]string, error) {
		out := []string{}
		for _, text := range payload.Strings(name) {
			network, err := normalNetwork(text)
			if err != nil {
				return nil, err
			}
			if slices.Contains(out, network) {
				continue
			}
			if seen[network] {
				return nil, fmt.Errorf("%s è sia tra gli indirizzi consentiti sia tra quelli bloccati", network)
			}
			seen[network] = true
			out = append(out, network)
		}
		return out, nil
	}
	var err error
	if s.Allow, err = networks("allow"); err != nil {
		return nil, err
	}
	if s.Block, err = networks("block"); err != nil {
		return nil, err
	}
	if s.Cloudflare {
		for _, network := range s.Block {
			if slices.Contains(cloudflareNetworks, network) {
				return nil, fmt.Errorf("%s è di Cloudflare: bloccandola nessuno raggiungerebbe il sito", network)
			}
		}
	}
	items, _ := payload["exceptions"].([]any)
	for _, item := range items {
		values := protocol.Object(item.(map[string]any))
		exception := wafException{Path: values.String("path")}
		if rule := values.OptionalString("rule"); rule != nil {
			exception.Rule = *rule
		}
		if !slices.Contains(s.Exceptions, exception) {
			s.Exceptions = append(s.Exceptions, exception)
		}
	}
	return s, nil
}

// normalNetwork scrive un indirizzo o una rete come li vuole nginx.
func normalNetwork(text string) (string, error) {
	invalid := fmt.Errorf("%q non è un indirizzo valido: usa un IP come 203.0.113.7 o una rete come 203.0.113.0/24", text)
	if !strings.Contains(text, "/") {
		address, err := netip.ParseAddr(text)
		if err != nil || address.Zone() != "" {
			return "", invalid
		}
		return address.Unmap().String(), nil
	}
	network, err := netip.ParsePrefix(text)
	if err != nil || network.Addr().Is4In6() {
		return "", invalid
	}
	return network.Masked().String(), nil
}
