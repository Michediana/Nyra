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

// Dietro nginx un sito può essere servito da Apache o OpenLiteSpeed. Ognuno ha
// un solo file con tutti i suoi siti abilitati, riscritto da capo ogni volta.

type engine struct {
	name string
	conf func(server stack.Instance, sites []*record) (string, error)
}

var engines = map[string]engine{
	"apache":        {"Apache", apacheConf},
	"openlitespeed": {"OpenLiteSpeed", litespeedConf},
}

var engineIDs = []string{"apache", "openlitespeed"}

func init() { stack.InUse = usedBy }

// usedBy elenca i siti che dipendono da un'app installata sotto /nyra.
func usedBy(app, series string) []string {
	mu.Lock()
	defer mu.Unlock()
	if !currentFrontend().managed {
		return nil
	}
	out := []string{}
	for _, r := range records() {
		if app == "nginx" || app == r.Engine || app == "php" && r.Kind == "php" && *r.PHPVersion == series {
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

// syncEngines allinea i web server dietro nginx ai siti abilitati. Se la nuova
// configurazione non è valida rimette quella di prima e restituisce l'errore;
// se il server è fermo è solo un avviso.
func syncEngines() (warning string, err error) {
	if !currentFrontend().managed {
		return "", nil
	}
	var warnings []string
	all := records()
	for _, id := range engineIDs {
		server, err := stack.Installed(id, "")
		if err != nil {
			return "", err
		}
		if server == nil {
			continue
		}
		served := []*record{}
		for _, r := range all {
			if r.Engine == id && isEnabled(r.Domain) {
				served = append(served, r)
			}
		}
		content, err := engines[id].conf(*server, served)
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
		if err := system.WriteAtomic(file, []byte(content), 0o644); err != nil {
			return "", err
		}
		if err := server.Test(); err != nil {
			return "", errors.Join(fmt.Errorf("la configurazione di %s non è valida:\n%w", engines[id].name, err),
				system.WriteAtomic(file, previous, 0o644))
		}
		if err := server.Reload(); err != nil {
			warnings = append(warnings, fmt.Sprintf("%s non ha riletto la configurazione (è in esecuzione?): %v", engines[id].name, err))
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
	return instance.Socket(), nil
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
			handler = fmt.Sprintf(`    <FilesMatch "\.php$">
        SetHandler "proxy:unix:%s|fcgi://localhost"
    </FilesMatch>
`, socket)
		}
		fmt.Fprintf(&conf, `
<VirtualHost 127.0.0.1:%[1]d>
    ServerName %[2]s
%[3]s    DocumentRoot "%[4]s"
    ErrorLog "%[5]s"
    <Directory "%[4]s">
        Options -Indexes +FollowSymLinks
        AllowOverride All
        Require all granted
        DirectoryIndex %[6]s
    </Directory>
%[7]s</VirtualHost>
`, server.Port, address, aliases, r.Root, server.Log(r.Domain+".log"), index, handler)
	}
	return conf.String(), nil
}

func litespeedConf(server stack.Instance, sites []*record) (string, error) {
	var conf, maps strings.Builder
	conf.WriteString(engineHeader)
	declared := map[string]bool{}
	for _, r := range sites {
		index, handler := "index.html, index.htm", ""
		if r.Kind == "php" {
			version := *r.PHPVersion
			socket, err := r.phpSocket()
			if err != nil {
				return "", err
			}
			if !declared[version] {
				declared[version] = true
				fmt.Fprintf(&conf, `
extprocessor php%s {
  type fcgi
  address uds:/%s
  maxConns 20
  initTimeout 60
  retryTimeout 0
  persistConn 1
  respBuffer 0
  autoStart 0
}
`, version, socket)
			}
			index = "index.php, index.html"
			handler = "  scripthandler {\n    add fcgi:php" + version + " php\n  }\n"
		}
		fmt.Fprintf(&conf, `
virtualhost %[1]s {
  vhRoot %[2]s/
  docRoot %[2]s/
  allowSymbolLink 1
  enableScript 1
  restrained 0
  index {
    useServer 0
    indexFiles %[3]s
    autoIndex 0
  }
  errorlog %[4]s {
    useServer 0
    logLevel WARN
    rollingSize 10M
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
