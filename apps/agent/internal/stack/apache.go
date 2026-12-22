package stack

import (
	"fmt"
	"strings"

	"nyra/agent/internal/system"
)

var apache = &recipe{
	ID: "apache", Name: "Apache", Category: "webserver", Single: true,
	Description: "Dietro nginx, per i siti che usano i file .htaccess. Pacchetti di Ondřej Surý, manutentore Debian di Apache e PHP.",
	account:     WebUser,
	port:        8080,
	packages:    always(`^apache2(-bin|-data)?$`),
	system:      []string{"media-types"}, // /etc/mime.types
	binaries:    []string{"usr/sbin/apache2"},
	versions: func(distro, codename string) ([]Version, error) {
		from := sury("apache2", distro)
		list, err := index(from, codename)
		return releases(list, from, "apache2-bin"), err
	},
	config: func(p paths) (map[string]string, error) {
		var modules strings.Builder
		for _, name := range strings.Fields(apacheModules) {
			fmt.Fprintf(&modules, "LoadModule %[1]s_module modules/mod_%[1]s.so\n", name)
		}
		return map[string]string{"httpd.conf": fmt.Sprintf(`# Creato da Nyra. Puoi modificarlo: gli aggiornamenti non lo sovrascrivono.
# La porta è impostata dal servizio, i siti sono in sites.conf.
ServerRoot %[1]s/usr/lib/apache2
ServerName localhost
PidFile %[2]s/apache.pid
DefaultRuntimeDir %[2]s
ErrorLog %[3]s/error.log
TypesConfig /etc/mime.types

%[4]s
StartServers 1
ServerTokens Prod
ServerSignature Off
UseCanonicalName Off
Timeout 300

# le richieste arrivano solo da nginx, che indica visitatore e protocollo
RemoteIPHeader X-Real-IP
RemoteIPInternalProxy 127.0.0.1
SetEnvIf X-Forwarded-Proto ^https$ HTTPS=on

<Directory />
    AllowOverride None
    Require all denied
</Directory>
<Files ".ht*">
    Require all denied
</Files>

Include %[5]s
`, p.current(), p.runtime(), p.logs(), modules.String(), p.config("sites.conf"))}, nil
	},
	prepare: func(p paths) error {
		return system.WriteAtomic(p.config("sites.conf"), nil, 0o644)
	},
	unit: func(p paths) string {
		return webUnit(p, "Apache", "forking", append(apacheCommand(p), "-k", "start"), p.logs(),
			fmt.Sprintf("User=%[1]s\nGroup=%[1]s\nPIDFile=%[2]s/apache.pid\nExecReload=%[3]s -k graceful\nKillMode=mixed\n",
				p.user(), p.runtime(), apacheCommand(p)))
	},
	test: func(p paths) command {
		return append(command{"runuser", "-u", p.user(), "--"}, append(apacheCommand(p), "-t")...)
	},
}

const apacheModules = `mpm_event access_compat alias auth_basic authn_core authn_file authz_core authz_host
	authz_user deflate dir env expires filter headers mime negotiation proxy proxy_fcgi remoteip reqtimeout
	rewrite setenvif`

func apacheCommand(p paths) command {
	return command{p.current() + "/usr/sbin/apache2", "-f", p.config("httpd.conf"),
		"-C", fmt.Sprintf("Listen 127.0.0.1:%d", p.port)}
}
