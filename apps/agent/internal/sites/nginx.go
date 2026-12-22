package sites

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"nyra/agent/internal/system"
)

func firstExisting(env string, candidates ...string) string {
	if value := os.Getenv(env); value != "" {
		candidates = []string{value}
	}
	for _, candidate := range candidates {
		if exists(candidate) {
			return candidate
		}
	}
	return ""
}

// I binari non sono sempre nel PATH dell'agent: si cercano nei percorsi noti.

func nginxBinary() string {
	return firstExisting("NYRA_NGINX_BIN",
		"/opt/homebrew/bin/nginx", "/usr/local/bin/nginx", "/usr/sbin/nginx", "/usr/bin/nginx")
}

func certbotBinary() string {
	return firstExisting("NYRA_CERTBOT_BIN",
		"/opt/homebrew/bin/certbot", "/usr/local/bin/certbot", "/usr/bin/certbot", "/snap/bin/certbot")
}

// enabledDir è la cartella dei vhost attivi, già inclusa dalla configurazione
// predefinita di nginx. Vuota se nginx non è installato.
func enabledDir() string {
	if runtime.GOOS == "linux" {
		return firstExisting("NYRA_NGINX_SITES_DIR", "/etc/nginx/sites-enabled")
	}
	return firstExisting("NYRA_NGINX_SITES_DIR",
		"/opt/homebrew/etc/nginx/servers", "/usr/local/etc/nginx/servers")
}

func enabledLink(dir, domain string) string {
	return filepath.Join(dir, "nyra-"+domain+".conf")
}

func isEnabled(domain string) bool {
	dir := enabledDir()
	return dir != "" && exists(enabledLink(dir, domain))
}

// testAndReload valida tutta la configurazione e la ricarica. Un test fallito
// è un errore (chi chiama ripristina); un reload fallito è solo un avviso:
// di solito nginx è fermo e leggerà la configurazione all'avvio.
func testAndReload() (warning string, err error) {
	nginx := nginxBinary()
	if nginx == "" {
		return "binario nginx non trovato: configurazione scritta ma non ricaricata", nil
	}
	if _, stderr, err := system.Exec(nil, nginx, "-t"); err != nil {
		return "", fmt.Errorf("la configurazione non supera nginx -t:\n%s", detail(stderr, err))
	}
	if _, stderr, err := system.Exec(nil, nginx, "-s", "reload"); err != nil {
		return "configurazione valida ma reload non riuscito (nginx è in esecuzione?): " + detail(stderr, err), nil
	}
	return "", nil
}

func detail(stderr string, err error) string {
	if text := strings.TrimSpace(stderr); text != "" {
		return text
	}
	return err.Error()
}

// phpUpstream: su Debian/Ubuntu ogni versione ha il proprio socket; con
// Homebrew php-fpm ascolta sulla 9000 qualunque sia la versione.
func phpUpstream(version string) string {
	if runtime.GOOS == "linux" {
		return "unix:/run/php/php" + version + "-fpm.sock"
	}
	return "127.0.0.1:9000"
}

// backendConf è la parte comune ai blocchi 80 e 443.
func (r *record) backendConf() string {
	switch r.Kind {
	case "proxy":
		return fmt.Sprintf(`    location / {
        proxy_pass http://127.0.0.1:%d;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
    }
`, *r.ProxyPort)
	case "php":
		// fastcgi_params è relativo al prefix di nginx: c'è sia su
		// Debian/Ubuntu sia con Homebrew
		return fmt.Sprintf(`    root %s;
    index index.php index.html;
    location / {
        try_files $uri $uri/ /index.php?$query_string;
    }
    location ~ \.php$ {
        include fastcgi_params;
        fastcgi_pass %s;
        fastcgi_index index.php;
        fastcgi_param SCRIPT_FILENAME $document_root$fastcgi_script_name;
    }
`, r.Root, phpUpstream(*r.PHPVersion))
	}
	return fmt.Sprintf(`    root %s;
    index index.html index.htm;
    location / {
        try_files $uri $uri/ =404;
    }
`, r.Root)
}

func (r *record) nginxConf() string {
	names := strings.Join(append([]string{r.Domain}, r.Aliases...), " ")
	logs := filepath.Join(siteDir(r.Domain), "logs")
	logConf := fmt.Sprintf("    access_log %s;\n    error_log %s;\n",
		filepath.Join(logs, "access.log"), filepath.Join(logs, "error.log"))
	https := r.certificateReady()

	var conf strings.Builder
	fmt.Fprintf(&conf, `# Generato da Nyra per %s: non modificare a mano, viene
# sovrascritto a ogni salvataggio dal pannello.
server {
    listen 80;
    server_name %s;
%s`, r.Domain, names, logConf)
	// la verifica ACME resta su HTTP anche con il redirect e per i siti proxy
	fmt.Fprintf(&conf, `    location ^~ /.well-known/acme-challenge/ {
        root %s;
    }
`, r.Root)
	if https && r.SSL.RedirectHTTP {
		conf.WriteString(`    location / {
        return 301 https://$host$request_uri;
    }
`)
	} else {
		conf.WriteString(r.backendConf())
	}
	conf.WriteString("}\n")

	if https {
		fmt.Fprintf(&conf, `
server {
    listen 443 ssl;
    server_name %s;
    ssl_certificate %s;
    ssl_certificate_key %s;
%s%s}
`, names, *r.SSL.CertPath, *r.SSL.KeyPath, logConf, r.backendConf())
	}
	return conf.String()
}
