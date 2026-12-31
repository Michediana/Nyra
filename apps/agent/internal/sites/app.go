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

// service è il servizio della copia che riceve le richieste: vedi restart.go.
func (r *record) service() string {
	if r.appSettings().Slot == 1 {
		return "nyra-" + r.User + "-2.service"
	}
	return "nyra-" + r.User + ".service"
}

func (r *record) unitPath() string { return "/etc/systemd/system/" + r.service() }

// assignPort sceglie la porta dell'app, o dell'Apache del sito, che poi resta sua.
func (r *record) assignPort(previous *record) (err error) {
	if r.ownApache() {
		if previous != nil && previous.ApachePort != nil {
			r.ApachePort = previous.ApachePort
			return nil
		}
		r.ApachePort, err = freePort()
		return err
	}
	if r.Kind != "node" {
		return nil
	}
	if previous != nil && previous.Kind == "node" {
		r.ProxyPort = previous.ProxyPort
		return nil
	}
	port, err := freePort()
	r.ProxyPort = port
	return err
}

// freePort è la prima porta che nessun'app usa o tiene per sé.
func freePort() (*int, error) {
	taken := map[int]bool{}
	for _, other := range records() {
		for _, port := range []*int{other.ProxyPort, other.ApachePort, other.appSettings().SparePort} {
			if port != nil {
				taken[*port] = true
			}
		}
	}
	for port := firstAppPort; port <= lastAppPort; port++ {
		if !taken[port] && portFree(port) {
			return &port, nil
		}
	}
	return nil, fmt.Errorf("nessuna porta libera tra %d e %d", firstAppPort, lastAppPort)
}

func portFree(port int) bool {
	listener, err := net.Listen("tcp", ":"+strconv.Itoa(port))
	if err != nil {
		return false
	}
	listener.Close()
	return true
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
	extra := ""
	if len(r.readEnv()) > 0 {
		extra = "EnvironmentFile=" + r.envFile() + "\n"
	}
	if limit := r.appSettings().MemoryMB; limit != nil {
		// senza swap: un'app che perde memoria riempirebbe anche quella
		extra += fmt.Sprintf("MemoryMax=%dM\nMemorySwapMax=0\nOOMPolicy=kill\n", *limit)
	}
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
%[9]sSyslogIdentifier=app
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
		node.Data("bin"), node.Program("bin"), *r.ProxyPort, data, extra), nil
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
		if err := r.syncLaravel(); err != nil {
			warnings = append(warnings, r.Domain+", attività e code di Laravel: "+err.Error())
		}
		if err := r.syncCron(); err != nil {
			warnings = append(warnings, r.Domain+", cron: "+err.Error())
		}
	}
	return strings.Join(warnings, "\n")
}

func (r *record) syncApp() (warning string, err error) {
	if !r.runsApp() {
		return "", errors.Join(r.removeApp(), r.standby().removeApp())
	}
	changed, err := r.appChanged()
	if err != nil {
		return "", err
	}
	if !changed {
		return "", nil
	}
	if r.canSwap() {
		if failed := restarts.refused(r); failed != "" {
			return "le ultime impostazioni dell'app non sono ancora attive: corretto il problema, usa Riavvia. " + failed, nil
		}
		restarts.request(r.Domain) // comincia quando chi chiama ha finito
		return "", nil
	}
	return r.launch()
}

// runsApp: l'app di questo sito deve essere accesa.
func (r *record) runsApp() bool {
	return r.Kind == "node" && r.User != "" && isEnabled(r.Domain) && !r.appSettings().Stopped
}

// appChanged dice se il servizio è diverso da quello che servirebbe adesso.
func (r *record) appChanged() (bool, error) {
	unit, err := r.unit()
	if err != nil {
		return false, err
	}
	previous, err := os.ReadFile(r.unitPath())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	env, _ := os.ReadFile(r.envFile())
	return string(previous) != unit || string(env) != r.readEnv().file(), nil
}

// writeApp scrive il servizio e le sue variabili, senza avviarlo.
func (r *record) writeApp() error {
	unit, err := r.unit()
	if err != nil {
		return err
	}
	if env := r.readEnv(); len(env) == 0 {
		err = remove(r.envFile())
	} else {
		err = system.WriteAtomic(r.envFile(), []byte(env.file()), 0o600)
	}
	if err := errors.Join(err, system.WriteAtomic(r.unitPath(), []byte(unit), 0o644)); err != nil {
		return err
	}
	return systemctl("daemon-reload")
}

// removeApp ferma questa copia e ne toglie il servizio.
func (r *record) removeApp() error {
	if !exists(r.unitPath()) {
		return nil
	}
	return errors.Join(systemctl("disable", "--now", r.service()), remove(r.unitPath()), remove(r.envFile()), systemctl("daemon-reload"))
}

// launch aggiorna il servizio e riavvia l'app nel modo semplice.
func (r *record) launch() (warning string, err error) {
	if err := errors.Join(r.writeApp(), systemctl("enable", r.service())); err != nil {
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
		if appStates([]string{r.service()})[0] != "active" {
			return "l'app si è fermata subito dopo l'avvio e verrà riprovata. Ultime righe del log:\n" + excerpt(r.service()), nil
		}
		if answers("127.0.0.1" + address) {
			break
		}
		if time.Now().After(deadline) {
			return "l'app è partita ma non risponde ancora: deve ascoltare sulla porta indicata da PORT, su 127.0.0.1. " +
				"Se si sta ancora preparando, controlla il log tra poco", nil
		}
	}
	return r.exposed(), nil
}

// exposed avvisa se l'app si raggiunge senza passare da nginx.
func (r *record) exposed() string {
	address := ":" + strconv.Itoa(*r.ProxyPort)
	if ip := publicIP(); ip != "" && answers(ip+address) {
		return "l'app risponde anche da fuori, sulla porta " + address[1:] + ", senza passare da nginx: " +
			"a meno che il firewall non la chiuda, falla ascoltare solo sull'indirizzo indicato da HOST"
	}
	return ""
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

// appStates restituisce lo stato di ogni servizio, nello stesso ordine.
func appStates(apps []string) []string {
	out := make([]string, len(apps))
	if len(apps) == 0 {
		return out
	}
	args := append([]string{"is-active"}, apps...)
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

// log comprende tutte e due le copie, per non perdere le righe di prima.
func (r *record) log(lines int) string { return journal(lines, r.service(), r.standby().service()) }

// journal sono le ultime righe scritte da uno o più servizi.
func journal(lines int, services ...string) string {
	return readJournal("short-iso", lines, services...)
}

// excerpt sono le ultime righe per un messaggio di errore: senza date.
func excerpt(service string) string { return readJournal("cat", 15, service) }

func readJournal(format string, lines int, services ...string) string {
	args := []string{"--no-pager", "-o", format, "-n", strconv.Itoa(lines)}
	for _, service := range services {
		args = append(args, "-u", service)
	}
	output, err := system.ExecTail(1<<20, "journalctl", args...)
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

// RestartApp serve dopo aver cambiato i file dell'app.
func RestartApp(request *protocol.Request) (any, error) {
	domain := request.Operation.Payload.String("domain")
	mu.Lock()
	r := readRecord(domain)
	err := r.restartable()
	if err != nil || r.Kind != "node" {
		defer mu.Unlock()
		if err != nil {
			return nil, err
		}
		warning, err := r.restartFrankenPHP()
		if err != nil {
			return nil, err
		}
		return result(warning), nil
	}
	mu.Unlock()
	restarts.request(domain)
	warning, err := restarts.wait(domain, panelWait)
	if err != nil {
		return nil, err
	}
	return result(warning), nil
}

func (r *record) restartable() error {
	switch {
	case r == nil:
		return errNotFound
	case r.Kind != "node" && !r.usesFrankenPHP():
		return errors.New("non è un sito Node.js né FrankenPHP")
	case !isEnabled(r.Domain):
		return errors.New("il sito è disabilitato: abilitalo per avviare l'app")
	case r.Kind == "node" && r.appSettings().Stopped:
		return errors.New("l'app è ferma: avviala dalla scheda App")
	}
	return nil
}

func (r *record) restartFrankenPHP() (warning string, err error) {
	warning, err = phpService{r, "frankenphp"}.start(true)
	return strings.TrimSpace(warning + "\n" + r.workerProblem()), err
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

// upgraded riavvia i siti che usano una serie di Node.js, LSPHP o FrankenPHP, o l'Apache dei siti,
// appena aggiornata: altrimenti resterebbero sulla versione vecchia.
func upgraded(app, series string, logLine func(string)) {
	nodes := []string{}
	defer func() { // dopo il blocco, che lo scambio prende per conto suo
		for _, domain := range nodes {
			logLine(domain)
			restarts.request(domain)
			warning, err := restarts.wait(domain, swapWait+appWait)
			if err != nil {
				warning = err.Error()
			}
			if warning != "" {
				logLine("attenzione: " + warning)
			}
		}
	}()
	mu.Lock()
	defer mu.Unlock()
	for _, r := range records() {
		if app == "node" && r.runsApp() && *r.NodeVersion == series {
			nodes = append(nodes, r.Domain)
		}
		if !isEnabled(r.Domain) || !slices.Contains(siteServices, app) || !r.usesService(app) || app != "apache" && *r.PHPVersion != series {
			continue
		}
		logLine(r.Domain)
		warning, err := phpService{r, app}.start(true)
		if err != nil {
			warning = err.Error()
		}
		if warning != "" {
			logLine(warning)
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
