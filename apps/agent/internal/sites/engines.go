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
// file con tutti i suoi siti abilitati, riscritto da capo ogni volta.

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
			return r.Kind == "php" && *r.PHPVersion == version
		})
		if err != nil {
			return nil, err
		}
	}
	for _, id := range engineIDs {
		if err := add(id, "", engines[id], func(r *record) bool { return r.Engine == id }); err != nil {
			return nil, err
		}
	}
	return out, nil
}

var engines = map[string]engine{
	"apache":        {"Apache", apacheConf},
	"openlitespeed": {"OpenLiteSpeed", litespeedConf},
}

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
		if app == "nginx" || app == r.Engine || app == "php" && r.Kind == "php" && *r.PHPVersion == series ||
			app == "node" && r.Kind == "node" && *r.NodeVersion == series {
			out = append(out, r.Domain)
		}
	}
	return out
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

// engines sono i web server che si possono mettere dietro nginx.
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
	return out, nil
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
				return errors.New("Apache e OpenLiteSpeed si possono usare solo con l'nginx installato dall'App Store di Nyra")
			}
			return fmt.Errorf("%s non è installato: installalo dall'App Store", engines[r.Engine].name)
		}
	}
	if r.Kind == "php" && f.managed {
		instance, err := stack.Installed("php", *r.PHPVersion)
		if err != nil {
			return err
		}
		if instance == nil {
			return fmt.Errorf("PHP %s non è installato: installalo dall'App Store", *r.PHPVersion)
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
	for _, t := range programs {
		server, served := t.server, []*record{}
		for _, r := range enabled {
			if t.serves(r) {
				served = append(served, r)
			}
		}
		content, err := t.conf(server, served)
		if err != nil {
			return "", err
		}
		file := server.Config("sites.conf")
		previous, err := os.ReadFile(file)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		if string(previous) == content {
			continue
		}
		if server.App == "openlitespeed" {
			if err := server.LitespeedTimeout(); err != nil {
				return "", err
			}
		}
		if err := system.WriteAtomic(file, []byte(content), 0o644); err != nil {
			return "", err
		}
		if err := server.Test(); err != nil {
			return "", errors.Join(fmt.Errorf("la configurazione di %s non è valida:\n%w", t.name, err),
				system.WriteAtomic(file, previous, 0o644))
		}
		if err := server.Reload(); err != nil {
			warnings = append(warnings, fmt.Sprintf("%s non ha riletto la configurazione (è in esecuzione?): %v", t.name, err))
		}
	}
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
php_value[session.save_path] = %[5]s/sessions
%[7]s`, r.Domain, r.User, server.SiteSocket(r.User), stack.WebUser, siteData(r.User), r.phpProcesses(), r.php().poolConf(custom))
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
		fmt.Fprintf(&conf, `
<VirtualHost 127.0.0.1:%[1]d>
    ServerName %[2]s
%[3]s    AssignUserID %[8]s %[8]s
    DocumentRoot "%[4]s"
    ErrorLog "%[5]s"
%[9]s    <Directory "%[4]s">
        Options -Indexes +FollowSymLinks
        AllowOverride All
        Require all granted
        DirectoryIndex %[6]s
    </Directory>
%[7]s</VirtualHost>
`, server.Port, address, aliases, r.docRoot(), server.Log(r.Domain+".log"), index, handler, r.User, parent)
	}
	return conf.String(), nil
}

// litespeedConf: ogni sito ha il suo PHP, con un nome diverso perché OpenLiteSpeed
// li tiene in un unico elenco, e non segue i collegamenti verso file di altri
// proprietari.
func litespeedConf(server stack.Instance, sites []*record) (string, error) {
	var conf, maps strings.Builder
	conf.WriteString(engineHeader)
	for _, r := range sites {
		index, handler := "index.html, index.htm", ""
		if r.Kind == "php" {
			socket, err := r.phpSocket()
			if err != nil {
				return "", err
			}
			index = "index.php, index.html"
			handler = fmt.Sprintf(`  extprocessor %[1]s {
    type fcgi
    address uds:/%[2]s
    maxConns %[3]d
    initTimeout %[4]d
    retryTimeout 0
    persistConn 1
    respBuffer 0
    autoStart 0
  }
  scripthandler {
    add fcgi:%[1]s php
  }
`, r.User, socket, r.phpProcesses(), r.webTimeout())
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
    logLevel WARN
    rollingSize 10M
    keepDays 14
  }
%[5]s  rewrite {
    enable 1
    autoLoadHtaccess 1
  }
}
`, r.Domain, r.Root, index, server.Log(r.Domain+".log"), handler)
		fmt.Fprintf(&maps, "  map %s %s\n", r.Domain, strings.Join(append([]string{r.Domain}, r.Aliases...), ", "))
	}
	conf.WriteString(server.LitespeedListener(maps.String()))
	return conf.String(), nil
}
