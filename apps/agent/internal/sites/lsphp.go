package sites

import (
	"cmp"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"nyra/agent/internal/stack"
	"nyra/agent/internal/system"
)

// OpenLiteSpeed usa sempre il PHP di LiteSpeed (LSPHP), uno per sito (vedi
// phpservice.go). Dopo un'ora senza richieste il servizio esce da sé.

func (r *record) usesLSPHP() bool { return r.Kind == "php" && r.Engine == "openlitespeed" }

// poolOptions sono le direttive di un pool PHP-FPM, tradotte per LSPHP e
// FrankenPHP.
type poolOptions struct {
	ini         strings.Builder
	environment strings.Builder
	processes   int
	requests    int // 0 se non è indicato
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
func translatePool(text string, processes int, engine string) (*poolOptions, error) {
	out := &poolOptions{processes: processes}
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
			// quando avviare e fermare i processi lo decide il server
		default:
			err = fmt.Errorf("PHP: %q non si può usare con %s. Valgono php_value, php_flag, php_admin_value, php_admin_flag, env, pm.max_children e pm.max_requests", line, engine)
		}
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// phpOptions sono i limiti del sito e le direttive aggiunte dal pannello.
func (r *record) phpOptions() (*poolOptions, error) {
	engine := "OpenLiteSpeed"
	if r.usesFrankenPHP() {
		engine = phpNames[r.phpApp()]
	}
	custom, err := r.custom("php")
	if err != nil {
		return nil, err
	}
	server, err := stack.Installed(r.phpApp(), *r.PHPVersion)
	if err != nil {
		return nil, err
	}
	if server == nil {
		return nil, fmt.Errorf("%s: %s %s non è installato: installalo dall'App Store", r.Domain, phpNames[r.phpApp()], *r.PHPVersion)
	}
	limits, err := r.phpConf(server, custom)
	if err != nil {
		return nil, err
	}
	options, err := translatePool(limits+custom, r.phpProcesses(), engine)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", r.Domain, err)
	}
	return options, nil
}

func (s phpService) lsphpFiles(server *stack.Instance) (files phpFiles, err error) {
	options, err := s.phpOptions()
	if err != nil {
		return files, err
	}
	if files.ini, err = s.siteINI(server, options); err != nil {
		return files, err
	}

	// nasce con un altro nome e prende il posto di quello vecchio solo quando è
	// pronto: chi lo rinnova non lascia un momento senza
	files.socket = fmt.Sprintf(`# Creato da Nyra: viene riscritto dal pannello.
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
`, s.Domain, s.socket(), s.User, stack.WebUser)

	// Per fermarlo si termina solo il processo principale: gli altri finiscono la
	// richiesta in corso ed escono. OpenLiteSpeed rieseguirebbe da capo una
	// richiesta interrotta, e un ordine verrebbe registrato due volte. Riavviare il
	// servizio non basta a cambiarne le impostazioni: sullo stesso socket i processi
	// vecchi continuerebbero a prendere richieste. Con uno nuovo restano senza ed
	// escono (renewSocket).
	files.service = fmt.Sprintf(`# Creato da Nyra: viene riscritto dal pannello.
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
`, server.Series, s.Domain, s.User, server.LSPHPServer(), options.environment.String(), s.dir(), server.PHPScanDir(),
		siteData(s.User), options.processes, cmp.Or(options.requests, 500), system.SiteData(), system.WWWRoot())
	return files, nil
}
