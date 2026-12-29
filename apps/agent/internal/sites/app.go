package sites

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"nyra/agent/internal/protocol"
	"nyra/agent/internal/stack"
	"nyra/agent/internal/system"
)

// Un sito Node.js è un'app tenuta accesa da un servizio systemd suo, con
// l'utente del sito. Il servizio c'è solo finché il sito è abilitato.

const (
	firstAppPort = 20000 // sotto le porte che Linux usa per le connessioni in uscita
	lastAppPort  = 29999
	// quanto si aspetta che l'app risponda: il pannello si arrende dopo 30 secondi
	appWait = 10 * time.Second
)

func (r *record) service() string  { return "nyra-" + r.User + ".service" }
func (r *record) unitPath() string { return "/etc/systemd/system/" + r.service() }

// assignPort sceglie la porta dell'app, che poi resta sua.
func (r *record) assignPort(previous *record) error {
	if r.Kind != "node" {
		return nil
	}
	if previous != nil && previous.Kind == "node" {
		r.ProxyPort = previous.ProxyPort
		return nil
	}
	taken := map[int]bool{}
	for _, other := range records() {
		if other.ProxyPort != nil {
			taken[*other.ProxyPort] = true
		}
	}
	for port := firstAppPort; port <= lastAppPort; port++ {
		if taken[port] {
			continue
		}
		if listener, err := net.Listen("tcp", ":"+strconv.Itoa(port)); err == nil {
			listener.Close()
			r.ProxyPort = &port
			return nil
		}
	}
	return fmt.Errorf("nessuna porta libera tra %d e %d", firstAppPort, lastAppPort)
}

// systemdQuote toglie ogni significato speciale a un argomento di ExecStart.
// Gli a capo, che chiuderebbero la riga, li esclude già il protocollo.
var systemdQuote = strings.NewReplacer(`\`, `\\`, `"`, `\"`, `%`, `%%`, `$`, `$$`)

// unit è il servizio dell'app. Se si ferma riparte, con attese sempre più lunghe
// dove systemd lo permette (dalla 254).
func (r *record) unit() (string, error) {
	node, err := stack.Installed("node", *r.NodeVersion)
	if err != nil {
		return "", err
	}
	if node == nil {
		return "", fmt.Errorf("Node.js %s non è installato", *r.NodeVersion)
	}
	data := siteData(r.User)
	return fmt.Sprintf(`# Creato da Nyra: viene riscritto dal pannello.
[Unit]
Description=%[1]s (Nyra)
After=network-online.target
Wants=network-online.target
StartLimitIntervalSec=0

[Service]
Type=exec
User=%[2]s
Group=%[2]s
WorkingDirectory=%[3]s
ExecStart=/bin/sh -c "%[4]s"
Environment=PATH=%[5]s:%[6]s:/usr/local/bin:/usr/bin:/bin
Environment=NODE_ENV=production PORT=%[7]d HOST=127.0.0.1 HOSTNAME=127.0.0.1
Environment=HOME=%[8]s TMPDIR=%[8]s/tmp
SyslogIdentifier=app
Restart=always
RestartSec=5
RestartSteps=5
RestartMaxDelaySec=60
TimeoutStopSec=10
LimitNOFILE=65536
NoNewPrivileges=true
CapabilityBoundingSet=
PrivateTmp=true
PrivateDevices=true
ProtectHome=true
ProtectSystem=strict
ReadWritePaths=%[3]s %[8]s

[Install]
WantedBy=multi-user.target
`, r.Domain, r.User, r.Root, systemdQuote.Replace(*r.StartCommand),
		node.Data("bin"), node.Program("bin"), *r.ProxyPort, data), nil
}

// syncApps allinea i servizi delle app ai siti abilitati, riavviando solo le app
// cambiate. Un'app che non parte è un avviso: il sito è a posto, spesso mancano
// ancora i suoi file.
func syncApps() string {
	if !currentFrontend().managed {
		return ""
	}
	warnings := []string{}
	for _, r := range records() {
		if r.User == "" {
			continue
		}
		warning, err := r.syncApp()
		if err != nil {
			warning = err.Error()
		}
		if warning != "" {
			warnings = append(warnings, r.Domain+": "+warning)
		}
	}
	return strings.Join(warnings, "\n")
}

func (r *record) syncApp() (warning string, err error) {
	previous, err := os.ReadFile(r.unitPath())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	if r.Kind != "node" || !isEnabled(r.Domain) {
		if err != nil { // il servizio non c'è
			return "", nil
		}
		return "", errors.Join(systemctl("disable", "--now", r.service()), remove(r.unitPath()), systemctl("daemon-reload"))
	}
	wanted, err := r.unit()
	if err != nil || string(previous) == wanted {
		return "", err
	}
	if err := system.WriteAtomic(r.unitPath(), []byte(wanted), 0o644); err != nil {
		return "", err
	}
	if err := errors.Join(systemctl("daemon-reload"), systemctl("enable", r.service())); err != nil {
		return "", err
	}
	return r.startApp()
}

// startApp riavvia l'app e dice se qualcosa non va.
func (r *record) startApp() (warning string, err error) {
	if err := systemctl("restart", r.service()); err != nil {
		return "", err
	}
	address := ":" + strconv.Itoa(*r.ProxyPort)
	for deadline := time.Now().Add(appWait); ; time.Sleep(200 * time.Millisecond) {
		if appStates([]*record{r})[0] != "active" {
			return "l'app si è fermata subito dopo l'avvio e verrà riprovata. Ultime righe del log:\n" + r.log(15), nil
		}
		if answers("127.0.0.1" + address) {
			break
		}
		if time.Now().After(deadline) {
			return "l'app è partita ma non risponde ancora: deve ascoltare sulla porta indicata da PORT, su 127.0.0.1. " +
				"Se si sta ancora preparando, controlla il log tra poco", nil
		}
	}
	if ip := publicIP(); ip != "" && answers(ip+address) {
		return "l'app risponde anche da fuori, sulla porta " + address[1:] + ", senza passare da nginx: " +
			"a meno che il firewall non la chiuda, falla ascoltare solo sull'indirizzo indicato da HOST", nil
	}
	return "", nil
}

func answers(address string) bool {
	connection, err := net.DialTimeout("tcp", address, time.Second)
	if err != nil {
		return false
	}
	connection.Close()
	return true
}

// publicIP è un indirizzo IPv4 del server diverso da 127.0.0.1.
func publicIP() string {
	addresses, _ := net.InterfaceAddrs()
	for _, address := range addresses {
		if network, ok := address.(*net.IPNet); ok && network.IP.IsGlobalUnicast() && network.IP.To4() != nil {
			return network.IP.String()
		}
	}
	return ""
}

func systemctl(args ...string) error {
	_, stderr, err := system.Exec(nil, "systemctl", args...)
	if err != nil {
		return fmt.Errorf("systemctl %s: %s", args[0], detail(stderr, err))
	}
	return nil
}

// appStates restituisce lo stato dell'app di ogni sito, nello stesso ordine.
func appStates(apps []*record) []string {
	out := make([]string, len(apps))
	if len(apps) == 0 {
		return out
	}
	args := []string{"is-active"}
	for _, r := range apps {
		args = append(args, r.service())
	}
	// esce con errore se un servizio è fermo, ma stampa lo stato di tutti
	stdout, _, _ := system.Exec(nil, "systemctl", args...)
	lines := strings.Fields(stdout)
	for i := range out {
		out[i] = "unknown"
		if len(lines) != len(apps) {
			continue
		}
		switch lines[i] {
		case "active", "inactive", "failed":
			out[i] = lines[i]
		case "activating": // si è fermata e aspetta di ripartire
			out[i] = "failed"
		}
	}
	return out
}

func (r *record) log(lines int) string { return journal(r.service(), lines) }

// journal sono le ultime righe scritte da un servizio.
func journal(service string, lines int) string {
	output, err := system.ExecTail(1<<20, "journalctl", "--no-pager", "-o", "short-iso", "-n", strconv.Itoa(lines), "-u", service)
	if err != nil {
		return detail(output, err)
	}
	return strings.TrimSpace(output)
}

// readApp restituisce un sito Node.js.
func readApp(domain string) (*record, error) {
	r := readRecord(domain)
	if r == nil {
		return nil, errNotFound
	}
	if r.Kind != "node" {
		return nil, errors.New("non è un sito Node.js")
	}
	return r, nil
}

// restart riavvia l'app Node.js o il FrankenPHP del sito.
func (r *record) restart() (warning string, err error) {
	if r.usesFrankenPHP() {
		warning, err = phpService{r, "frankenphp"}.start(true)
		return strings.TrimSpace(warning + "\n" + r.workerProblem()), err
	}
	return r.startApp()
}

// RestartApp serve dopo aver cambiato i file dell'app.
func RestartApp(request *protocol.Request) (any, error) {
	mu.Lock()
	defer mu.Unlock()
	r := readRecord(request.Operation.Payload.String("domain"))
	if r == nil {
		return nil, errNotFound
	}
	if r.Kind != "node" && !r.usesFrankenPHP() {
		return nil, errors.New("non è un sito Node.js né FrankenPHP")
	}
	if !isEnabled(r.Domain) {
		return nil, errors.New("il sito è disabilitato: abilitalo per avviare l'app")
	}
	warning, err := r.restart()
	if err != nil {
		return nil, err
	}
	return result(warning), nil
}

func AppLogs(request *protocol.Request) (any, error) {
	r, err := readApp(request.Operation.Payload.String("domain"))
	if err != nil {
		return nil, err
	}
	tail := 200
	if value := request.Operation.Payload.OptionalInt("tail"); value != nil {
		tail = *value
	}
	return map[string]any{"logs": r.log(tail)}, nil
}

// upgraded riavvia i siti che usano una serie di Node.js, LSPHP o FrankenPHP
// appena aggiornata: altrimenti resterebbero sulla versione vecchia.
func upgraded(app, series string, logLine func(string)) {
	mu.Lock()
	defer mu.Unlock()
	for _, r := range records() {
		if !isEnabled(r.Domain) {
			continue
		}
		restart := func() error { return systemctl("restart", r.service()) }
		switch {
		case app == "node" && r.Kind == "node" && *r.NodeVersion == series:
		case slices.Contains(servicePHP, app) && r.Kind == "php" && r.phpApp() == app && *r.PHPVersion == series:
			restart = func() error {
				warning, err := phpService{r, app}.start(true)
				if warning != "" {
					logLine(warning)
				}
				return err
			}
		default:
			continue
		}
		logLine(r.Domain)
		if err := restart(); err != nil {
			logLine(err.Error())
		}
	}
}

// nodeVersions sono le serie che un sito può usare.
func (f frontend) nodeVersions() ([]string, error) {
	if !f.managed {
		return []string{}, nil
	}
	return stack.Series("node")
}

func (r *record) checkNode(f frontend) error {
	available, err := f.nodeVersions()
	if err != nil {
		return err
	}
	if !f.managed {
		return errors.New("i siti Node.js si possono usare solo con l'nginx installato dall'App Store di Nyra")
	}
	if !slices.Contains(available, *r.NodeVersion) {
		return fmt.Errorf("Node.js %s non è installato: installalo dall'App Store", *r.NodeVersion)
	}
	return nil
}

// nodePlaceholder è l'app di un sito appena creato.
func nodePlaceholder(page string) string {
	literal, _ := json.Marshal(page) // una stringa JSON è anche una stringa JavaScript
	return fmt.Sprintf(`// Creato da Nyra: sostituiscilo con la tua app.
// L'app deve ascoltare su PORT e HOST, che riceve da Nyra.
const page = %s;
require("node:http")
  .createServer((request, response) => {
    response.setHeader("Content-Type", "text/html; charset=utf-8");
    response.end(page);
  })
  .listen(process.env.PORT, process.env.HOST);
`, literal)
}
