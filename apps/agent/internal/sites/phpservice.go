package sites

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"nyra/agent/internal/stack"
	"nyra/agent/internal/system"
)

// LSPHP, FrankenPHP e, dove serve, Apache (apache.go) non hanno un servizio comune come PHP-FPM: ogni sito ha il
// suo, con l'utente del sito. systemd tiene aperto il socket e lo avvia alla
// prima richiesta.

// phpService è il PHP o l'Apache di un sito, eseguito da quell'app.
type phpService struct {
	*record
	app string
}

var siteServices = []string{"lsphp", "frankenphp", "apache"}

// usesService dice se il sito ha un servizio suo di quell'app.
func (r *record) usesService(app string) bool {
	if app == "apache" {
		return r.ownApache()
	}
	return r.Kind == "php" && r.phpApp() == app
}

// installed è il programma che esegue il servizio.
func (s phpService) installed() (*stack.Instance, error) {
	name, series := engines[s.app].name, ""
	if s.app != "apache" {
		name, series = phpNames[s.app]+" "+*s.PHPVersion, *s.PHPVersion
	}
	server, err := stack.Installed(s.app, series)
	if err == nil && server == nil {
		err = fmt.Errorf("%s: %s non è installato: installalo dall'App Store", s.Domain, name)
	}
	return server, err
}

// serverFile è il nome della configurazione del server.
func (s phpService) serverFile() string {
	if s.app == "apache" {
		return "httpd.conf"
	}
	return caddyfile
}

// phpNames sono i nomi delle app che eseguono il PHP dei siti.
var phpNames = map[string]string{"php": "PHP", "lsphp": "LSPHP", "frankenphp": "FrankenPHP"}

// phpApp è l'app dello stack che esegue il PHP del sito.
func (r *record) phpApp() string {
	switch {
	case r.usesLSPHP():
		return "lsphp"
	case r.usesFrankenPHP():
		return "frankenphp"
	}
	return "php"
}

func (s phpService) name() string   { return "nyra-" + s.app + "-" + s.User }
func (s phpService) socket() string { return "/run/nyra-" + s.app + "/" + s.User + ".sock" }
func (s phpService) unit(kind string) string {
	return "/etc/systemd/system/" + s.name() + "." + kind
}
func (s phpService) dir() string {
	return filepath.Join(system.Home(), "etc", s.app, "sites", s.User)
}

// phpFiles descrivono il PHP di un sito.
type phpFiles struct {
	ini             string // vuoto con Apache
	server          string // la configurazione del server, vuota con LSPHP
	socket, service string // i file di systemd
}

func (s phpService) files(server *stack.Instance) (phpFiles, error) {
	switch s.app {
	case "frankenphp":
		return s.frankenphpFiles(server)
	case "apache":
		return s.apacheFiles(server)
	}
	return s.lsphpFiles(server)
}

// siteINI è il php.ini del sito: quello comune più i suoi limiti.
func (r *record) siteINI(server *stack.Instance, options *poolOptions) (string, error) {
	base, err := os.ReadFile(server.Config("php.ini"))
	if err != nil {
		return "", err
	}
	values, err := r.sessionINI()
	if err != nil {
		return "", err
	}
	sessions := ""
	for _, v := range values {
		sessions += fmt.Sprintf("%s = \"%s\"\n", v.name, v.value)
	}
	return fmt.Sprintf(`; Generato da Nyra: non modificare a mano, viene riscritto dal pannello.
%s
; --- %s
[PHP]
sys_temp_dir = %[3]s/tmp
upload_tmp_dir = %[3]s/tmp
%[4]s`, base, r.Domain, siteData(r.User), sessions+options.ini.String()), nil
}

// start allinea il PHP del sito; se è in funzione lo riavvia solo quando cambia
// qualcosa, o se force.
func (s phpService) start(force bool) (warning string, err error) {
	server, err := s.installed()
	if err != nil {
		return "", err
	}
	files, err := s.files(server)
	if err != nil {
		return "", err
	}
	changed := false
	if files.ini != "" {
		changed, err = s.writeConfig("php.ini", files.ini, func(candidate string) error {
			if err := server.CheckINI(candidate); err != nil {
				return fmt.Errorf("la configurazione di PHP di %s non è valida:\n%w", s.Domain, err)
			}
			return nil
		})
		if err != nil {
			return "", err
		}
	}
	if files.server != "" {
		serverChanged, err := s.writeConfig(s.serverFile(), files.server, func(candidate string) error {
			if s.app == "apache" {
				return checkApache(server, candidate)
			}
			return checkCaddyfile(server, candidate)
		})
		if err != nil {
			return "", err
		}
		changed = changed || serverChanged
	}
	socketChanged, err := writeUnit(s.unit("socket"), files.socket)
	if err != nil {
		return "", err
	}
	serviceChanged, err := writeUnit(s.unit("service"), files.service)
	if err != nil {
		return "", err
	}
	if socketChanged || serviceChanged {
		if err := errors.Join(systemctl("daemon-reload"), systemctl("enable", s.name()+".socket")); err != nil {
			return "", err
		}
	}
	switch {
	case systemctl("is-active", "--quiet", s.name()+".socket") != nil:
		// systemd non apre il socket di un servizio già in funzione
		if err := errors.Join(systemctl("stop", s.name()+".service"), systemctl("start", s.name()+".socket")); err != nil {
			return "", err
		}
	case socketChanged:
		if err := s.renewSocket(); err != nil {
			return "", err
		}
	case changed || serviceChanged || force:
		if s.app == "lsphp" {
			return "", s.renewSocket()
		}
	default:
		return "", nil
	}
	switch s.app {
	case "frankenphp":
		return s.restartFrankenPHP(), nil
	case "apache":
		return s.restartApache(), nil
	}
	return "", nil
}

// renewSocket passa a un PHP nuovo con un socket nuovo, chiudendolo per primo: a
// servizio fermo la prima richiesta lo farebbe ripartire, e non si potrebbe
// riaprire.
func (s phpService) renewSocket() error {
	return errors.Join(systemctl("stop", s.name()+".socket"), systemctl("stop", s.name()+".service"),
		systemctl("start", s.name()+".socket"))
}

func writeUnit(path, content string) (changed bool, err error) {
	previous, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	if string(previous) == content {
		return false, nil
	}
	return true, system.WriteAtomic(path, []byte(content), 0o644)
}

// writeConfig verifica il file prima di metterlo al suo posto. Può contenere
// password: lo leggono solo root e il sito.
func (s phpService) writeConfig(name, content string, check func(candidate string) error) (changed bool, err error) {
	path := filepath.Join(s.dir(), name)
	previous, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	if err == nil && string(previous) == content {
		return false, nil
	}
	_, gid, err := ids(s.User)
	if err != nil {
		return false, err
	}
	if err := os.MkdirAll(s.dir(), 0o755); err != nil {
		return false, err
	}
	candidate := path + ".new"
	defer os.Remove(candidate)
	if err := system.WriteAtomic(candidate, []byte(content), 0o600); err != nil {
		return false, err
	}
	if err := errors.Join(os.Chown(candidate, 0, gid), os.Chmod(candidate, 0o640)); err != nil {
		return false, err
	}
	if err := check(candidate); err != nil {
		return false, err
	}
	return true, os.Rename(candidate, path)
}

// stop toglie il PHP di un sito che non lo usa più.
func (s phpService) stop() error {
	if !exists(s.unit("socket")) && !exists(s.unit("service")) {
		return nil
	}
	return errors.Join(systemctl("disable", "--now", s.name()+".socket"), systemctl("stop", s.name()+".service"),
		remove(s.unit("socket")), remove(s.unit("service")), systemctl("daemon-reload"),
		remove(s.socket()), os.RemoveAll(s.dir()))
}

// syncPHPServices avvia i PHP che servono (start) o toglie quelli che non servono
// più: i primi devono esserci prima che i web server li usino, gli altri restano
// finché li usano.
func syncPHPServices(start bool) (warning string, err error) {
	var warnings []string
	var failures []error
	for _, r := range records() {
		if r.User == "" {
			continue
		}
		for _, app := range siteServices {
			s := phpService{r, app}
			wanted := r.usesService(app) && isEnabled(r.Domain)
			switch {
			case start && wanted:
				warning, err := s.start(false)
				if err != nil {
					return "", err
				}
				if warning != "" {
					warnings = append(warnings, r.Domain+": "+warning)
				}
			case !start && !wanted:
				failures = append(failures, s.stop())
			}
		}
	}
	return strings.Join(warnings, "\n"), errors.Join(failures...)
}
