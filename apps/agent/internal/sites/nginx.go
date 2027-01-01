package sites

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"nyra/agent/internal/stack"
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

// frontend è l'nginx che riceve il traffico.
type frontend struct {
	managed bool     // installato da Nyra sotto /nyra, non dal sistema
	pending bool     // quello di Nyra, non ancora installato: vedi pending.go
	command []string // vuoto se il programma non si trova
	dir     string   // cartella dei vhost attivi, vuota se nginx non è installato
	fastcgi string   // fastcgi_params
}

func currentFrontend() frontend {
	if os.Getenv("NYRA_NGINX_BIN") == "" && os.Getenv("NYRA_NGINX_SITES_DIR") == "" {
		if own, err := stack.Installed("nginx", ""); err == nil && own != nil {
			return ownFrontend(*own)
		}
	}
	// fastcgi_params è relativo al prefix di nginx: c'è sia su Debian/Ubuntu
	// sia con Homebrew
	f := frontend{dir: systemSitesDir(), fastcgi: "fastcgi_params"}
	if binary := firstExisting("NYRA_NGINX_BIN",
		"/opt/homebrew/bin/nginx", "/usr/local/bin/nginx", "/usr/sbin/nginx", "/usr/bin/nginx"); binary != "" && !ofAnotherPanel(binary) {
		f.command = []string{binary}
	}
	if waitsForNginx(f) {
		f = ownFrontend(stack.Nginx())
		f.pending, f.command = true, nil
	}
	return f
}

func ownFrontend(server stack.Instance) frontend {
	return frontend{managed: true, command: server.NginxCommand(), dir: server.Config("sites"), fastcgi: server.Program("etc/nginx/fastcgi_params")}
}

// run non fa niente finché nginx non c'è: la configurazione la verifica firstStart.
func (f frontend) run(args ...string) (stderr string, err error) {
	if f.pending {
		return "", nil
	}
	_, stderr, err = system.Exec(nil, f.command[0], slices.Concat(f.command[1:], args)...)
	return stderr, err
}

func certbotBinary() string {
	return firstExisting("NYRA_CERTBOT_BIN",
		"/opt/homebrew/bin/certbot", "/usr/local/bin/certbot", "/usr/bin/certbot", "/snap/bin/certbot")
}

func enabledDir() string { return currentFrontend().dir }

// systemSitesDir è già inclusa dalla configurazione predefinita di nginx.
func systemSitesDir() string {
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

// testAndReload valida tutta la configurazione e la ricarica, prima quella dei
// web server a cui nginx passerà le richieste. Un test fallito
// è un errore (chi chiama ripristina); un reload fallito è solo un avviso:
// di solito nginx è fermo e leggerà la configurazione all'avvio.
func testAndReload() (warning string, err error) {
	warning, err = syncEngines()
	if err != nil {
		return "", err
	}
	nginx := currentFrontend()
	if len(nginx.command) == 0 && !nginx.pending {
		return "binario nginx non trovato: configurazione scritta ma non ricaricata", nil
	}
	if err := syncSuspended(nginx); err != nil {
		return "", err
	}
	caching := cachingSites()
	if nginx.managed {
		if err := prepareNginxCaches(caching); err != nil {
			return "", err
		}
	}
	if stderr, err := nginx.run("-t"); err != nil {
		return "", fmt.Errorf("la configurazione non supera nginx -t:\n%s", detail(stderr, err))
	}
	// le app solo ora: con una configurazione rifiutata restano come sono
	warning = strings.TrimSpace(warning + "\n" + syncApps())
	if stderr, err := nginx.run("-s", "reload"); err != nil {
		return strings.TrimSpace("configurazione valida ma reload non riuscito (nginx è in esecuzione?): " + detail(stderr, err) + "\n" + warning), nil
	}
	if nginx.managed {
		if err := dropNginxCaches(caching); err != nil {
			log.Printf("removing old caches: %v", err)
		}
	}
	return warning, nil
}

// rollback va chiamata dopo aver rimesso a posto i file, con l'eventuale
// errore: riallinea anche i web server dietro nginx e le app.
func rollback(cause error, restored ...error) error {
	_, err := syncEngines()
	syncApps()
	return errors.Join(append([]error{cause}, append(restored, err, syncSuspended(currentFrontend()))...)...)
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

// servesFiles: nginx serve i file e a un altro programma passa solo PHP.
func (r *record) servesFiles() bool {
	return !r.isProxy() && (r.Engine == "nginx" || r.Engine == "frankenphp")
}

// backendConf è la parte comune ai blocchi 80 e 443, con ciò che la cache delle
// pagine mette fuori.
func (r *record) backendConf(f frontend) (string, nginxCache, error) {
	// cached avvolge la location che passa le richieste al sito
	cached := func(location, pass string) (string, nginxCache, error) {
		cache, err := r.nginxCacheConf(f, pass)
		return "    location " + location + " {\n" + cache.gate + pass + "    }\n", cache, err
	}
	if !r.isProxy() && !r.servesFiles() {
		server, err := stack.Installed(r.Engine, "")
		if err != nil {
			return "", nginxCache{}, err
		}
		if server == nil {
			return "", nginxCache{}, fmt.Errorf("%s non è installato: installalo dall'App Store", engines[r.Engine].name)
		}
		port := server.Port
		if r.ownApache() {
			if r.ApachePort == nil {
				return "", nginxCache{}, fmt.Errorf("%s: Apache non ha una porta: salva di nuovo le impostazioni del sito", r.Domain)
			}
			port = *r.ApachePort
		}
		// X-Forwarded-For non contiene ciò che dichiara il visitatore: i due
		// server lo prendono per il suo indirizzo
		return cached("/", fmt.Sprintf(`        proxy_pass http://127.0.0.1:%d;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $remote_addr;
        proxy_set_header X-Forwarded-Proto $scheme;
`, port))
	}
	switch r.Kind {
	case "proxy", "node":
		// Upgrade e Connection servono ai WebSocket
		return cached("/", fmt.Sprintf(`        proxy_pass http://127.0.0.1:%d;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_http_version 1.1;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection $http_connection;
`, *r.ProxyPort))
	case "php":
		upstream := phpUpstream(*r.PHPVersion)
		if f.managed && !r.usesFrankenPHP() {
			socket, err := r.phpSocket()
			if err != nil {
				return "", nginxCache{}, err
			}
			upstream = "unix:" + socket
		}
		pass := fmt.Sprintf(`        include %s;
        fastcgi_pass %s;
        fastcgi_index index.php;
        fastcgi_param SCRIPT_FILENAME $document_root$fastcgi_script_name;
`, f.fastcgi, upstream)
		if r.usesFrankenPHP() {
			pass = r.frankenphpProxy()
		}
		before, fallback, after := r.phpRewrite()
		php, cache, err := cached(`~ \.php$`, pass)
		return fmt.Sprintf(`    root %s;
    index index.php index.html;
%s    location / {
        try_files $uri $uri/ %s;
    }
%s%s`, r.docRoot(), before, fallback, php, after), cache, err
	}
	return fmt.Sprintf(`    root %s;
    index index.html index.htm;
    location / {
        try_files %s;
    }
`, r.docRoot(), r.staticFiles()), nginxCache{}, nil
}

// hiddenFiles: .env e .git contengono password e codice. Vale per tutti i web
// server dietro nginx e sta prima delle altre regole.
const hiddenFiles = `    location ~ /\.(?!well-known(/|$)) {
        deny all;
    }
`

// acmeRoot è dove certbot scrive le verifiche. Con l'nginx di Nyra è fuori dal
// sito: certbot è root e il sito potrebbe dirottarne le scritture.
func (r *record) acmeRoot(f frontend) string {
	if f.managed {
		return system.ACMERoot()
	}
	return r.Root
}

func (r *record) nginxConf() (string, error) {
	nginx := currentFrontend()
	backend, cache, err := r.backendConf(nginx)
	if err != nil {
		return "", err
	}
	backend = cache.inside + backend + cache.pages
	if nginx.managed && r.servesFiles() {
		// nginx legge i file di tutti i siti: un collegamento verso il file di
		// un altro proprietario non va seguito. Si controlla da dopo la cartella
		// del sito: quella pubblica è sua e può essere un collegamento
		backend = fmt.Sprintf("    disable_symlinks if_not_owner from=%s;\n", r.Root) + backend
	}
	custom, err := r.includeCustom()
	if err != nil {
		return "", err
	}
	limits, err := r.nginxLimits()
	if err != nil {
		return "", err
	}
	backend = custom + limits + backend
	if !r.isProxy() {
		backend = r.wordpressConf() + hiddenFiles + backend
	}
	outside, inside, err := r.wafConf()
	if err != nil {
		return "", err
	}
	backend = inside + backend
	names := strings.Join(append([]string{r.Domain}, r.Aliases...), " ")
	logs := filepath.Join(siteDir(r.Domain), "logs")
	extra := ""
	if cache.outside != "" {
		extra = cacheLogFields(r.Domain)
	}
	format, definition := r.logFormat(extra)
	expiresOutside, expires := r.browserCacheConf()
	backend = expires + backend
	outside = definition + outside + cache.outside + expiresOutside
	logConf := fmt.Sprintf("    access_log %s %s;\n    error_log %s;\n",
		filepath.Join(logs, "access.log"), format, filepath.Join(logs, "error.log"))
	https := r.certificateReady()

	var conf strings.Builder
	fmt.Fprintf(&conf, `# Generato da Nyra per %s: non modificare a mano, viene
# sovrascritto a ogni salvataggio dal pannello.
%sserver {
    listen 80;
    server_name %s;
%s`, r.Domain, outside, names, logConf)
	// la verifica ACME resta su HTTP anche con il redirect e per i siti proxy
	fmt.Fprintf(&conf, `    location ^~ /.well-known/acme-challenge/ {
        root %s;
%s    }
`, r.acmeRoot(nginx), r.withoutPassword())
	if https && r.SSL.RedirectHTTP {
		conf.WriteString(`    location / {
        return 301 https://$host$request_uri;
    }
`)
	} else {
		conf.WriteString(backend)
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
`, names, *r.SSL.CertPath, *r.SSL.KeyPath, logConf, backend)
	}
	return conf.String(), nil
}
