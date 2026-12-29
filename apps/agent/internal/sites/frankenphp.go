package sites

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"nyra/agent/internal/stack"
	"nyra/agent/internal/system"
)

// Con FrankenPHP nginx serve i file e sceglie lo script come con PHP-FPM, quindi
// valgono le stesse regole di riscrittura; al sito passa solo le richieste PHP.
// Il server di ogni sito ascolta solo sul suo socket.

const caddyfile = "Caddyfile"

func (r *record) usesFrankenPHP() bool { return r.Kind == "php" && r.Engine == "frankenphp" }

// workers sono gli script, nella cartella pubblica, che tengono l'app in memoria.
// Quello di Laravel lo crea Octane; Symfony usa il suo index.php.
var workers = map[string]string{"laravel": "frankenphp-worker.php", "symfony": "index.php"}

// workerScript è lo script del sito, vuoto in modalità classica.
func (r *record) workerScript() string {
	if name := workers[r.Worker]; name != "" && r.usesFrankenPHP() {
		return filepath.Join(r.docRoot(), name)
	}
	return ""
}

// workerProblem: senza lo script FrankenPHP non partirebbe, ad esempio prima che i
// file del sito siano stati caricati. Fino ad allora il sito va in modalità classica.
func (r *record) workerProblem() string {
	script := r.workerScript()
	if script == "" || exists(script) {
		return ""
	}
	hint := ""
	if r.Worker == "laravel" {
		hint = " Lo crea il comando \"php artisan octane:install --server=frankenphp\"."
	}
	return "la modalità worker è in attesa del file " + script + ", intanto il sito funziona senza." + hint +
		" Quando c'è, riavvia l'app."
}

// frankenphpProxy sono le direttive nginx che passano una richiesta PHP. I dati
// che con FastCGI sarebbero parametri viaggiano in intestazioni, che nginx
// sostituisce sempre: chi visita il sito non può sceglierle.
func (r *record) frankenphpProxy() string {
	return fmt.Sprintf(`        proxy_pass http://unix:%s;
        proxy_http_version 1.1;
        proxy_redirect off;
        proxy_set_header Connection "";
        proxy_set_header Host $host;
        proxy_set_header X-Nyra-Uri $request_uri;
        proxy_set_header X-Nyra-Addr $remote_addr;
        proxy_set_header X-Nyra-Https $https;
        proxy_set_header X-Nyra-Port $server_port;
        proxy_set_header X-Nyra-Scheme $scheme;
`, phpService{r, "frankenphp"}.socket())
}

// caddyConf: i thread nascono quando servono, fino al numero di processi scelto
// per il sito. L'interfaccia di amministrazione è spenta: risponderebbe a
// chiunque sul server.
func (r *record) caddyConf(options *poolOptions) string {
	initial, limit, block := min(2, options.processes), options.processes, ""
	if script := r.workerScript(); script != "" && exists(script) {
		block = fmt.Sprintf(`
		worker {
			file "%s"
			num %d
			match *
		}`, script, initial)
		initial, limit = 1, limit+1 // FrankenPHP ne vuole anche uno fuori dai worker
	}
	requests := ""
	if options.requests > 0 {
		requests = fmt.Sprintf("\n\t\tmax_requests %d", options.requests)
	}
	return fmt.Sprintf(`# Generato da Nyra: non modificare a mano, viene riscritto dal pannello.
{
	admin off
	auto_https off
	persist_config off
	# un riavvio lascia finire le richieste in corso
	grace_period 10s
	log {
		level WARN
		format console {
			level_format upper
		}
	}
	frankenphp {
		num_threads %d
		max_threads %d%s
	}
}

http:// {
	bind fd/3 {
		protocols h1
	}
	root "%s"
	php {
		resolve_root_symlink false
		env REQUEST_URI {http.request.header.X-Nyra-Uri}
		env REMOTE_ADDR {http.request.header.X-Nyra-Addr}
		env HTTPS {http.request.header.X-Nyra-Https}
		env SERVER_PORT {http.request.header.X-Nyra-Port}
		env REQUEST_SCHEME {http.request.header.X-Nyra-Scheme}%s
	}
}
`, initial, limit, requests, r.docRoot(), block)
}

// checkCaddyfile legge la configurazione senza avviare niente.
func checkCaddyfile(server *stack.Instance, file string) error {
	_, stderr, err := system.Exec(nil, server.FrankenPHPServer(), "adapt", "--adapter", "caddyfile", "--config", file)
	if err != nil {
		return fmt.Errorf("la configurazione di FrankenPHP non è valida:\n%s", detail(stderr, err))
	}
	return nil
}

func (s phpService) frankenphpFiles(server *stack.Instance) (files phpFiles, err error) {
	options, err := s.phpOptions()
	if err != nil {
		return files, err
	}
	if files.ini, err = s.siteINI(server, options); err != nil {
		return files, err
	}
	files.server = s.caddyConf(options)
	files.socket = fmt.Sprintf(`# Creato da Nyra: viene riscritto dal pannello.
[Unit]
Description=FrankenPHP di %[1]s (Nyra)

[Socket]
ListenStream=%[2]s
SocketUser=%[3]s
SocketGroup=%[4]s
SocketMode=0660
DirectoryMode=0755
Backlog=511

[Install]
WantedBy=sockets.target
`, s.Domain, s.socket(), s.User, stack.WebUser)
	worker := ""
	if s.Worker == "laravel" {
		// le imposterebbe il comando octane:start, che qui non serve
		worker = "Environment=LARAVEL_OCTANE=1 MAX_REQUESTS=500\n"
	}
	// StartLimitIntervalSec: dopo troppi errori systemd chiuderebbe anche il socket
	files.service = fmt.Sprintf(`# Creato da Nyra: viene riscritto dal pannello.
[Unit]
Description=FrankenPHP %[1]s di %[2]s (Nyra)
StartLimitIntervalSec=0

[Service]
Type=notify
User=%[3]s
Group=%[3]s
WorkingDirectory=%[4]s
ExecStart=%[5]s run --adapter caddyfile --config %[6]s/%[7]s
%[8]s%[9]sEnvironment=PHPRC=%[6]s PHP_INI_SCAN_DIR=%[10]s
Environment=HOME=%[11]s TMPDIR=%[11]s/tmp XDG_DATA_HOME=/tmp/data XDG_CONFIG_HOME=/tmp/config
SyslogIdentifier=frankenphp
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
ReadWritePaths=%[12]s %[13]s
`, server.Series, s.Domain, s.User, s.Root, server.FrankenPHPServer(), s.dir(), caddyfile, worker,
		options.environment.String(), server.PHPScanDir(), siteData(s.User), system.SiteData(), system.WWWRoot())
	return files, nil
}

// restartFrankenPHP fa valere le modifiche. Durante il riavvio le richieste
// aspettano nel socket. In modalità classica un servizio non ancora partito resta
// spento; un worker si avvia subito, per sapere se l'app funziona.
func (s phpService) restartFrankenPHP() (warning string) {
	service, action, script := s.name()+".service", "try-restart", s.workerScript()
	worker := script != "" && exists(script)
	if worker {
		action = "restart"
	}
	err := systemctl(action, service)
	// Caddy si dichiara pronto a systemd anche quando sta per uscire con un errore
	for i := 0; i < 5 && worker && err == nil; i++ {
		time.Sleep(100 * time.Millisecond)
		err = systemctl("is-active", "--quiet", service)
	}
	if err != nil {
		return "FrankenPHP non è partito e verrà riprovato. Ultime righe del log:\n" + journal(service, 15)
	}
	return ""
}

// frankenphpLog sono le ultime righe del log del sito.
func (r *record) frankenphpLog(lines int) string {
	return strings.TrimSpace(journal(phpService{r, "frankenphp"}.name()+".service", lines))
}
