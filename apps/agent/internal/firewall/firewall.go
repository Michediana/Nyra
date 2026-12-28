// Package firewall gestisce UFW, il firewall di Ubuntu e Debian. Le regole
// restano le sue, visibili anche con `ufw status`: Nyra non ne tiene una copia.
//
// La porta del pannello è riservata: la sua regola sta sempre prima delle altre
// e da qui non si tocca. Le modifiche che possono togliere un accesso vanno
// confermate, altrimenti dopo un minuto torna tutto com'era.
package firewall

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"nyra/agent/internal/jobs"
	"nyra/agent/internal/protocol"
	"nyra/agent/internal/system"
)

const (
	confirmWithin = time.Minute
	retryAfter    = 10 * time.Second
)

// saved è il firewall com'era: stato e file di UFW.
type saved struct {
	Active bool              `json:"active"`
	Files  map[string][]byte `json:"files"`
}

// backend è UFW oppure la simulazione.
type backend interface {
	// message dice perché non si può usare; installable se basta installare ufw
	message() (text string, installable bool)
	active() (bool, error)
	defaultDeny() bool
	added() (string, error)
	ufw(args ...string) error
	snapshot() (saved, error)
	restore(saved) error
	listening() []listener
	sshPorts() []int
	installSteps() []jobs.Step

	docker() (installed, ready bool)
	// published sono le porte dei container, ok è false se Docker non risponde
	published() (list []listener, ok bool)
	bridges() (docker, others []string)
	applyDocker(table string) error
	dockerState() (state string, settled bool)
}

// listener è un programma raggiungibile dalla rete.
type listener struct {
	Port     int    `json:"port"`
	Protocol string `json:"protocol"`
	Process  string `json:"process"`
	// Docker: la porta è di un container, e Process è il suo nome
	Docker bool `json:"docker"`
}

// pending è una modifica da confermare. Sta su disco: se l'agent o il server si
// riavviano nel frattempo, si torna indietro lo stesso.
type pending struct {
	What     string    `json:"what"`
	Deadline time.Time `json:"deadline"`
	Before   saved     `json:"before"`
	// Panel: tornando indietro la porta del pannello resta comunque aperta
	Panel []int `json:"panel"`
	// Docker: i container erano protetti
	Docker bool `json:"docker"`
}

var (
	mu      sync.Mutex // una modifica alla volta
	waiting *pending
	timer   *time.Timer
)

var runner = jobs.NewRunner[struct{}]("un'installazione è già in corso")

func pendingFile() string { return filepath.Join(system.Home(), "panel", "firewall-pending.json") }

// ------------------------------------------------------------------ lettura

type ruleInfo struct {
	ID       string `json:"id"`
	Text     string `json:"text"`
	Custom   bool   `json:"custom"`
	Reserved bool   `json:"reserved"`
	Action   string `json:"action"`
	Protocol string `json:"protocol"`
	Ports    string `json:"ports"`
	Source   string `json:"source"`
	Comment  string `json:"comment"`
}

type listenerInfo struct {
	listener
	Reserved bool `json:"reserved"`
	// Reach è chi la raggiunge ora, ReachActive con il firewall acceso
	Reach       string `json:"reach"`
	ReachActive string `json:"reachActive"`
}

type automaticRule struct {
	Port  int    `json:"port"`
	Label string `json:"label"`
}

type pendingInfo struct {
	What        string `json:"what"`
	SecondsLeft int    `json:"secondsLeft"`
}

type dockerInfo struct {
	Installed bool `json:"installed"`
	// Ready: c'è nftables, che serve a proteggere i container
	Ready bool `json:"ready"`
	// Enabled è la scelta fatta dal pannello, vale a firewall acceso
	Enabled bool `json:"enabled"`
}

type status struct {
	Supported   bool            `json:"supported"`
	Message     *string         `json:"message"`
	Installable bool            `json:"installable"`
	Active      bool            `json:"active"`
	DefaultDeny bool            `json:"defaultDeny"`
	PanelPorts  []int           `json:"panelPorts"`
	Rules       []ruleInfo      `json:"rules"`
	Listening   []listenerInfo  `json:"listening"`
	Automatic   []automaticRule `json:"automatic"`
	Docker      dockerInfo      `json:"docker"`
	Pending     *pendingInfo    `json:"pending"`
}

func (r rule) id() string {
	sum := sha256.Sum256([]byte(r.text))
	return hex.EncodeToString(sum[:8])
}

// panelPorts le aggiunge il server, che è l'unico a sapere dove ascolta: dal
// browser non passano.
func panelPorts(request *protocol.Request) (out []int) {
	for _, value := range request.Operation.Payload["panelPorts"].([]any) {
		port, _ := strconv.Atoi(value.(json.Number).String())
		out = append(out, port)
	}
	return out
}

func currentRules(b backend) ([]rule, error) {
	text, err := b.added()
	if err != nil {
		return nil, err
	}
	return parseRules(text), nil
}

func Status(request *protocol.Request) (any, error) {
	mu.Lock()
	defer mu.Unlock()
	b, panel := current(), panelPorts(request)
	out := status{PanelPorts: panel, Rules: []ruleInfo{}, Listening: []listenerInfo{}, Automatic: []automaticRule{}}
	if message, installable := b.message(); message != "" {
		out.Message, out.Installable = &message, installable
		return out, nil
	}
	out.Supported = true
	rules, err := currentRules(b)
	if err != nil {
		return nil, err
	}
	if out.Active, err = b.active(); err != nil {
		return nil, err
	}
	out.DefaultDeny = b.defaultDeny()
	for _, r := range rules {
		out.Rules = append(out.Rules, ruleInfo{r.id(), r.text, r.custom, r.reserved(panel), r.action, r.protocol, r.ports, r.source, r.comment})
	}
	automatic := automaticRules(b, rules, panel)
	future := slices.Clone(rules)
	for _, item := range automatic {
		out.Automatic = append(out.Automatic, item)
		future = append(future, rule{action: "allow", protocol: "tcp", ports: strconv.Itoa(item.Port)})
	}
	out.Docker.Installed, out.Docker.Ready = b.docker()
	out.Docker.Enabled = protectsDocker()
	protected := out.Active && out.Docker.Enabled && out.Docker.Ready
	// per i container le regole non interpretate non valgono
	plain := func(list []rule) []rule {
		return slices.DeleteFunc(slices.Clone(list), func(r rule) bool { return r.custom })
	}
	for _, l := range listeners(b, out.Docker.Installed) {
		info := listenerInfo{listener: l, Reach: "open", ReachActive: reach(future, l.Port, l.Protocol, true)}
		info.Reserved = l.Protocol == "tcp" && slices.Contains(panel, l.Port)
		if l.Docker {
			if out.Docker.Ready {
				info.ReachActive = reach(plain(future), l.Port, l.Protocol, true)
			} else {
				info.ReachActive = "open"
			}
			if protected {
				info.Reach = reach(plain(rules), l.Port, l.Protocol, out.DefaultDeny)
			}
		} else if info.Reserved && !panelReachable(rules, l.Port) {
			info.ReachActive = "open" // all'attivazione la regola del pannello c'è sempre
		}
		if out.Active && !l.Docker {
			info.Reach = reach(rules, l.Port, l.Protocol, out.DefaultDeny)
		}
		out.Listening = append(out.Listening, info)
	}
	if waiting != nil {
		out.Pending = &pendingInfo{waiting.What, max(0, int(time.Until(waiting.Deadline).Seconds()))}
	}
	return out, nil
}

// listeners unisce i programmi del server e le porte dei container.
func listeners(b backend, docker bool) []listener {
	out := b.listening()
	if !docker {
		return out
	}
	published, ok := b.published()
	if !ok {
		return out
	}
	// docker-proxy ascolta per conto dei container, che qui hanno il loro nome
	out = append(slices.DeleteFunc(out, func(l listener) bool { return l.Docker }), published...)
	slices.SortStableFunc(out, func(a, b listener) int { return a.Port - b.Port })
	return out
}

// automaticRules sono le porte aperte insieme all'attivazione. Quelle per cui
// c'è già una regola restano come sono.
func automaticRules(b backend, rules []rule, panel []int) (out []automaticRule) {
	add := func(port int, label string) {
		if !slices.Contains(panel, port) && !mentioned(rules, port) &&
			!slices.ContainsFunc(out, func(a automaticRule) bool { return a.Port == port }) {
			out = append(out, automaticRule{port, label})
		}
	}
	for _, port := range b.sshPorts() {
		add(port, "SSH")
	}
	add(80, "Siti web")
	add(443, "Siti web HTTPS")
	return out
}

// ----------------------------------------------------------------- modifiche

func usable(b backend) error {
	if message, _ := b.message(); message != "" {
		return errors.New(message)
	}
	return nil
}

// protect mette la regola del pannello prima delle altre, e toglie quelle di
// una porta che il pannello non usa più.
func protect(b backend, panel []int) error {
	rules, err := currentRules(b)
	if err != nil {
		return err
	}
	for _, port := range panel {
		if panelReachable(rules, port) {
			continue
		}
		text := "allow " + strconv.Itoa(port) + "/tcp"
		// UFW non sposta una regola che c'è già
		if slices.ContainsFunc(rules, func(r rule) bool { return r.text == text }) {
			if err := remove(b, text); err != nil {
				return err
			}
		}
		if err := b.ufw("prepend", "allow", strconv.Itoa(port)+"/tcp", "comment", panelComment); err != nil {
			return err
		}
	}
	for _, r := range rules {
		if r.comment == panelComment && !r.reserved(panel) {
			if err := remove(b, r.text); err != nil {
				return err
			}
		}
	}
	return nil
}

// Open apre delle porte TCP per un servizio di Nyra, e Close toglie solo ciò che
// ha aperto Open. A firewall spento le regole valgono da quando lo si accende.
// Una regola che chi amministra ha scritto prima per bloccarle resta più forte.
func Open(comment string, ports ...string) error {
	mu.Lock()
	defer mu.Unlock()
	b := current()
	if usable(b) != nil {
		return nil
	}
	if waiting != nil { // annullandola sparirebbero anche queste
		return errors.New("c'è una modifica del firewall da confermare: confermala o annullala prima")
	}
	return openPorts(b, comment, ports)
}

func openPorts(b backend, comment string, ports []string) error {
	rules, err := currentRules(b)
	if err != nil {
		return err
	}
	for _, port := range ports {
		text := "allow " + port + "/tcp"
		if slices.ContainsFunc(rules, func(r rule) bool { return r.text == text }) {
			continue
		}
		if err := b.ufw("allow", port+"/tcp", "comment", comment); err != nil {
			return err
		}
	}
	return syncDocker(b)
}

func Close(comment string) error {
	mu.Lock()
	defer mu.Unlock()
	b := current()
	if usable(b) != nil {
		return nil
	}
	return closePorts(b, comment)
}

func closePorts(b backend, comment string) error {
	rules, err := currentRules(b)
	if err != nil {
		return err
	}
	for _, r := range rules {
		if r.comment == comment {
			if err := remove(b, r.text); err != nil {
				return err
			}
		}
	}
	return syncDocker(b)
}

// Closed dice quali di queste porte TCP il firewall blocca, se è acceso.
func Closed(ports ...string) (out []string) {
	mu.Lock()
	defer mu.Unlock()
	b := current()
	if usable(b) != nil {
		return nil
	}
	if active, err := b.active(); err != nil || !active {
		return nil
	}
	rules, err := currentRules(b)
	if err != nil {
		return nil
	}
	for _, port := range ports {
		span := spans(port)[0]
		if reach(rules, span[0], "tcp", b.defaultDeny()) == "closed" || reach(rules, span[1], "tcp", b.defaultDeny()) == "closed" {
			out = append(out, port)
		}
	}
	return out
}

func remove(b backend, text string) error {
	words, err := splitWords(text)
	if err != nil {
		return err
	}
	if words[0] == "route" {
		return b.ufw(append([]string{"--force", "route", "delete"}, words[1:]...)...)
	}
	return b.ufw(append([]string{"--force", "delete"}, words...)...)
}

// splitWords: UFW mette tra apici i nomi di applicazione con uno spazio.
func splitWords(text string) (out []string, err error) {
	parts := strings.Split(text, "'")
	if len(parts)%2 == 0 {
		return nil, errors.New("regola non riconosciuta: eliminala dal terminale")
	}
	for i, part := range parts {
		if i%2 == 1 {
			out = append(out, part)
		} else {
			out = append(out, strings.Fields(part)...)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("regola vuota")
	}
	return out, nil
}

// change esegue una modifica: se fallisce a metà torna tutto com'era. Con what
// resta in attesa di conferma.
func change(b backend, panel []int, what string, run func() error) error {
	if err := usable(b); err != nil {
		return err
	}
	if waiting != nil {
		return errors.New("c'è una modifica da confermare: confermala o annullala prima di farne un'altra")
	}
	before, err := b.snapshot()
	if err != nil {
		return err
	}
	p := &pending{what, time.Now().Add(confirmWithin), before, panel, protectsDocker()}
	if what != "" { // prima di toccare qualcosa: da qui in poi si torna indietro comunque
		if err := store(p); err != nil {
			return err
		}
	}
	if err := applied(b, panel, run); err != nil {
		undo := errors.Join(b.restore(before), setProtectsDocker(p.Docker), syncDocker(b))
		if undo == nil {
			undo = forget()
		}
		return errors.Join(err, undo)
	}
	if what != "" {
		waitFor(p)
	}
	return nil
}

// applied esegue la modifica e poi, se è riuscita, riallinea pannello e container.
func applied(b backend, panel []int, run func() error) error {
	if err := run(); err != nil {
		return err
	}
	if err := protect(b, panel); err != nil {
		return err
	}
	return syncDocker(b)
}

func Enable(request *protocol.Request) (any, error) {
	mu.Lock()
	defer mu.Unlock()
	b, panel := current(), panelPorts(request)
	return nil, change(b, panel, "accensione del firewall", func() error {
		if active, err := b.active(); err != nil || active {
			return errors.Join(err, errors.New("il firewall è già acceso"))
		}
		rules, err := currentRules(b)
		if err != nil {
			return err
		}
		if err := protect(b, panel); err != nil {
			return err
		}
		for _, item := range automaticRules(b, rules, panel) {
			if err := b.ufw("allow", strconv.Itoa(item.Port)+"/tcp", "comment", item.Label); err != nil {
				return err
			}
		}
		if err := b.ufw("default", "deny", "incoming"); err != nil {
			return err
		}
		if err := setProtectsDocker(true); err != nil {
			return err
		}
		return b.ufw("--force", "enable")
	})
}

func Disable(request *protocol.Request) (any, error) {
	mu.Lock()
	defer mu.Unlock()
	b := current()
	return nil, change(b, panelPorts(request), "", func() error { return b.ufw("disable") })
}

// ProtectDocker applica le regole anche alle porte pubblicate dai container.
func ProtectDocker(request *protocol.Request) (any, error) {
	mu.Lock()
	defer mu.Unlock()
	b, enabled := current(), request.Operation.Payload.Bool("enabled", false)
	installed, ready := b.docker()
	if !installed {
		return nil, errors.New("Docker non è installato")
	}
	if enabled && !ready {
		return nil, errors.New("per proteggere i container serve nftables: installalo prima")
	}
	active, err := b.active()
	if err != nil {
		return nil, err
	}
	what := ""
	if active && enabled {
		what = "firewall anche per i container Docker"
	}
	return nil, change(b, panelPorts(request), what, func() error { return setProtectsDocker(enabled) })
}

func AddRule(request *protocol.Request) (any, error) {
	mu.Lock()
	defer mu.Unlock()
	b, panel, payload := current(), panelPorts(request), request.Operation.Payload
	if err := usable(b); err != nil {
		return nil, err
	}
	optional := func(name string) string {
		if value := payload.OptionalString(name); value != nil {
			return *value
		}
		return ""
	}
	rules, err := currentRules(b)
	if err != nil {
		return nil, err
	}
	r, err := newRule(payload.String("action"), payload.String("protocol"), optional("ports"), optional("source"), optional("comment"), panel, rules)
	if err != nil {
		return nil, err
	}
	active, err := b.active()
	if err != nil {
		return nil, err
	}
	what := ""
	if active && !r.permits() {
		what = "nuova regola «" + r.text + "»"
	}
	return nil, change(b, panel, what, func() error {
		args := strings.Fields(r.text)
		if r.source != "" { // più precisa delle altre: deve venire prima
			args = append([]string{"prepend"}, args...)
		}
		if r.comment != "" {
			args = append(args, "comment", r.comment)
		}
		return b.ufw(args...)
	})
}

func RemoveRule(request *protocol.Request) (any, error) {
	mu.Lock()
	defer mu.Unlock()
	b, panel := current(), panelPorts(request)
	if err := usable(b); err != nil {
		return nil, err
	}
	rules, err := currentRules(b)
	if err != nil {
		return nil, err
	}
	index := slices.IndexFunc(rules, func(r rule) bool { return r.id() == request.Operation.Payload.String("id") })
	if index < 0 {
		return nil, errors.New("la regola non c'è più: aggiorna la pagina")
	}
	r := rules[index]
	if r.reserved(panel) {
		return nil, fmt.Errorf("la porta %s è riservata a Nyra: senza questa regola non entreresti più nel pannello", r.ports)
	}
	active, err := b.active()
	if err != nil {
		return nil, err
	}
	what := ""
	if active && (r.custom || r.permits()) {
		what = "eliminazione della regola «" + r.text + "»"
	}
	return nil, change(b, panel, what, func() error { return remove(b, r.text) })
}

// Protect la chiede il server quando parte: se la sua porta è cambiata, a
// firewall acceso nessuno lo raggiungerebbe più.
func Protect(request *protocol.Request) (any, error) {
	mu.Lock()
	defer mu.Unlock()
	b := current()
	if message, _ := b.message(); message != "" {
		return nil, nil // niente firewall, niente da proteggere
	}
	panel := panelPorts(request)
	if waiting != nil {
		waiting.Panel = panel
		if err := store(waiting); err != nil {
			return nil, err
		}
	}
	return nil, errors.Join(protect(b, panel), syncDocker(b))
}

// ------------------------------------------------------------------ conferma

func store(p *pending) error {
	content, err := json.Marshal(p)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(pendingFile()), 0o755); err != nil {
		return err
	}
	return system.WriteAtomic(pendingFile(), content, 0o600)
}

func forget() error {
	if err := os.Remove(pendingFile()); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func waitFor(p *pending) {
	waiting = p
	timer = time.AfterFunc(time.Until(p.Deadline), func() { expire(p) })
}

func expire(p *pending) {
	mu.Lock()
	defer mu.Unlock()
	if waiting != p { // confermata nel frattempo
		return
	}
	log.Printf("firewall: %s not confirmed, rolling back", p.What)
	if err := rollback(); err != nil {
		log.Printf("firewall: cannot roll back, trying again: %v", err)
		timer = time.AfterFunc(retryAfter, func() { expire(p) })
	}
}

func rollback() error {
	b := current()
	if err := errors.Join(b.restore(waiting.Before), protect(b, waiting.Panel), setProtectsDocker(waiting.Docker), syncDocker(b)); err != nil {
		return err
	}
	timer.Stop()
	waiting = nil
	return forget()
}

var errNothingPending = errors.New("non c'è niente da confermare: la modifica è già stata confermata o annullata")

func Confirm(*protocol.Request) (any, error) {
	mu.Lock()
	defer mu.Unlock()
	if waiting == nil {
		return nil, errNothingPending
	}
	if err := forget(); err != nil {
		return nil, err
	}
	timer.Stop()
	waiting = nil
	return nil, nil
}

func Cancel(*protocol.Request) (any, error) {
	mu.Lock()
	defer mu.Unlock()
	if waiting == nil {
		return nil, errNothingPending
	}
	return nil, rollback()
}

// Resume riprende una modifica rimasta senza conferma quando l'agent si è fermato.
func Resume() {
	mu.Lock()
	defer mu.Unlock()
	content, err := os.ReadFile(pendingFile())
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	p := &pending{}
	if err == nil {
		err = json.Unmarshal(content, p)
	}
	if err != nil {
		log.Printf("firewall: %s: %v", pendingFile(), err)
		return
	}
	waitFor(p)
}

// --------------------------------------------------------------- installazione

func Install(*protocol.Request) (any, error) {
	b := current()
	message, installable := b.message()
	docker, ready := b.docker()
	if message == "" && (!docker || ready) {
		return nil, errors.New("non manca niente da installare")
	}
	if message != "" && !installable {
		return nil, errors.New(message)
	}
	return runner.Start(struct{}{}, b.installSteps(), nil)
}

func Job(request *protocol.Request) (any, error) {
	status, _, err := runner.Get(request.Operation.Payload.String("jobId"))
	return status, err
}
