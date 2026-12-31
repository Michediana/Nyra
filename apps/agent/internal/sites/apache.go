package sites

import (
	"fmt"
	"strings"

	"nyra/agent/internal/selinux"
	"nyra/agent/internal/stack"
	"nyra/agent/internal/system"
)

// Dove manca il modulo che esegue ogni richiesta con l'utente del suo sito
// (RHEL), i siti con Apache ne hanno uno ciascuno: come LSPHP e FrankenPHP, con
// systemd che tiene aperta la porta e lo avvia alla prima richiesta. Apache non
// ascolta su socket Unix: la porta è del sito, e nessun altro può prenderla.

// apachePerSite è una variabile per i test.
var apachePerSite = stack.ApachePerSite

func (r *record) ownApache() bool { return r.Engine == "apache" && apachePerSite() }

func (s phpService) apacheFiles(server *stack.Instance) (files phpFiles, err error) {
	if s.ApachePort == nil {
		return files, fmt.Errorf("%s: Apache non ha una porta: salva di nuovo le impostazioni del sito", s.Domain)
	}
	host, err := s.apacheHost(*s.ApachePort, "", "syslog:daemon")
	if err != nil {
		return files, err
	}
	files.server = fmt.Sprintf(`%sInclude "%s"
Listen 127.0.0.1:%d
PidFile /run/%[4]s/httpd.pid
ErrorLog syslog:daemon
%[5]s`, engineHeader, server.Config("httpd.conf"), *s.ApachePort, s.name(), host)
	files.socket = fmt.Sprintf(`# Creato da Nyra: viene riscritto dal pannello.
[Unit]
Description=Apache di %s (Nyra)

[Socket]
ListenStream=127.0.0.1:%d
Backlog=511

[Install]
WantedBy=sockets.target
`, s.Domain, *s.ApachePort)
	files.service = fmt.Sprintf(`# Creato da Nyra: viene riscritto dal pannello.
[Unit]
Description=Apache %[1]s di %[2]s (Nyra)
StartLimitIntervalSec=0

[Service]
Type=notify
User=%[3]s
Group=%[3]s
%[4]sEnvironment=TMPDIR=%[5]s/tmp LANG=C
RuntimeDirectory=%[6]s
SyslogIdentifier=apache
KillMode=mixed
KillSignal=SIGWINCH
Restart=on-failure
RestartSec=5
TimeoutStartSec=20
TimeoutStopSec=15
LimitNOFILE=65536
NoNewPrivileges=true
CapabilityBoundingSet=
PrivateTmp=true
PrivateDevices=true
ProtectHome=read-only
ProtectSystem=strict
ProtectProc=invisible
ReadWritePaths=%[7]s %[8]s
`, server.Series, s.Domain, s.User, selinux.ExecStart(fmt.Sprintf(`%s -DFOREGROUND -C "DefaultRuntimeDir /run/%s" -f %s/%s`,
		server.ApacheServer(), s.name(), s.dir(), s.serverFile())), siteData(s.User), s.name(), system.SiteData(), system.WWWRoot())
	return files, nil
}

// checkApache legge la configurazione senza avviare niente.
func checkApache(server *stack.Instance, file string) error {
	_, stderr, err := system.Exec(nil, server.ApacheServer(), "-t", "-f", file)
	if err != nil {
		return fmt.Errorf("la configurazione di Apache non è valida:\n%s", detail(stderr, err))
	}
	return nil
}

// restartApache fa valere le modifiche. Le richieste in corso finiscono, quelle
// nuove aspettano nel socket. Uno non ancora partito resta spento.
func (s phpService) restartApache() (warning string) {
	service := s.name() + ".service"
	if err := systemctl("try-restart", service); err != nil {
		return "Apache non è partito e verrà riprovato. Ultime righe del log:\n" + excerpt(service)
	}
	return ""
}

// serviceLog sono le ultime righe del log del server che ha solo questo sito.
func (r *record) serviceLog(lines int) string {
	return strings.TrimSpace(journal(lines, phpService{r, r.Engine}.name()+".service"))
}
