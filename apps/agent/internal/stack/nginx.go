package stack

import (
	_ "embed"
	"fmt"
	"os"

	"nyra/agent/internal/system"
)

// Chiavi di nginx.org, da https://nginx.org/keys/nginx_signing.key:
// 8540A6F18833A80E9C1653A42FD21310B49F6B46,
// 573BFD6B3D8FBC641079A6ABABF5BD827BD9BF62,
// 9E9BE90EACBCDE69FE9B204CBCDCD8A38D88A2B3
//
//go:embed keys/nginx.asc
var nginxKey []byte

// nginx riceve tutto il traffico; gli altri web server stanno dietro.
var nginx = &recipe{
	ID: "nginx", Name: "Nginx", Category: "webserver", Single: true,
	Description: "Il web server che riceve tutte le richieste, dai pacchetti ufficiali di nginx.org.",
	account:     WebUser,
	fixed:       []int{80, 443},
	rootLogs:    true,
	packages:    always(`^nginx$`),
	binaries:    []string{"usr/sbin/nginx"},
	versions:    nginxVersions,
	editable:    []string{"nginx.conf"},
	config: func(p paths) (map[string]string, error) {
		return map[string]string{"nginx.conf": fmt.Sprintf(`# Creato da Nyra. Puoi modificarlo: gli aggiornamenti non lo sovrascrivono.
user %[1]s;
worker_processes auto;
pid %[2]s/nginx.pid;
error_log %[3]s/error.log;

events {
    worker_connections 1024;
}

http {
    include %[4]s/etc/nginx/mime.types;
    default_type application/octet-stream;
    access_log %[3]s/access.log;

    sendfile on;
    server_tokens off;
    keepalive_timeout 65;
    client_max_body_size 128m;
    server_names_hash_bucket_size 128;
    gzip on;
    gzip_proxied any;
    gzip_types text/css text/plain text/xml application/javascript application/json application/xml image/svg+xml;

    client_body_temp_path %[5]s/body;
    proxy_temp_path %[5]s/proxy;
    fastcgi_temp_path %[5]s/fastcgi;
    uwsgi_temp_path %[5]s/uwsgi;
    scgi_temp_path %[5]s/scgi;

    # chi chiede un dominio sconosciuto non deve ricevere il primo sito
    server {
        listen 80 default_server;
        listen 443 ssl default_server;
        ssl_reject_handshake on;
        return 404;
    }

    include %[6]s/*.conf;
}
`, p.user(), p.runtime(), p.logs(), p.current(), p.data(), p.config("sites"))}, nil
	},
	prepare: func(p paths) error {
		// la cartella dei siti deve esserci all'avvio perché il servizio
		// possa scriverci i log
		for _, dir := range []string{p.config("sites"), system.SitesRoot(), system.ACMERoot()} {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return err
			}
		}
		return nil
	},
	unit: func(p paths) string {
		return webUnit(p, "nginx", "forking", nginxCommand(p), p.logs()+" "+p.data()+" "+system.SitesRoot(),
			"PIDFile="+p.runtime()+"/nginx.pid\nExecReload=/bin/sh -c 'kill -HUP $MAINPID'\nKillMode=mixed\n"+privileges+"CAP_NET_BIND_SERVICE\n")
	},
	test: func(p paths) command { return append(nginxCommand(p), "-t") },
}

func nginxCommand(p paths) command {
	return command{p.current() + "/usr/sbin/nginx", "-c", p.config("nginx.conf"), "-e", p.logs() + "/error.log"}
}

// NginxCommand è il comando di nginx con la sua configurazione.
func (i Instance) NginxCommand() []string { return nginxCommand(pathsOf(i)) }

// nginxVersions unisce i due rami di nginx.org: stabile (minore pari) e
// mainline (dispari). Solo l'ultima serie di ognuno riceve correzioni.
func nginxVersions(distro, codename string) ([]Version, error) {
	out := []Version{}
	for branch, support := range map[string]string{"": "stable", "mainline/": "rolling"} {
		from := source{url: "https://nginx.org/packages/" + branch + distro, component: "nginx", key: nginxKey}
		if distro == "rhel" {
			from.url, from.rpm = from.url+"/"+codename+"/"+rpmArch(), true
		}
		list, err := index(from, codename)
		if err != nil {
			return nil, err
		}
		found, latest := releases(list, from, "nginx"), ""
		for _, version := range found {
			if latest == "" || compare(version.Series, latest) > 0 {
				latest = version.Series
			}
		}
		for _, version := range found {
			version.Support = support
			if version.Series != latest {
				version.Support = "eol"
			}
			out = append(out, version)
		}
	}
	return out, nil
}
