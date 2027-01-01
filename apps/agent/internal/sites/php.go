package sites

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"nyra/agent/internal/protocol"
	"nyra/agent/internal/stack"
)

// phpSettings sono i limiti di PHP di un sito; nil lascia il valore del php.ini.
type phpSettings struct {
	MemoryMB         *int  `json:"memoryMb"`
	ExecutionSeconds *int  `json:"executionSeconds"`
	UploadMB         *int  `json:"uploadMb"`
	InputVars        *int  `json:"inputVars"`
	Processes        *int  `json:"processes"`
	DisplayErrors    *bool `json:"displayErrors"`
	// Other sono le altre impostazioni del catalogo di stack, per chiave
	Other map[string]string `json:"other,omitzero"` // vuoto resta nella risposta, nil no
}

const (
	defaultProcesses = 10
	// minWebTimeout: su Linux max_execution_time conta solo il lavoro della CPU,
	// quindi una richiesta che aspetta il database può durare molto di più
	minWebTimeout = 300
	// postMargin: oltre ai file una richiesta contiene gli altri campi del modulo
	postMargin = 8
)

func (r *record) php() phpSettings {
	if r.PHP == nil {
		return phpSettings{}
	}
	return *r.PHP
}

func (r *record) phpProcesses() int {
	if processes := r.php().Processes; processes != nil {
		return *processes
	}
	return defaultProcesses
}

// webTimeout è quanto i web server aspettano PHP: devono essere tutti d'accordo,
// altrimenti il più impaziente interrompe la richiesta.
func (r *record) webTimeout() int {
	if seconds := r.php().ExecutionSeconds; seconds != nil {
		return max(minWebTimeout, *seconds)
	}
	return minWebTimeout
}

// poolConf usa php_value, che il sito può ancora cambiare con ini_set: molte
// applicazioni alzano da sole i limiti per le operazioni lunghe. Salta ciò che è
// scritto a mano: di due php_value uguali PHP tiene la prima, non l'ultima.
func (s phpSettings) poolConf(custom string) string {
	var conf strings.Builder
	add := func(kind, name, value string) {
		if !setsPHP(custom, name) {
			fmt.Fprintf(&conf, "%s[%s] = %s\n", kind, name, value)
		}
	}
	value := func(name string, number int, unit string) {
		add("php_value", name, strconv.Itoa(number)+unit)
	}
	if s.MemoryMB != nil {
		value("memory_limit", *s.MemoryMB, "M")
	}
	if s.ExecutionSeconds != nil {
		value("max_execution_time", *s.ExecutionSeconds, "")
		value("max_input_time", *s.ExecutionSeconds, "")
	}
	if s.UploadMB != nil {
		value("upload_max_filesize", *s.UploadMB, "M")
		value("post_max_size", *s.UploadMB+postMargin, "M")
	}
	if s.InputVars != nil {
		value("max_input_vars", *s.InputVars, "")
	}
	if s.DisplayErrors != nil {
		state := "off"
		if *s.DisplayErrors {
			state = "on"
		}
		add("php_flag", "display_errors", state)
	}
	return conf.String()
}

// phpConf aggiunge ai limiti le altre impostazioni del sito.
func (r *record) phpConf(server *stack.Instance, custom string) (string, error) {
	conf := r.php().poolConf(custom)
	directives, err := server.SiteDirectives(r.php().Other)
	if err != nil {
		return "", fmt.Errorf("%s: %w", r.Domain, err)
	}
	for _, d := range directives {
		if !setsPHP(custom, d.Name) {
			conf += fmt.Sprintf("%s[%s] = %s\n", d.Kind, d.Name, d.Value)
		}
	}
	return conf, nil
}

// nginxLimits allinea nginx ai limiti di PHP. Una direttiva già scritta a mano
// resta quella: ripeterla sarebbe un errore.
func (r *record) nginxLimits() (string, error) {
	if !r.hasPool() {
		return "", nil
	}
	custom, err := r.custom("nginx")
	if err != nil {
		return "", err
	}
	var conf strings.Builder
	add := func(name, value string) {
		if !regexp.MustCompile(`(?m)^\s*` + name + `\s`).MatchString(custom) {
			fmt.Fprintf(&conf, "    %s %s;\n", name, value)
		}
	}
	timeout := "proxy_read_timeout"
	if r.Engine == "nginx" {
		timeout = "fastcgi_read_timeout"
	}
	add(timeout, fmt.Sprintf("%ds", r.webTimeout()))
	if upload := r.php().UploadMB; upload != nil {
		add("client_max_body_size", fmt.Sprintf("%dm", *upload+postMargin))
	}
	return conf.String(), nil
}

// setsPHP dice se le direttive aggiunte a mano al pool impostano name.
func setsPHP(custom, name string) bool {
	return regexp.MustCompile(`(?m)^\s*(php_(admin_)?(value|flag)\[\s*)?` + regexp.QuoteMeta(name) + `\s*\]?\s*=`).MatchString(custom)
}

// phpDirectives sono le direttive del php.ini dietro ogni impostazione.
var phpDirectives = map[string]string{
	"memoryMb": "memory_limit", "executionSeconds": "max_execution_time", "uploadMb": "upload_max_filesize",
	"inputVars": "max_input_vars", "processes": "pm.max_children", "displayErrors": "display_errors",
}

// phpDefaults legge dal php.ini i valori che valgono dove il sito non ne indica.
func phpDefaults(app, version string) (phpSettings, error) {
	processes := defaultProcesses
	out := phpSettings{Processes: &processes}
	instance, err := stack.Installed(app, version)
	if err != nil || instance == nil {
		return out, err
	}
	file, err := os.Open(instance.Config("php.ini"))
	if err != nil {
		return out, err
	}
	defer file.Close()
	// quelli di PHP, se il file non li indica
	values := map[string]string{"memory_limit": "128M", "max_execution_time": "30", "upload_max_filesize": "2M",
		"max_input_vars": "1000", "display_errors": "1"}
	lines := bufio.NewScanner(file)
	for lines.Scan() {
		line, _, _ := strings.Cut(lines.Text(), ";")
		if name, value, ok := strings.Cut(line, "="); ok {
			values[strings.TrimSpace(name)] = strings.Trim(strings.TrimSpace(value), `"`)
		}
	}
	number := func(name string) *int {
		value, err := strconv.Atoi(values[name])
		if err != nil {
			return nil
		}
		return &value
	}
	display := slices.Contains([]string{"1", "on", "yes", "true", "stdout"}, strings.ToLower(values["display_errors"]))
	out.MemoryMB, out.UploadMB = megabytes(values["memory_limit"]), megabytes(values["upload_max_filesize"])
	out.ExecutionSeconds, out.InputVars, out.DisplayErrors = number("max_execution_time"), number("max_input_vars"), &display
	return out, lines.Err()
}

// megabytes legge "128M"; nil se è senza limite o non è un numero.
func megabytes(value string) *int {
	unit := 1.0 / (1 << 20)
	if value != "" {
		switch value[len(value)-1] {
		case 'k', 'K':
			unit = 1.0 / (1 << 10)
		case 'm', 'M':
			unit = 1
		case 'g', 'G':
			unit = 1 << 10
		}
	}
	number, err := strconv.ParseFloat(strings.TrimRight(value, "kKmMgG"), 64)
	if err != nil || number < 0 {
		return nil
	}
	out := int(number * unit)
	return &out
}

func ReadPHP(request *protocol.Request) (any, error) {
	mu.Lock()
	defer mu.Unlock()
	r := readRecord(request.Operation.Payload.String("domain"))
	if r == nil {
		return nil, errNotFound
	}
	out := struct {
		Supported  bool        `json:"supported"`
		Settings   phpSettings `json:"settings"`
		Defaults   phpSettings `json:"defaults"`
		Overridden []string    `json:"overridden"`
		// Catalog sono le impostazioni che possono stare in settings.other
		Catalog any `json:"catalog"`
	}{Supported: r.hasPool(), Settings: r.php(), Overridden: []string{}, Catalog: []any{}}
	if out.Settings.Other == nil {
		out.Settings.Other = map[string]string{}
	}
	if !out.Supported {
		return out, nil
	}
	var err error
	if out.Defaults, err = phpDefaults(r.phpApp(), *r.PHPVersion); err != nil {
		return nil, err
	}
	custom, err := r.custom("php")
	if err != nil {
		return nil, err
	}
	for field, name := range phpDirectives {
		if setsPHP(custom, name) {
			out.Overridden = append(out.Overridden, field)
		}
	}
	server, err := stack.Installed(r.phpApp(), *r.PHPVersion)
	if err != nil {
		return nil, err
	}
	if server != nil {
		catalog, err := server.SiteSettings()
		if err != nil {
			return nil, err
		}
		out.Catalog = catalog
		for _, s := range catalog {
			if setsPHP(custom, s.Directive) {
				out.Overridden = append(out.Overridden, s.Key)
			}
		}
	}
	slices.Sort(out.Overridden)
	return out, nil
}

func WritePHP(request *protocol.Request) (any, error) {
	mu.Lock()
	defer mu.Unlock()
	domain, payload := request.Operation.Payload.String("domain"), request.Operation.Payload
	previous, r := readRecord(domain), readRecord(domain)
	if r == nil || previous == nil {
		return nil, errNotFound
	}
	if !r.hasPool() {
		return nil, errors.New("il sito non ha una configurazione di PHP propria")
	}
	settings, _ := payload.Object("settings")
	r.PHP = &phpSettings{
		MemoryMB: settings.OptionalInt("memoryMb"), ExecutionSeconds: settings.OptionalInt("executionSeconds"),
		UploadMB: settings.OptionalInt("uploadMb"), InputVars: settings.OptionalInt("inputVars"),
		Processes: settings.OptionalInt("processes"),
	}
	if settings["displayErrors"] != nil {
		display := settings.Bool("displayErrors", false)
		r.PHP.DisplayErrors = &display
	}
	if other := stack.Values(settings, "other"); len(other) > 0 {
		r.PHP.Other = other
		// anche a sito spento, quando la configurazione non viene ancora scritta
		server, err := stack.Installed(r.phpApp(), *r.PHPVersion)
		if err != nil {
			return nil, err
		}
		if server == nil {
			return nil, fmt.Errorf("%s %s non è installato: installalo dall'App Store", phpNames[r.phpApp()], *r.PHPVersion)
		}
		if _, err := server.SiteDirectives(other); err != nil {
			return nil, err
		}
	}
	if reflect.ValueOf(*r.PHP).IsZero() {
		r.PHP = nil
	}
	if err := r.save(); err != nil {
		return nil, errors.Join(err, previous.save())
	}
	if !isEnabled(domain) {
		return result("Il sito è sospeso: i limiti varranno quando lo riattivi."), nil
	}
	warning, err := testAndReload()
	if err != nil {
		return nil, rollback(err, previous.save())
	}
	return result(warning), nil
}
