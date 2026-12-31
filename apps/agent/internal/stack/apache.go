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
	rootLogs:    true,
	// esegue ogni richiesta con l'utente del sito: un .htaccess non può così
	// arrivare ai file o al PHP degli altri siti
	extra:    []string{"libapache2-mpm-itk"},
	packages: always(`^apache2(-bin|-data)?$`),
	system:   []string{"media-types"}, // /etc/mime.types
	binaries: []string{"usr/sbin/apache2", "usr/lib/apache2/modules/mpm_itk.so"},
	versions: func(distro, codename string) ([]Version, error) {
		from, list, err := firstPublished(surySources("apache2", distro), codename)
		return releases(list, from, "apache2-bin"), err
	},
	editable: []string{"httpd.conf"},
	config: func(p paths) (map[string]string, error) {
		modules := apacheLoad("mpm_prefork") + "LoadModule mpm_itk_module modules/mpm_itk.so\n" + apacheLoad(apacheModules)
		return map[string]string{"httpd.conf": fmt.Sprintf(`# Creato da Nyra. Puoi modificarlo: gli aggiornamenti non lo sovrascrivono.
# La porta è impostata dal servizio, i siti sono in sites.conf.
ServerRoot %[1]s/usr/lib/apache2
ServerName localhost
PidFile %[2]s/apache.pid
DefaultRuntimeDir %[2]s
ErrorLog %[3]s/error.log
TypesConfig /etc/mime.types

%[4]s
User %[6]s
Group %[6]s
StartServers 1
MinSpareServers 1
MaxSpareServers 5
MaxRequestWorkers 150
%[7]s
Include %[5]s
`, p.current(), p.runtime(), p.logs(), modules, p.config("sites.conf"), p.user(), apacheCommon)}, nil
	},
	prepare: func(p paths) error {
		return system.WriteAtomic(p.config("sites.conf"), nil, 0o644)
	},
	unit: func(p paths) string {
		return webUnit(p, "Apache", "forking", append(apacheCommand(p), "-k", "start"), p.logs(),
			fmt.Sprintf("PIDFile=%[1]s/apache.pid\nExecReload=%[2]s -k graceful\nKillMode=mixed\n"+
				"CapabilityBoundingSet=CAP_SETUID CAP_SETGID CAP_DAC_READ_SEARCH CAP_SYS_NICE CAP_KILL\n",
				p.runtime(), apacheCommand(p)))
	},
	test: func(p paths) command {
		return append(apacheCommand(p), "-t")
	},
}

const apacheModules = `access_compat alias auth_basic authn_core authn_file authz_core authz_host
	authz_user deflate dir env expires filter headers mime negotiation proxy proxy_fcgi remoteip reqtimeout
	rewrite setenvif`

// apacheCommon sono le impostazioni di httpd.conf uguali su ogni sistema.
const apacheCommon = `ServerTokens Prod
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
`

func apacheLoad(names string) string {
	var out strings.Builder
	for _, name := range strings.Fields(names) {
		fmt.Fprintf(&out, "LoadModule %[1]s_module modules/mod_%[1]s.so\n", name)
	}
	return out.String()
}

func apacheCommand(p paths) command {
	return command{p.current() + "/usr/sbin/apache2", "-f", p.config("httpd.conf"),
		"-C", fmt.Sprintf("Listen 127.0.0.1:%d", p.port)}
}
