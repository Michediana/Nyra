package stack

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"nyra/agent/internal/protocol"
	"nyra/agent/internal/system"
)

// Le estensioni di PHP che si aggiungono dal pannello a quelle incluse. Valgono
// per una serie di PHP, quindi per tutti i siti che la usano. L'elenco è quello
// del repository da cui arriva PHP, dove sono già compilate; la scelta sta in
// instance.json e gli aggiornamenti la mantengono.

// extensionName: ciò che resta del nome del pacchetto tolto il prefisso.
var extensionName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

// notExtensions sono i pacchetti con lo stesso prefisso che non lo sono, più
// snuffleupagus: senza un file di regole suo impedisce a PHP di partire.
var notExtensions = regexp.MustCompile(`^(cgi|cli|common|dbg|devel|embed|fpm|litespeed|modules-source|pear|phpdbg|runtime-layout|snuffleupagus|embedded|runtime)$|^lib-|(^|-)(dbgsym|debuginfo|debugsource|dev|devel|doc|panel)$`)

// publishedExtensions sono quelle di un repository, compresi i pacchetti che
// Nyra include sempre.
func publishedExtensions(list []published, prefix string) []string {
	found := map[string]bool{}
	for _, item := range list {
		name, ok := strings.CutPrefix(item.name, prefix)
		if ok && extensionName.MatchString(name) && !notExtensions.MatchString(name) {
			found[name] = true
		}
	}
	return slices.Sorted(maps.Keys(found))
}

// sharedMemory: queste estensioni tengono dati in una memoria comune a tutti i
// processi. I siti di una versione di PHP-FPM ne hanno una sola, e ognuno
// leggerebbe i dati degli altri; con LSPHP e FrankenPHP ogni sito ha la sua.
var sharedMemory = []string{"apcu", "yac"}

// plainExtension è il nome senza ciò che vi aggiungono i pacchetti di RHEL:
// "pecl-xdebug3" è xdebug, "ioncube-loader" ioncube.
func plainExtension(name string) string {
	plain, pecl := strings.CutPrefix(name, "pecl-")
	plain = strings.TrimSuffix(strings.TrimSuffix(plain, "-im7"), "-loader")
	if _, known := extensionDescriptions[plain]; known || !pecl {
		return plain
	}
	return strings.TrimRight(plain, "0123456789")
}

func (app *recipe) unavailable(extension string) string {
	if app.ID == "php" && slices.Contains(sharedMemory, plainExtension(extension)) {
		return "Con PHP-FPM la sua memoria sarebbe condivisa tra tutti i siti. Si può usare nei siti con OpenLiteSpeed o FrankenPHP."
	}
	return ""
}

type extension struct {
	Name        string `json:"name"`
	Description string `json:"description"` // vuota se non è tra quelle descritte
	Enabled     bool   `json:"enabled"`
	// Unavailable è il motivo per cui non si può aggiungere
	Unavailable *string `json:"unavailable"`
}

type extensionsResult struct {
	// Modules sono quelli che PHP carica adesso
	Modules    []string    `json:"modules"`
	Extensions []extension `json:"extensions"`
	// Update è la versione a cui PHP passa applicando una modifica, nil se resta
	// la stessa: il repository pubblica i pacchetti solo per l'ultima
	Update *string `json:"update"`
}

// extensionsTarget trova l'istanza e la versione i cui pacchetti sono pubblicati.
func extensionsTarget(request *protocol.Request) (b backend, app *recipe, instance *Instance, version Version, err error) {
	if b, err = current(); err != nil {
		return
	}
	app = recipeOf(request)
	if app.extensions == nil {
		err = fmt.Errorf("%s non ha estensioni", app.Name)
		return
	}
	if instance, err = requested(b, request); err != nil {
		return
	}
	if !instance.Installed {
		err = fmt.Errorf("%s non è installato", instance.Name)
		return
	}
	list, err := versionsOf(b, app)
	if err != nil {
		return
	}
	if update := updateFor(app, *instance, list); update != nil {
		version = *update
		return
	}
	index := slices.IndexFunc(list, func(v Version) bool { return v.Version == instance.Version })
	if index < 0 {
		err = fmt.Errorf("%s %s non è più pubblicato: le sue estensioni non si possono cambiare", app.Name, instance.Version)
		return
	}
	version = list[index]
	return
}

func Extensions(request *protocol.Request) (any, error) {
	b, app, instance, version, err := extensionsTarget(request)
	if err != nil {
		return nil, err
	}
	modules, err := b.modules(*instance)
	if err != nil {
		return nil, err
	}
	result := extensionsResult{Modules: modules, Extensions: []extension{}}
	if version.Version != instance.Version {
		result.Update = &version.Version
	}
	names := slices.Concat(version.extensions, instance.Extensions)
	slices.Sort(names)
	for _, name := range slices.Compact(names) {
		item := extension{Name: name, Description: extensionDescriptions[plainExtension(name)], Enabled: slices.Contains(instance.Extensions, name)}
		if !item.Enabled && (app.includes(instance.Series, name) || slices.ContainsFunc(modules, func(module string) bool {
			return strings.EqualFold(module, strings.ReplaceAll(plainExtension(name), "-", "_"))
		})) {
			continue
		}
		if reason := app.unavailable(name); reason != "" {
			item.Unavailable = &reason
		}
		result.Extensions = append(result.Extensions, item)
	}
	return result, nil
}

// includes: il pacchetto è tra quelli che Nyra installa sempre.
func (app *recipe) includes(series, extension string) bool {
	return app.packages(series).MatchString(app.extensions(series) + extension)
}

// SetExtensions sostituisce le estensioni aggiunte. Il programma viene ricreato
// come per un aggiornamento: se PHP non le carica torna quello di prima.
func SetExtensions(request *protocol.Request) (any, error) {
	b, app, instance, version, err := extensionsTarget(request)
	if err != nil {
		return nil, err
	}
	wanted := request.Operation.Payload.Strings("extensions")
	slices.Sort(wanted)
	wanted = slices.Compact(wanted)
	if slices.Equal(wanted, instance.Extensions) {
		return nil, errors.New("le estensioni sono già queste")
	}
	for _, name := range wanted {
		if !slices.Contains(version.extensions, name) || app.includes(instance.Series, name) {
			return nil, fmt.Errorf("l'estensione %s non è pubblicata per %s", name, instance.Name)
		}
		if reason := app.unavailable(name); reason != "" {
			return nil, fmt.Errorf("%s non si può aggiungere. %s", name, reason)
		}
	}
	p, err := b.upgrade(app, *instance, version, false, wanted)
	if err != nil {
		return nil, err
	}
	return start(p, jobMeta{app.ID, instance.Series, "extensions"})
}

// phpModules avvia PHP e legge quali moduli carica e che cosa non va.
func phpModules(p paths) (modules, problems []string, err error) {
	stdout, stderr, err := system.Exec(nil, "env", "PHP_INI_SCAN_DIR="+phpScanDir(p),
		phpProgram(p), "-c", p.config("php.ini"), "-d", "display_startup_errors=1", "-m")
	modules, problems = parseModules(stdout + "\n" + stderr)
	if err != nil && len(problems) == 0 {
		problems = append(problems, strings.TrimSpace("PHP non parte: "+err.Error()+"\n"+stderr))
	}
	return modules, problems, err
}

var startupProblem = regexp.MustCompile(`(?i)PHP Startup|Unable to load|Cannot load|Failed loading|Fatal error|must appear as`)

func parseModules(output string) (modules, problems []string) {
	modules = []string{}
	listing := false
	for line := range strings.Lines(output) {
		line = strings.TrimPrefix(strings.TrimSpace(line), "PHP ")
		switch {
		case line == "":
		case startupProblem.MatchString(line):
			problems = append(problems, line)
		case strings.HasPrefix(line, "["):
			listing = strings.HasSuffix(line, " Modules]")
		case listing && !strings.Contains(line, ":"):
			modules = append(modules, line)
		}
	}
	slices.SortFunc(modules, func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) })
	slices.Sort(problems)
	return slices.Compact(modules), slices.Compact(problems)
}

// loads controlla che PHP parta senza problemi nuovi rispetto a quelli di prima:
// un'estensione che non si carica produce solo un avviso, e i siti si
// accorgerebbero che manca.
func loads(p paths, before []string) error {
	_, after, _ := phpModules(p)
	after = slices.DeleteFunc(after, func(line string) bool { return slices.Contains(before, line) })
	if len(after) > 0 {
		return errors.New("PHP non carica le estensioni:\n" + strings.Join(after, "\n"))
	}
	return nil
}

// extensionDescriptions: le altre estensioni compaiono solo con il nome.
var extensionDescriptions = map[string]string{
	"amqp":            "Client per RabbitMQ e altri server AMQP",
	"apcu":            "Cache in memoria per i dati dell'app",
	"ast":             "Analisi del codice PHP, per strumenti come Phan",
	"brotli":          "Compressione Brotli",
	"clickhouse":      "Client per ClickHouse",
	"dba":             "Database su file, come Berkeley DB",
	"decimal":         "Numeri decimali a precisione arbitraria",
	"deepclone":       "Copia completa di oggetti e array",
	"dio":             "Accesso diretto a file e dispositivi",
	"ds":              "Strutture dati efficienti: code, insiemi, mappe",
	"enchant":         "Controllo ortografico",
	"ev":              "Ciclo di eventi basato su libev",
	"event":           "Ciclo di eventi basato su libevent",
	"excimer":         "Profiler leggero, adatto anche alla produzione",
	"fastchart":       "Creazione di grafici",
	"fastjson":        "Lettura e scrittura veloce di JSON",
	"ffi":             "Chiamate a librerie in C",
	"ftp":             "Client FTP",
	"gearman":         "Client per le code di lavoro Gearman",
	"gettext":         "Traduzioni con i file .mo",
	"gmagick":         "Immagini con GraphicsMagick",
	"gmssl":           "Cifratura con gli standard cinesi SM2, SM3 e SM4",
	"gnupg":           "Firma e cifratura con GnuPG",
	"grpc":            "Client gRPC, usato dalle librerie di Google Cloud",
	"http":            "Client HTTP avanzato (pecl_http)",
	"imagick":         "Immagini con ImageMagick: la consigliano WordPress e molti altri CMS",
	"imap":            "Lettura della posta via IMAP e POP3",
	"inotify":         "Avvisi quando cambiano i file",
	"interbase":       "Client per Firebird e InterBase",
	"ioncube":         "Esegue il codice protetto con ionCube, usato da moduli e temi commerciali",
	"libvirt-php":     "Gestione di macchine virtuali con libvirt",
	"lz4":             "Compressione LZ4",
	"mailparse":       "Lettura dei messaggi di posta",
	"maxminddb":       "Posizione degli indirizzi IP dai file di MaxMind",
	"mcrypt":          "Vecchia libreria di cifratura, per app non aggiornate",
	"memcache":        "Client per Memcached, versione vecchia",
	"memcached":       "Client per Memcached",
	"mongodb":         "Client per MongoDB",
	"msgpack":         "Formato di scambio MessagePack",
	"mustache":        "Modelli di pagina Mustache",
	"mysqlnd-ed25519": "Accesso a MariaDB con il metodo ed25519",
	"mysqlnd-parsec":  "Accesso a MariaDB con il metodo PARSEC",
	"oauth":           "Client OAuth 1.0",
	"odbc":            "Database tramite ODBC",
	"openswoole":      "Server e attività asincrone (OpenSwoole)",
	"opentelemetry":   "Tracciamento delle richieste con OpenTelemetry",
	"parallel":        "Esecuzione in parallelo su più thread",
	"pcov":            "Copertura dei test",
	"pdo-odbc":        "Database tramite ODBC, con PDO",
	"pdo-sqlsrv":      "Client PDO per SQL Server: serve anche il driver ODBC di Microsoft, da installare a parte",
	"phalcon":         "Il framework Phalcon",
	"phalcon5":        "Il framework Phalcon",
	"phpser":          "Formato binario veloce per le cache",
	"pinba":           "Invio di statistiche a un server Pinba",
	"pq":              "Client avanzato per PostgreSQL",
	"pqcrypto":        "Cifratura resistente ai computer quantistici",
	"protobuf":        "Formato di scambio Protocol Buffers",
	"ps":              "Creazione di file PostScript",
	"pspell":          "Controllo ortografico con Aspell",
	"psr":             "Le interfacce PSR, già compilate",
	"raphf":           "Connessioni persistenti per altre estensioni",
	"rar":             "Lettura degli archivi RAR",
	"rdkafka":         "Client per Apache Kafka",
	"rrd":             "Grafici con RRDtool",
	"shmop":           "Memoria condivisa tra processi",
	"simdjson":        "Lettura veloce di JSON",
	"smbclient":       "Cartelle condivise di Windows",
	"snappy":          "Compressione Snappy",
	"snmp":            "Controllo degli apparati di rete con SNMP",
	"solr":            "Client per Apache Solr",
	"spx":             "Profiler con interfaccia web: solo per lo sviluppo",
	"sqlsrv":          "Client per SQL Server: serve anche il driver ODBC di Microsoft, da installare a parte",
	"ssh2":            "Client SSH e SFTP",
	"stomp":           "Client per code di messaggi STOMP",
	"swoole":          "Server e attività asincrone (Swoole)",
	"sybase":          "Client per SQL Server e Sybase tramite FreeTDS",
	"sysvmsg":         "Code di messaggi tra processi",
	"sysvsem":         "Semafori tra processi",
	"sysvshm":         "Memoria condivisa tra processi, stile System V",
	"tidy":            "Correzione e pulizia dell'HTML",
	"trader":          "Indicatori per l'analisi dei mercati",
	"uopz":            "Modifica di funzioni e classi durante i test",
	"uploadprogress":  "Avanzamento dei caricamenti",
	"uuid":            "Generazione di UUID",
	"uv":              "Ciclo di eventi basato su libuv",
	"vips":            "Immagini con libvips, veloce con quelle grandi",
	"xdebug":          "Debug del codice. Rallenta molto PHP: solo per lo sviluppo",
	"xhprof":          "Profiler delle funzioni",
	"xlswriter":       "Lettura e scrittura veloce di file Excel",
	"xmlrpc":          "Client e server XML-RPC",
	"xz":              "Compressione XZ",
	"yac":             "Cache in memoria senza blocchi",
	"yaml":            "Lettura e scrittura di YAML",
	"zmq":             "Messaggi con ZeroMQ",
	"zstd":            "Compressione Zstandard",
}
