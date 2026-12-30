package sites

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	"nyra/agent/internal/stack"
	"nyra/agent/internal/system"
)

// Riavvio di un'app Node.js senza interruzioni. Un sito ha due servizi e due
// porte, usati a turno: la copia nuova parte accanto a quella accesa, e nginx
// passa a lei solo quando risponde. Se non ci riesce il sito resta sulla vecchia.

const (
	// quanto si aspetta la copia nuova: il comando può essere "npm install && npm start"
	swapWait = 5 * time.Minute
	// quanto aspetta il pannello, che si arrende dopo 30 secondi
	panelWait = 20 * time.Second
	// quanto hanno per finire le richieste e i WebSocket rimasti sulla vecchia
	drainWait = 15 * time.Second
)

// standby è lo stesso sito visto dall'altra copia.
func (r *record) standby() *record {
	next, app := *r, r.appSettings()
	next.ProxyPort, app.SparePort = app.SparePort, r.ProxyPort
	app.Slot = 1 - app.Slot
	next.App = &app
	return &next
}

// canSwap: c'è una copia che risponde, quindi vale la pena non spegnerla.
func (r *record) canSwap() bool {
	return !r.appSettings().Simple && exists(r.unitPath()) && appStates([]string{r.service()})[0] == "active" &&
		r.ProxyPort != nil && answers(r.address())
}

func (r *record) address() string { return "127.0.0.1:" + strconv.Itoa(*r.ProxyPort) }

type lastRestart struct {
	At      string  `json:"at"`
	Error   *string `json:"error"`
	Warning *string `json:"warning"`
}

// restart è il lavoro in corso su un sito, e l'esito dell'ultimo.
type restart struct {
	done    chan struct{} // nil se non ce n'è uno in corso
	again   bool
	drained chan struct{} // chiuso quando la copia vecchia è spenta
	last    *lastRestart
	refused string // le impostazioni con cui la copia nuova non è partita
}

type restartList struct {
	sync.Mutex
	sites map[string]*restart
}

var restarts = restartList{sites: map[string]*restart{}}

func (l *restartList) of(domain string) *restart {
	if l.sites[domain] == nil {
		l.sites[domain] = &restart{}
	}
	return l.sites[domain]
}

// request avvia un riavvio; se ce n'è già uno in corso ne segue un altro, perché
// file e impostazioni possono essere cambiati a metà.
func (l *restartList) request(domain string) {
	l.Lock()
	defer l.Unlock()
	s := l.of(domain)
	if s.done != nil {
		s.again = true
		return
	}
	s.done = make(chan struct{})
	go l.run(domain, s)
}

func (l *restartList) run(domain string, s *restart) {
	for {
		warning, err := l.once(domain, s)
		l.Lock()
		if s.again {
			s.again = false
			l.Unlock()
			continue
		}
		s.last = &lastRestart{At: time.Now().UTC().Format("2006-01-02T15:04:05Z")}
		if err != nil {
			message := err.Error()
			s.last.Error = &message
		} else if warning != "" {
			s.last.Warning = &warning
		}
		close(s.done)
		s.done = nil
		l.Unlock()
		return
	}
}

func (l *restartList) once(domain string, s *restart) (warning string, err error) {
	// un panic qui, fuori dalla richiesta, fermerebbe tutto l'agent
	defer func() {
		if p := recover(); p != nil {
			log.Printf("panic while restarting %s: %v\n%s", domain, p, debug.Stack())
			err = errors.New("internal agent error")
		}
	}()
	if s.drained != nil { // serve il posto della copia vecchia
		<-s.drained
	}
	return s.swap(domain)
}

// wait aspetta la fine del riavvio in corso, se c'è, e ne dà l'esito.
func (l *restartList) wait(domain string, limit time.Duration) (warning string, err error) {
	l.Lock()
	s := l.of(domain)
	done := s.done
	l.Unlock()
	if done != nil {
		select {
		case <-done:
		case <-time.After(limit):
			return "la copia nuova dell'app si sta ancora preparando: il sito risponde con quella di prima, l'esito compare nella scheda App", nil
		}
	}
	l.Lock()
	defer l.Unlock()
	switch {
	case s.last == nil:
		return "", nil
	case s.last.Error != nil:
		return "", errors.New(*s.last.Error)
	case s.last.Warning != nil:
		return *s.last.Warning, nil
	}
	return "", nil
}

// report aspetta la fine e scrive l'esito in un log.
func (l *restartList) report(domain string, logLine func(string)) {
	warning, err := l.wait(domain, swapWait+appWait)
	switch {
	case err != nil:
		logLine("attenzione: " + err.Error())
	case warning != "":
		logLine("attenzione: " + warning)
	default:
		logLine("l'app risponde")
	}
}

func (l *restartList) status(domain string) (running bool, last *lastRestart) {
	l.Lock()
	defer l.Unlock()
	s := l.of(domain)
	return s.done != nil, s.last
}

// refused è il motivo per cui queste stesse impostazioni non sono partite:
// riprovarle a ogni salvataggio di un altro sito sarebbe inutile.
func (l *restartList) refused(r *record) string {
	wanted := r.fingerprint()
	l.Lock()
	defer l.Unlock()
	if s := l.of(r.Domain); s.refused != "" && s.refused == wanted && s.last != nil && s.last.Error != nil {
		return *s.last.Error
	}
	return ""
}

// forget toglie l'esito di un sito eliminato.
func (l *restartList) forget(domain string) {
	l.Lock()
	defer l.Unlock()
	if s := l.of(domain); s.done == nil {
		s.last, s.refused = nil, ""
	}
}

// busy: le due copie possono essere accese insieme.
func (l *restartList) busy(domain string) bool {
	l.Lock()
	defer l.Unlock()
	s := l.of(domain)
	if s.done != nil {
		return true
	}
	if s.drained == nil {
		return false
	}
	select {
	case <-s.drained:
		return false
	default:
		return true
	}
}

// withRestart aggiunge l'esito del riavvio che una modifica ha causato.
func (m mutateResult) withRestart(domain string) mutateResult {
	if running, _ := restarts.status(domain); !running {
		return m
	}
	warning, err := restarts.wait(domain, panelWait)
	if err != nil {
		warning = err.Error()
	}
	if m.Warning != nil {
		warning = strings.TrimSpace(*m.Warning + "\n" + warning)
	}
	return result(warning)
}

// fingerprint sono le impostazioni della copia di turno, porta compresa.
func (r *record) fingerprint() string {
	unit, err := r.unit()
	if err != nil {
		return ""
	}
	return unit + "\x00" + r.readEnv().file()
}

func (s *restart) swap(domain string) (warning string, err error) {
	next, fingerprint, warning, err := s.prepare(domain)
	if next == nil {
		return warning, err
	}
	if err := next.awaitApp(s.outdated(domain)); err != nil {
		mu.Lock()
		defer mu.Unlock()
		if errors.Is(err, errOutdated) {
			return "", next.removeApp()
		}
		restarts.Lock()
		s.refused = fingerprint
		restarts.Unlock()
		return "", errors.Join(fmt.Errorf("la copia nuova dell'app non è partita, il sito continua con quella di prima: %w", err), next.removeApp())
	}
	mu.Lock()
	defer mu.Unlock()
	r := readRecord(domain)
	if r == nil || !r.runsApp() {
		return "", next.removeApp() // nel frattempo è stato spento
	}
	if changed := r.standby(); changed.ProxyPort == nil || changed.service() != next.service() || changed.fingerprint() != next.fingerprint() {
		restarts.Lock()
		s.again = true
		restarts.Unlock()
		return "", next.removeApp()
	}
	next = r.standby()
	if err := next.save(); err != nil {
		return "", errors.Join(err, r.save(), next.removeApp())
	}
	nginx := currentFrontend()
	if stderr, err := nginx.run("-t"); err != nil {
		return "", errors.Join(fmt.Errorf("la configurazione non supera nginx -t:\n%s", detail(stderr, err)), r.save(), next.removeApp())
	}
	warnings := []string{}
	if stderr, err := nginx.run("-s", "reload"); err != nil {
		warnings = append(warnings, "nginx non ha riletto la configurazione (è in esecuzione?): "+detail(stderr, err))
	}
	// da qui a un riavvio del server parte la copia nuova
	if err := errors.Join(systemctl("enable", next.service()), systemctl("disable", r.service())); err != nil {
		warnings = append(warnings, err.Error())
	}
	if exposed := next.exposed(); exposed != "" {
		warnings = append(warnings, exposed)
	}
	drained := make(chan struct{})
	restarts.Lock()
	s.drained = drained
	restarts.Unlock()
	go r.drain(drained)
	return strings.Join(warnings, "\n"), nil
}

var errOutdated = errors.New("outdated")

// outdated: aspettare la copia nuova è inutile, perché intanto le impostazioni
// sono cambiate o il sito è stato spento.
func (s *restart) outdated(domain string) func() bool {
	return func() bool {
		restarts.Lock()
		again := s.again
		restarts.Unlock()
		if again {
			return true
		}
		r := readRecord(domain)
		return r == nil || !r.runsApp()
	}
}

// prepare avvia la copia nuova; next è nil se il riavvio è già finito, nel modo
// semplice o con un errore.
func (s *restart) prepare(domain string) (next *record, fingerprint, warning string, err error) {
	mu.Lock()
	defer mu.Unlock()
	r := readRecord(domain)
	if err := r.restartable(); err != nil {
		return nil, "", "", err
	}
	if !r.canSwap() {
		warning, err := r.launch()
		return nil, "", warning, err
	}
	if used := stack.MemoryUse(r.service())[r.service()]; system.ReadMemory().Available < used+used/4+64<<20 {
		warning, err := r.launch()
		return nil, "", strings.TrimSpace("la RAM libera non basta per due copie: l'app è stata riavviata con una breve interruzione\n" + warning), err
	}
	if spare := r.appSettings().SparePort; spare == nil || !portFree(*spare) {
		port, err := freePort()
		if err != nil {
			return nil, "", "", err
		}
		app := r.appSettings()
		app.SparePort = port
		r.App = &app
		if err := r.saveSettings(); err != nil {
			return nil, "", "", err
		}
	}
	next = r.standby()
	if err := errors.Join(next.writeApp(), systemctl("restart", next.service())); err != nil {
		return nil, "", "", errors.Join(err, next.removeApp())
	}
	return next, r.fingerprint(), "", nil
}

// awaitApp aspetta che la copia nuova sia pronta a ricevere i visitatori.
func (r *record) awaitApp(outdated func() bool) error {
	for deadline := time.Now().Add(swapWait); ; time.Sleep(200 * time.Millisecond) {
		if outdated() {
			return errOutdated
		}
		if appStates([]string{r.service()})[0] != "active" {
			lines := excerpt(r.service())
			hint := "si è fermata subito dopo l'avvio."
			if strings.Contains(lines, "EADDRINUSE") {
				hint = "la sua porta è già occupata. L'app deve usare quella indicata da PORT, che a ogni riavvio cambia: " +
					"se non può, scegli il riavvio semplice nella scheda App."
			}
			return errors.New(hint + " Ultime righe del log:\n" + lines)
		}
		if answers(r.address()) {
			break
		}
		if time.Now().After(deadline) {
			return errors.New("in 5 minuti non ha risposto sulla porta indicata da PORT, su 127.0.0.1. Ultime righe del log:\n" + excerpt(r.service()))
		}
	}
	// la prima richiesta è spesso la più lenta: meglio che non la faccia un
	// visitatore. E se qui dà errore, e la copia accesa no, non è pronta
	status := r.probe()
	if status >= 500 {
		if live := r.standby().probe(); live != 0 && live < 500 {
			return fmt.Errorf("risponde con l'errore %d. Ultime righe del log:\n%s", status, excerpt(r.service()))
		}
	}
	return nil
}

// probe chiede la pagina principale; 0 se non c'è risposta.
func (r *record) probe() int {
	request, err := http.NewRequest("GET", "http://"+r.address()+"/", nil)
	if err != nil {
		return 0
	}
	request.Host, request.Close = r.Domain, true
	request.Header.Set("User-Agent", "Nyra")
	if r.certificateReady() {
		request.Header.Set("X-Forwarded-Proto", "https")
	}
	client := http.Client{Timeout: 10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(request)
	if err != nil {
		return 0
	}
	response.Body.Close()
	return response.StatusCode
}

// drain spegne la copia vecchia quando ha finito.
func (r *record) drain(done chan struct{}) {
	defer close(done)
	time.Sleep(2 * time.Second) // nginx cambia i suoi processi poco alla volta
	for deadline := time.Now().Add(drainWait); connections(*r.ProxyPort) > 0 && time.Now().Before(deadline); {
		time.Sleep(300 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if now := readRecord(r.Domain); now != nil && now.service() == r.service() {
		return // il sito è stato eliminato e ricreato: questo servizio è di quello nuovo
	}
	if err := r.removeApp(); err != nil {
		log.Printf("old copy of %s: %v", r.Domain, err)
	}
}

// connections conta quelle aperte verso una porta di questo server.
func connections(port int) (count int) {
	suffix := fmt.Sprintf(":%04X", port)
	for _, path := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		content, _ := os.ReadFile(path)
		for line := range strings.Lines(string(content)) {
			fields := strings.Fields(line)
			if len(fields) > 3 && strings.HasSuffix(fields[1], suffix) && fields[3] == "01" { // ESTABLISHED
				count++
			}
		}
	}
	return count
}

// cleanApps toglie, all'avvio, la copia rimasta da uno scambio interrotto.
func cleanApps() {
	mu.Lock()
	defer mu.Unlock()
	if stack.Simulated() || !currentFrontend().managed {
		return
	}
	for _, r := range records() {
		if r.User == "" || !exists(r.standby().unitPath()) || restarts.busy(r.Domain) {
			continue
		}
		err := r.standby().removeApp()
		if r.runsApp() && exists(r.unitPath()) {
			err = errors.Join(err, systemctl("enable", r.service()))
		}
		if err != nil {
			log.Printf("old copy of %s: %v", r.Domain, err)
		}
	}
}
