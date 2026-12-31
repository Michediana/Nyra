package sites

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"nyra/agent/internal/stack"
	"nyra/agent/internal/system"
)

// Dietro nginx un sito può essere servito da Apache o OpenLiteSpeed, e ogni
// versione di PHP ha un pool per sito. Ognuno di questi programmi ha un solo
// file con tutti i suoi siti abilitati, riscritto da capo ogni volta. I siti con
// OpenLiteSpeed usano LSPHP (lsphp.go), quelli con FrankenPHP il loro server
// (frankenphp.go).

type engine struct {
	name string
	conf func(server stack.Instance, sites []*record) (string, error)
}

// target è un programma da allineare ai siti che gli passano le richieste.
type target struct {
	engine
	server stack.Instance
	serves func(r *record) bool
}

// targets: prima PHP, perché i pool devono esistere quando i web server
// iniziano a usarli.
func targets() ([]target, error) {
	out := []target{}
	add := func(app, series string, e engine, serves func(r *record) bool) error {
		server, err := stack.Installed(app, series)
		if err == nil && server != nil {
			out = append(out, target{e, *server, serves})
		}
		return err
	}
	versions, err := stack.Series("php")
	if err != nil {
		return nil, err
	}
	for _, version := range versions {
		err := add("php", version, engine{"PHP " + version, phpConf}, func(r *record) bool {
			return r.Kind == "php" && r.phpApp() == "php" && *r.PHPVersion == version
		})
		if err != nil {
			return nil, err
		}
	}
	for _, id := range engineIDs {
		if id == "apache" && apachePerSite() { // vedi apache.go
			continue
		}
		if err := add(id, "", engines[id], func(r *record) bool { return r.Engine == id }); err != nil {
			return nil, err
		}
	}
	return out, nil
}

var engines = map[string]engine{
	"apache":        {"Apache", apacheConf},
	"openlitespeed": {"OpenLiteSpeed", litespeedConf},
	"frankenphp":    {name: "FrankenPHP"}, // non ha un server comune: vedi frankenphp.go
}

// engineIDs sono i web server comuni a più siti.
var engineIDs = []string{"apache", "openlitespeed"}

func init() { stack.InUse, stack.Upgraded = usedBy, upgraded }

// usedBy elenca i siti che dipendono da un'app installata sotto /nyra.
func usedBy(app, series string) []string {
	mu.Lock()
	defer mu.Unlock()
	if !currentFrontend().managed {
		return nil
	}
	out := []string{}
	for _, r := range records() {
		if app == "nginx" || slices.Contains(engineIDs, app) && app == r.Engine || r.Kind == "php" && app == r.phpApp() && *r.PHPVersion == series ||
			app == "node" && r.Kind == "node" && *r.NodeVersion == series || app == "redis" && r.keepsSessionsIn(series) {
			out = append(out, r.Domain)
		}
	}
	return out
}

func (r *record) keepsSessionsIn(redis string) bool {
	if r.Kind != "php" || r.PHPVersion == nil {
		return false
	}
	_, instance, err := r.sessionStore()
	return err == nil && instance != nil && instance.Series == redis
}

// phpVersions sono quelle che un sito può usare. Il PHP di Nyra e quello del
// sistema girano con utenti diversi: ognuno risponde solo al proprio nginx.
func (f frontend) phpVersions() ([]string, error) {
	if f.managed {
		return stack.Series("php")
	}
	if runtime.GOOS != "linux" {
		return []string{"8.5", "8.4", "8.3", "8.2"}, nil // phpUpstream è uguale per tutte
	}
	sockets, err := filepath.Glob("/run/php/php*.*-fpm.sock")
	out := []string{}
	for _, socket := range sockets {
		out = append(out, strings.TrimSuffix(strings.TrimPrefix(filepath.Base(socket), "php"), "-fpm.sock"))
	}
	slices.Reverse(out)
	return out, err
}

// serviceVersions sono quelle dei siti che usano LSPHP o FrankenPHP.
func (f frontend) serviceVersions(app string) ([]string, error) {
	if !f.managed {
		return []string{}, nil
	}
	return stack.Series(app)
}

// engines sono i web server che si possono mettere dietro nginx. FrankenPHP c'è
// sempre: il pannello lo scarica quando serve.
func (f frontend) engines() ([]string, error) {
	out := []string{}
	if !f.managed {
		return out, nil
	}
	for _, id := range engineIDs {
		server, err := stack.Installed(id, "")
		if err != nil {
			return nil, err
		}
		if server != nil {
			out = append(out, id)
		}
	}
	return append(out, "frankenphp"), nil
}

// checkRequirements dice subito cosa manca, invece di attivare un sito che
// risponderebbe solo errori.
func (r *record) checkRequirements(f frontend) error {
	if r.Kind == "node" {
		return r.checkNode(f)
	}
	if r.Engine == "openlitespeed" && r.PublicDir != "" {
		// legge i file di tutti i siti e non controlla se la cartella radice è un
		// collegamento: un sito potrebbe farla puntare a un altro
		return errors.New("con OpenLiteSpeed la cartella pubblica non si può scegliere: usa solo nginx, o Apache")
	}
	if r.Engine != "nginx" {
		available, err := f.engines()
		if err != nil {
			return err
		}
		if !slices.Contains(available, r.Engine) {
			if !f.managed {
				return errors.New("gli altri web server si possono usare solo con l'nginx installato dall'App Store di Nyra")
			}
			return fmt.Errorf("%s non è installato: installalo dall'App Store", engines[r.Engine].name)
		}
	}
	if r.Kind == "php" && f.managed {
		instance, err := stack.Installed(r.phpApp(), *r.PHPVersion)
		if err != nil {
			return err
		}
		if instance == nil {
			return fmt.Errorf("%s %s non è installato: installalo dall'App Store", phpNames[r.phpApp()], *r.PHPVersion)
		}
	}
	return nil
}

// syncEngines allinea PHP e i web server dietro nginx ai siti abilitati. Se la
// nuova configurazione non è valida rimette quella di prima e restituisce
// l'errore; se il server è fermo è solo un avviso.
func syncEngines() (warning string, err error) {
	if !currentFrontend().managed {
		return "", nil
	}
	var warnings []string
	enabled := slices.DeleteFunc(records(), func(r *record) bool { return !isEnabled(r.Domain) })
	programs, err := targets()
	if err != nil {
		return "", err
	}
	// prima tutti i contenuti: un errore non deve lasciare il lavoro a metà
	contents := make([]string, len(programs))
	for i, t := range programs {
		served := []*record{}
		for _, r := range enabled {
			if t.serves(r) {
				served = append(served, r)
			}
		}
		if contents[i], err = t.conf(t.server, served); err != nil {
			return "", err
		}
	}
	if warning, err = prepareSessions(); err != nil {
		return "", err
	}
	if warning != "" {
		warnings = append(warnings, warning)
	}
	if warning, err = syncPHPServices(true); err != nil {
		return "", err
	}
	if warning != "" {
		warnings = append(warnings, warning)
	}
	for i, t := range programs {
		server, content := t.server, contents[i]
		file := server.Config("sites.conf")
		previous, err := os.ReadFile(file)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		if string(previous) == content {
			continue
		}
		if server.App == "openlitespeed" {
			if err := errors.Join(server.LitespeedTimeout(), prepareCaches(server, enabled)); err != nil {
				return "", err
			}
		}
		mode := fs.FileMode(0o644)
		if server.App == "php" { // contiene le password dei siti per Redis
			mode = 0o600
		}
		if err := system.WriteAtomic(file, []byte(content), mode); err != nil {
			return "", err
		}
		if err := server.Test(); err != nil {
			return "", errors.Join(fmt.Errorf("la configurazione di %s non è valida:\n%w", t.name, err),
				system.WriteAtomic(file, previous, mode))
		}
		if err := server.Reload(); err != nil {
			warnings = append(warnings, fmt.Sprintf("%s non ha riletto la configurazione (è in esecuzione?): %v", t.name, err))
		}
	}
	if _, err := syncPHPServices(false); err != nil {
		warnings = append(warnings, err.Error())
	}
	for _, t := range programs {
		if t.server.App == "openlitespeed" {
			if err := dropCaches(t.server, enabled); err != nil {
				warnings = append(warnings, err.Error())
			}
		}
	}
	logDropSessions()
	return strings.Join(warnings, "\n"), nil
}

const engineHeader = "# Generato da Nyra: non modificare a mano, viene sovrascritto dal pannello.\n"

func (r *record) phpSocket() (string, error) {
	instance, err := stack.Installed("php", *r.PHPVersion)
	if err != nil {
		return "", err
	}
	if instance == nil {
		return "", fmt.Errorf("%s: PHP %s non è installato", r.Domain, *r.PHPVersion)
	}
	return instance.SiteSocket(r.User), nil
}

// phpConf: ogni pool gira con l'utente del suo sito. Al socket accedono solo
// quell'utente (Apache esegue le richieste a suo nome) e i web server.
func phpConf(server stack.Instance, sites []*record) (string, error) {
	var conf strings.Builder
	conf.WriteString("; " + strings.TrimPrefix(engineHeader, "# "))
	for _, r := range sites {
		custom, err := r.custom("php")
		if err != nil {
			return "", err
		}
		values, err := r.sessionINI()
		if err != nil {
			return "", err
		}
		limits, err := r.phpConf(&server, custom)
		if err != nil {
			return "", err
		}
		sessions := ""
		for _, v := range values {
			sessions += fmt.Sprintf("php_value[%s] = \"%s\"\n", v.name, v.value)
		}
		fmt.Fprintf(&conf, `
; %[1]s
[%[2]s]
user = %[2]s
group = %[2]s
listen = %[3]s
listen.owner = %[2]s
listen.group = %[4]s
listen.mode = 0660
; i processi nascono quando servono: a riposo non occupano memoria
pm = ondemand
pm.max_children = %[6]d
pm.process_idle_timeout = 30s
pm.max_requests = 500
env[TMPDIR] = %[5]s/tmp
php_admin_value[sys_temp_dir] = %[5]s/tmp
php_admin_value[upload_tmp_dir] = %[5]s/tmp
%[7]s`, r.Domain, r.User, server.SiteSocket(r.User), stack.WebUser, siteData(r.User), r.phpProcesses(), sessions+limits)
		if custom != "" { // delle direttive del pool, come pm, vale l'ultima
			conf.WriteString("; --- aggiunte dal pannello\n" + custom)
		}
	}
	return conf.String(), nil
}

func apacheConf(server stack.Instance, sites []*record) (string, error) {
	var conf strings.Builder
	conf.WriteString(engineHeader)
	for _, r := range sites {
		host, err := r.apacheHost(server.Port, fmt.Sprintf("    AssignUserID %[1]s %[1]s\n", r.User), `"`+server.Log(r.Domain+".log")+`"`)
		if err != nil {
			return "", err
		}
		conf.WriteString(host)
	}
	return conf.String(), nil
}

// apacheHost è il sito per Apache; isolation sono le direttive che scelgono l'utente.
func (r *record) apacheHost(port int, isolation, errorLog string) (string, error) {
	// l'indirizzo pubblico, usato da Apache nei redirect
	address := "http://" + r.Domain + ":80"
	if r.certificateReady() {
		address = "https://" + r.Domain + ":443"
	}
	aliases := ""
	if len(r.Aliases) > 0 {
		aliases = "    ServerAlias " + strings.Join(r.Aliases, " ") + "\n"
	}
	index, handler := "index.html index.htm", ""
	if r.Kind == "php" {
		socket, err := r.phpSocket()
		if err != nil {
			return "", err
		}
		index = "index.php index.html"
		// la dimensione delle richieste la limitano già nginx e PHP
		handler = fmt.Sprintf(`    Timeout %[2]d
    ProxyTimeout %[2]d
    LimitRequestBody 0
    <FilesMatch "\.php$">
        SetHandler "proxy:unix:%[1]s|fcgi://localhost"
    </FilesMatch>
`, socket, r.webTimeout())
	}
	parent := ""
	if r.PublicDir != "" { // può passare da un collegamento, come "current/public"
		parent = fmt.Sprintf(`    <Directory "%s">
        Options -Indexes +FollowSymLinks
        AllowOverride None
        Require all granted
    </Directory>
`, r.Root)
	}
	return fmt.Sprintf(`
<VirtualHost 127.0.0.1:%[1]d>
    ServerName %[2]s
%[3]s%[8]s    DocumentRoot "%[4]s"
    ErrorLog %[5]s
%[9]s    <Directory "%[4]s">
        Options -Indexes +FollowSymLinks
        AllowOverride All
        Require all granted
        DirectoryIndex %[6]s
    </Directory>
%[7]s</VirtualHost>
`, port, address, aliases, r.docRoot(), errorLog, index, handler, isolation, parent), nil
}

// litespeedConf: ogni sito ha il suo LSPHP, con un nome diverso perché
// OpenLiteSpeed li tiene in un unico elenco, e non segue i collegamenti verso file
// di altri proprietari. Le connessioni a PHP non restano aperte (persistConn 0):
// una inattiva occupa un processo di PHP, e maxConns vale per ognuno dei processi
// di OpenLiteSpeed. Alcuni li terrebbero tutti e le richieste degli altri
// aspetterebbero. NOTICE è il livello con cui annota gli errori di PHP.
func litespeedConf(server stack.Instance, sites []*record) (string, error) {
	var conf, maps strings.Builder
	conf.WriteString(engineHeader)
	for _, r := range sites {
		index, handler := "index.html, index.htm", ""
		if r.Kind == "php" {
			options, err := r.phpOptions()
			if err != nil {
				return "", err
			}
			index = "index.php, index.html"
			handler = fmt.Sprintf(`  extprocessor %[1]s {
    type lsapi
    address uds:/%[2]s
    maxConns %[3]d
    initTimeout %[4]d
    retryTimeout 0
    persistConn 0
    respBuffer 0
    autoStart 0
  }
  scripthandler {
    add lsapi:%[1]s php
  }
`, r.User, phpService{r, "lsphp"}.socket(), options.processes, r.webTimeout())
		}
		fmt.Fprintf(&conf, `
virtualhost %[1]s {
  vhRoot %[2]s/
  docRoot %[2]s/
  allowSymbolLink 2
  enableScript 1
  restrained 1
  index {
    useServer 0
    indexFiles %[3]s
    autoIndex 0
  }
  errorlog %[4]s {
    useServer 0
    logLevel NOTICE
    rollingSize 10M
    keepDays 14
  }
%[5]s%[6]s  rewrite {
    enable 1
    autoLoadHtaccess 1
%[7]s  }
}
`, r.Domain, r.Root, index, server.Log(r.Domain+".log"), handler, r.cacheConf(server), r.cacheRulesConf())
		fmt.Fprintf(&maps, "  map %s %s\n", r.Domain, strings.Join(append([]string{r.Domain}, r.Aliases...), ", "))
	}
	conf.WriteString(server.LitespeedListener(maps.String()))
	return conf.String(), nil
}
