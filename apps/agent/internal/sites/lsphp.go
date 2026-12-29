package sites

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"nyra/agent/internal/stack"
	"nyra/agent/internal/system"
)

// OpenLiteSpeed usa sempre il PHP di LiteSpeed (LSPHP). Ogni sito ha il suo, con
// l'utente del sito: systemd tiene aperto il socket e avvia il servizio alla
// prima richiesta; dopo un'ora senza richieste il servizio esce da sé.

const lsphpSockets = "/run/nyra-lsphp"

func (r *record) usesLSPHP() bool { return r.Kind == "php" && r.Engine == "openlitespeed" }

// phpApp è l'app dello stack che esegue il PHP del sito.
func (r *record) phpApp() string {
	if r.usesLSPHP() {
		return "lsphp"
	}
	return "php"
}

func (r *record) lsphpSocket() string { return lsphpSockets + "/" + r.User + ".sock" }
func (r *record) lsphpUnit(kind string) string {
	return "/etc/systemd/system/nyra-lsphp-" + r.User + "." + kind
}
func (r *record) lsphpDir() string {
	return filepath.Join(system.Home(), "etc", "lsphp", "sites", r.User)
}

// poolOptions sono le direttive di un pool PHP-FPM, tradotte per LSPHP.
type poolOptions struct {
	ini         strings.Builder
	environment strings.Builder
	processes   int
	requests    int
}

var (
	poolLine  = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_.]*)(?:\[\s*([^\]\s]+)\s*\])?\s*=\s*(.*)$`)
	iniName   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]*$`)
	envName   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	envQuotes = strings.NewReplacer(`\`, `\\`, `"`, `\"`, `%`, `%%`)
)

// translatePool legge le direttive nel formato di PHP-FPM, così quelle scritte
// dal pannello valgono con ogni web server. Ciò che non si può tradurre è un
// errore: ignorarlo in silenzio sarebbe peggio.
func translatePool(text string, processes int) (*poolOptions, error) {
	out := &poolOptions{processes: processes, requests: 500}
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == ';' || line[0] == '#' {
			continue
		}
		match := poolLine.FindStringSubmatch(line)
		if match == nil {
			return nil, fmt.Errorf("PHP: %q non è una direttiva valida", line)
		}
		kind, name, value := match[1], match[2], match[3]
		number := func(target *int) error {
			parsed, err := strconv.Atoi(strings.TrimSpace(strings.SplitN(value, ";", 2)[0]))
			if err != nil || parsed < 1 {
				return fmt.Errorf("PHP: %s vuole un numero maggiore di zero", kind)
			}
			*target = parsed
			return nil
		}
		var err error
		switch {
		case (kind == "php_value" || kind == "php_flag" || kind == "php_admin_value" || kind == "php_admin_flag") && iniName.MatchString(name):
			fmt.Fprintf(&out.ini, "%s = %s\n", name, value)
		case kind == "env" && envName.MatchString(name):
			fmt.Fprintf(&out.environment, "Environment=\"%s=%s\"\n", name, envQuotes.Replace(strings.Trim(value, `"`)))
		case kind == "pm.max_children" && name == "":
			err = number(&out.processes)
		case kind == "pm.max_requests" && name == "":
			err = number(&out.requests)
		case (kind == "pm" || strings.HasPrefix(kind, "pm.")) && name == "":
			// quando avviare e fermare i processi lo decide LSPHP
		default:
			err = fmt.Errorf("PHP: %q non si può usare con OpenLiteSpeed. Valgono php_value, php_flag, php_admin_value, php_admin_flag, env, pm.max_children e pm.max_requests", line)
		}
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (r *record) lsphpOptions() (*poolOptions, error) {
	custom, err := r.custom("php")
	if err != nil {
		return nil, err
	}
	options, err := translatePool(r.php().poolConf(custom)+custom, r.phpProcesses())
	if err != nil {
		return nil, fmt.Errorf("%s: %w", r.Domain, err)
	}
	return options, nil
}

// lsphpFiles sono il php.ini del sito (quello comune più i suoi limiti) e i due
// file di systemd.
func (r *record) lsphpFiles(server *stack.Instance) (ini, socket, service string, err error) {
	options, err := r.lsphpOptions()
	if err != nil {
		return "", "", "", err
	}
	base, err := os.ReadFile(server.Config("php.ini"))
	if err != nil {
		return "", "", "", err
	}
	data := siteData(r.User)
	ini = fmt.Sprintf(`; Generato da Nyra: non modificare a mano, viene riscritto dal pannello.
%s
; --- %s
[PHP]
sys_temp_dir = %[3]s/tmp
upload_tmp_dir = %[3]s/tmp
session.save_path = %[3]s/sessions
%[4]s`, base, r.Domain, data, options.ini.String())

	// nasce con un altro nome e prende il posto di quello vecchio solo quando è
	// pronto: renewLSPHP non lascia un momento senza
	socket = fmt.Sprintf(`# Creato da Nyra: viene riscritto dal pannello.
[Unit]
Description=PHP di %[1]s (Nyra)

[Socket]
ListenStream=%[2]s.new
ExecStartPost=/bin/mv -fT %[2]s.new %[2]s
SocketUser=%[3]s
SocketGroup=%[4]s
SocketMode=0660
DirectoryMode=0755
Backlog=511

[Install]
WantedBy=sockets.target
`, r.Domain, r.lsphpSocket(), r.User, stack.WebUser)

	// Per fermarlo si termina solo il processo principale: gli altri finiscono la
	// richiesta in corso ed escono. OpenLiteSpeed rieseguirebbe da capo una
	// richiesta interrotta, e un ordine verrebbe registrato due volte.
	service = fmt.Sprintf(`# Creato da Nyra: viene riscritto dal pannello.
[Unit]
Description=PHP %[1]s di %[2]s (Nyra)
StartLimitIntervalSec=0

[Service]
Type=exec
User=%[3]s
Group=%[3]s
ExecStart=%[4]s
StandardInput=socket
StandardOutput=journal
StandardError=journal
%[5]sEnvironment=PHPRC=%[6]s PHP_INI_SCAN_DIR=%[7]s TMPDIR=%[8]s/tmp
Environment=PHP_LSAPI_CHILDREN=%[9]d PHP_LSAPI_MAX_REQUESTS=%[10]d
Environment=LSAPI_MAX_IDLE=30 LSAPI_PGRP_MAX_IDLE=3600
KillMode=process
KillSignal=SIGKILL
SuccessExitStatus=SIGKILL
LimitNOFILE=65536
NoNewPrivileges=true
CapabilityBoundingSet=
PrivateTmp=true
ProtectHome=read-only
ProtectSystem=strict
ProtectProc=invisible
ReadWritePaths=%[11]s %[12]s
`, server.Series, r.Domain, r.User, server.LSPHPServer(), options.environment.String(), r.lsphpDir(), server.PHPScanDir(),
		data, options.processes, options.requests, system.SiteData(), system.WWWRoot())
	return ini, socket, service, nil
}

// startLSPHP allinea il PHP del sito; se è in funzione lo riavvia solo quando
// cambia qualcosa.
func (r *record) startLSPHP() error {
	server, err := stack.Installed("lsphp", *r.PHPVersion)
	if err != nil {
		return err
	}
	if server == nil {
		return fmt.Errorf("%s: LSPHP %s non è installato: installalo dall'App Store", r.Domain, *r.PHPVersion)
	}
	ini, socket, service, err := r.lsphpFiles(server)
	if err != nil {
		return err
	}
	iniChanged, err := r.writeLSPHPIni(server, ini)
	if err != nil {
		return err
	}
	unitsChanged := false
	for kind, content := range map[string]string{"socket": socket, "service": service} {
		previous, err := os.ReadFile(r.lsphpUnit(kind))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if string(previous) == content {
			continue
		}
		if err := system.WriteAtomic(r.lsphpUnit(kind), []byte(content), 0o644); err != nil {
			return err
		}
		unitsChanged = true
	}
	name := "nyra-lsphp-" + r.User
	if unitsChanged {
		if err := errors.Join(systemctl("daemon-reload"), systemctl("enable", name+".socket")); err != nil {
			return err
		}
	}
	if systemctl("is-active", "--quiet", name+".socket") != nil {
		// systemd non apre il socket di un servizio già in funzione
		return errors.Join(systemctl("stop", name+".service"), systemctl("start", name+".socket"))
	}
	if iniChanged || unitsChanged {
		return r.renewLSPHP()
	}
	return nil
}

// renewLSPHP passa a un PHP nuovo senza interrompere richieste. Riavviare il
// servizio non basta: i processi vecchi finiscono la richiesta in corso, ma sullo
// stesso socket continuerebbero a prenderne altre, con le impostazioni di prima.
// Con uno nuovo restano senza ed escono. Il socket si chiude per primo: a servizio
// fermo la prima richiesta lo farebbe ripartire, e non si potrebbe riaprire.
func (r *record) renewLSPHP() error {
	name := "nyra-lsphp-" + r.User
	return errors.Join(systemctl("stop", name+".socket"), systemctl("stop", name+".service"), systemctl("start", name+".socket"))
}

// writeLSPHPIni verifica il file prima di metterlo al suo posto. Può contenere
// password: lo leggono solo root e il sito.
func (r *record) writeLSPHPIni(server *stack.Instance, content string) (changed bool, err error) {
	path := filepath.Join(r.lsphpDir(), "php.ini")
	previous, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	if err == nil && string(previous) == content {
		return false, nil
	}
	_, gid, err := ids(r.User)
	if err != nil {
		return false, err
	}
	if err := os.MkdirAll(r.lsphpDir(), 0o755); err != nil {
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
	if err := server.CheckINI(candidate); err != nil {
		return false, fmt.Errorf("la configurazione di PHP di %s non è valida:\n%w", r.Domain, err)
	}
	return true, os.Rename(candidate, path)
}

// stopLSPHP toglie il PHP di un sito che non lo usa più.
func (r *record) stopLSPHP() error {
	if !exists(r.lsphpUnit("socket")) && !exists(r.lsphpUnit("service")) {
		return nil
	}
	name := "nyra-lsphp-" + r.User
	return errors.Join(systemctl("disable", "--now", name+".socket"), systemctl("stop", name+".service"),
		remove(r.lsphpUnit("socket")), remove(r.lsphpUnit("service")), systemctl("daemon-reload"),
		remove(r.lsphpSocket()), os.RemoveAll(r.lsphpDir()))
}

// syncLSPHP avvia i PHP che servono (start) o toglie quelli che non servono più:
// i primi devono esserci prima che OpenLiteSpeed li usi, gli altri restano
// finché li usa.
func syncLSPHP(start bool) error {
	var failures []error
	for _, r := range records() {
		if r.User == "" {
			continue
		}
		wanted := r.usesLSPHP() && isEnabled(r.Domain)
		switch {
		case start && wanted:
			if err := r.startLSPHP(); err != nil {
				return err
			}
		case !start && !wanted:
			failures = append(failures, r.stopLSPHP())
		}
	}
	return errors.Join(failures...)
}
