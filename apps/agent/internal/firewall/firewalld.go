package firewall

import (
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"nyra/agent/internal/jobs"
	"nyra/agent/internal/packages"
	"nyra/agent/internal/system"
)

// firewalld è il firewall di RHEL e delle sue copie. Nyra usa la zona
// predefinita, quella delle schede di rete senza una scelta diversa, e la legge
// dai suoi file: sono ciò che vale anche dopo un riavvio. Ogni modifica vale
// subito e resta.
//
// firewalld non ha un ordine come UFW ma delle priorità, e a parità di priorità i
// blocchi vincono. La regola del pannello ha la più alta; quelle con un indirizzo
// vengono prima delle altre, e tra loro prima l'ultima aggiunta.
type firewalld struct{ linux }

const (
	firewalldConf    = "/etc/firewalld/firewalld.conf"
	panelPriority    = -32000
	sourcePriority   = -100
	firewalldService = "firewalld.service"
)

func zoneFile(zone string) string { return "/etc/firewalld/zones/" + zone + ".xml" }
func commentsFile() string {
	return filepath.Join(system.Home(), "panel", "firewall-comments.json")
}

func (firewalld) engine() string { return "firewalld" }

func (firewalld) message() (string, bool) {
	for _, other := range []string{"ufw", "nftables", "iptables", "ip6tables"} {
		if stdout, _, _ := system.Exec(nil, "systemctl", "is-active", other); strings.TrimSpace(stdout) == "active" {
			return "su questo server è già acceso un altro firewall, " + other + ": due insieme si ostacolano", false
		}
	}
	if !packages.Has("firewall-cmd") {
		return "firewalld, il firewall di RHEL e delle sue copie, non è installato", true
	}
	return "", false
}

// installSteps: il pacchetto lo accende al primo riavvio, con le sole porte che
// conosce lui. Deve deciderlo chi amministra il server, dal pannello.
func (firewalld) installSteps() []jobs.Step {
	// Docker crea le sue regole attraverso firewalld, che per lui usa iptables: se manca, non parte
	steps := packages.InstallSteps(nil, []string{"firewalld", "nftables", "iptables-nft"})
	if packages.Has("firewall-cmd") {
		return steps
	}
	return append(steps, jobs.Step{Label: "systemctl disable firewalld", Binary: "systemctl", Args: []string{"disable", "--now", firewalldService}})
}

func (firewalld) active() (bool, error) {
	stdout, _, _ := system.Exec(nil, "systemctl", "is-active", firewalldService)
	return strings.TrimSpace(stdout) == "active", nil
}

var defaultZone = regexp.MustCompile(`(?m)^DefaultZone=([A-Za-z0-9_/-]+)\s*$`)

func currentZone() string {
	content, _ := os.ReadFile(firewalldConf)
	if match := defaultZone.FindSubmatch(content); match != nil {
		return string(match[1])
	}
	return "public"
}

// firewalldXML legge un file di firewalld: quelli modificati stanno in /etc.
func firewalldXML(kind, name string) ([]byte, error) {
	content, err := os.ReadFile("/etc/firewalld/" + kind + "/" + name + ".xml")
	if errors.Is(err, fs.ErrNotExist) {
		return os.ReadFile("/usr/lib/firewalld/" + kind + "/" + name + ".xml")
	}
	return content, err
}

// node è un elemento qualsiasi dei file di firewalld.
type node struct {
	XMLName  xml.Name
	Attrs    []xml.Attr `xml:",any,attr"`
	Children []node     `xml:",any"`
}

func (n node) attr(name string) string {
	for _, item := range n.Attrs {
		if item.Name.Local == name {
			return item.Value
		}
	}
	return ""
}

// rich scrive l'elemento come lo vogliono i comandi di firewalld.
func (n node) rich() string {
	out := []string{n.XMLName.Local}
	if strings.EqualFold(n.attr("invert"), "true") {
		out = append(out, "NOT")
	}
	for _, item := range n.Attrs {
		if item.Name.Local != "invert" {
			out = append(out, fmt.Sprintf("%s=%q", item.Name.Local, item.Value))
		}
	}
	for _, child := range n.Children {
		out = append(out, child.rich())
	}
	return strings.Join(out, " ")
}

func (firewalld) defaultDeny() bool {
	content, err := firewalldXML("zones", currentZone())
	var zone node
	return err != nil || xml.Unmarshal(content, &zone) != nil || zone.attr("target") != "ACCEPT"
}

func (f firewalld) rules() ([]rule, error) {
	name := currentZone()
	content, err := firewalldXML("zones", name)
	if err != nil {
		return nil, fmt.Errorf("firewalld: zona %s: %w", name, err)
	}
	comments, err := readComments()
	if err != nil {
		return nil, err
	}
	rules, err := parseZone(content, comments, func(service string) ([]byte, error) { return firewalldXML("services", service) })
	if err != nil {
		return nil, err
	}
	for _, text := range f.elsewhere(name) {
		rules = append(rules, rule{text: text, custom: true})
	}
	return rules, nil
}

var zoneJump = regexp.MustCompile(`(iifname|ip6? saddr) (\S+|\{[^}]*\}) goto filter_IN_(\S+)`)

// elsewhere elenca ciò che decide fuori dalla zona predefinita: il pannello lo
// mostra ma non lo interpreta.
func (firewalld) elsewhere(zone string) (out []string) {
	policies, _ := filepath.Glob("/etc/firewalld/policies/*.xml")
	for _, path := range policies {
		if name := strings.TrimSuffix(filepath.Base(path), ".xml"); !strings.HasPrefix(name, "docker") {
			out = append(out, "policy "+name)
		}
	}
	if content, _ := os.ReadFile("/etc/firewalld/direct.xml"); strings.Contains(string(content), "<rule") || strings.Contains(string(content), "<passthrough") {
		out = append(out, "regole in direct.xml")
	}
	for _, chain := range []string{"filter_INPUT_ZONES", "filter_INPUT_ZONES_SOURCE"} {
		stdout, _, _ := system.Exec(nil, "nft", "list", "chain", "inet", "firewalld", chain)
		out = append(out, otherZones(stdout, zone)...)
	}
	return out
}

// otherZones: le reti dei container non riguardano chi arriva da fuori.
func otherZones(chain, zone string) (out []string) {
	for _, match := range zoneJump.FindAllStringSubmatch(chain, -1) {
		if name := match[3]; name != zone && !slices.Contains([]string{"docker", "libvirt", "libvirt-routed", "podman", "nm-shared"}, name) &&
			strings.Trim(match[2], `"`) != "lo" {
			if text := "zona " + name + " per " + strings.ReplaceAll(match[2], `"`, ""); !slices.Contains(out, text) {
				out = append(out, text)
			}
		}
	}
	return out
}

// parseZone legge le regole di una zona nell'ordine in cui valgono.
func parseZone(content []byte, comments map[string]string, service func(name string) ([]byte, error)) ([]rule, error) {
	var zone node
	if err := xml.Unmarshal(content, &zone); err != nil {
		return nil, fmt.Errorf("firewalld: %w", err)
	}
	type ranked struct {
		rule
		rank int
	}
	list := []ranked{}
	add := func(rank int, native string, r rule) {
		r.native = native
		if !r.custom {
			r.text = r.spec()
		}
		if comment := comments[r.text]; comment != "" {
			r.comment = comment
		}
		list = append(list, ranked{r, rank})
	}
	// tra le regole con priorità 0 firewalld guarda prima i blocchi
	const denied, allowed, last = 0, 1, 2
	for _, item := range zone.Children {
		switch item.XMLName.Local {
		case "short", "description", "interface", "source", "forward", "masquerade", "icmp-block", "icmp-block-inversion", "ingress-priority":
		case "port":
			add(allowed, "--remove-port="+item.attr("port")+"/"+item.attr("protocol"),
				rule{action: "allow", protocol: item.attr("protocol"), ports: strings.ReplaceAll(item.attr("port"), "-", ":")})
		case "service":
			name := item.attr("name")
			known := []rule(nil)
			if definition, err := service(name); err == nil {
				known = serviceRules(definition)
			}
			if known == nil {
				add(allowed, "--remove-service="+name, rule{text: "service " + name, custom: true, aside: name == "dhcpv6-client"})
			}
			for _, r := range known {
				r.comment = "servizio " + name
				add(allowed, "--remove-service="+name, r)
			}
		case "rule":
			priority, _ := strconv.Atoi(item.attr("priority"))
			text := item.rich()
			r, ok := interpretRich(item)
			if !ok {
				r = rule{text: text, custom: true}
			}
			switch rank := priority; {
			case priority > 0:
				add(last+rank, "--remove-rich-rule="+text, r)
			case priority == 0 && ok && r.permits(), priority == 0 && strings.Contains(text, " accept"):
				add(allowed, "--remove-rich-rule="+text, r)
			case priority == 0:
				add(denied, "--remove-rich-rule="+text, r)
			default:
				add(rank, "--remove-rich-rule="+text, r)
			}
		default:
			add(allowed, "", rule{text: item.rich(), custom: true})
		}
	}
	slices.SortStableFunc(list, func(a, b ranked) int { return a.rank - b.rank })
	out := []rule{}
	for _, item := range list {
		// la stessa porta può essere aperta in più modi: è una regola sola
		if at := slices.IndexFunc(out, func(r rule) bool { return r.text == item.text }); at >= 0 {
			out[at].native += "\n" + item.native
		} else {
			out = append(out, item.rule)
		}
	}
	return out, nil
}

// serviceRules sono le porte di un servizio di firewalld, nil se non bastano a
// descriverlo.
func serviceRules(definition []byte) (out []rule) {
	var service node
	if xml.Unmarshal(definition, &service) != nil {
		return nil
	}
	ports := map[string][]string{}
	for _, item := range service.Children {
		switch protocol := item.attr("protocol"); item.XMLName.Local {
		case "short", "description", "helper", "module":
		case "port":
			if item.attr("port") == "" || protocol != "tcp" && protocol != "udp" {
				return nil
			}
			ports[protocol] = append(ports[protocol], strings.ReplaceAll(item.attr("port"), "-", ":"))
		default: // vale solo per alcuni indirizzi, o comprende altri servizi
			return nil
		}
	}
	for _, protocol := range []string{"tcp", "udp"} {
		if ports[protocol] != nil {
			out = append(out, rule{action: "allow", protocol: protocol, ports: strings.Join(ports[protocol], ",")})
		}
	}
	return out
}

var richActions = map[string]string{"accept": "allow", "drop": "deny", "reject": "reject"}

// interpretRich capisce le regole come quelle che scrive Nyra.
func interpretRich(item node) (r rule, ok bool) {
	r.protocol = "any"
	for _, attribute := range item.Attrs {
		if attribute.Name.Local != "family" && attribute.Name.Local != "priority" {
			return r, false
		}
	}
	for _, child := range item.Children {
		plain := func(names ...string) bool {
			return len(child.Children) == 0 && len(child.Attrs) == len(names) &&
				!slices.ContainsFunc(names, func(name string) bool { return child.attr(name) == "" })
		}
		switch kind := child.XMLName.Local; {
		case kind == "source" && plain("address"):
			r.source = child.attr("address")
		case kind == "port" && plain("port", "protocol"):
			r.ports, r.protocol = strings.ReplaceAll(child.attr("port"), "-", ":"), child.attr("protocol")
		case kind == "protocol" && plain("value"):
			r.protocol = child.attr("value")
		case richActions[kind] != "" && plain():
			r.action = richActions[kind]
		default:
			return r, false
		}
	}
	// "family" senza un indirizzo vale solo per IPv4 o IPv6
	return r, r.action != "" && (r.ports != "" || r.source != "") && (r.source != "" || item.attr("family") == "") &&
		slices.Contains([]string{"tcp", "udp", "any"}, r.protocol)
}

// variants: dove firewalld vuole un protocollo, "tutti e due" sono due regole.
func (r rule) variants() []rule {
	if r.protocol != "any" || r.ports == "" {
		return []rule{r}
	}
	out := []rule{}
	for _, protocol := range []string{"tcp", "udp"} {
		one := r
		one.protocol = protocol
		one.text = one.spec()
		out = append(out, one)
	}
	return out
}

// firewalldOption è la regola come opzione di firewall-cmd, senza "--add-".
func (r rule) firewalldOption(priority int) string {
	ports := strings.ReplaceAll(r.ports, ":", "-")
	if priority == 0 && r.source == "" && r.action == "allow" {
		return "port=" + ports + "/" + r.protocol
	}
	out := "rich-rule=rule"
	if priority != 0 {
		out += fmt.Sprintf(` priority="%d"`, priority)
	}
	if r.source != "" {
		family, address := "ipv4", r.source
		address, _, _ = strings.Cut(address, "/")
		if parsed, err := netip.ParseAddr(address); err == nil && parsed.Is6() {
			family = "ipv6"
		}
		out += fmt.Sprintf(` family="%s" source address="%s"`, family, r.source)
	}
	switch {
	case r.ports != "":
		out += fmt.Sprintf(` port port="%s" protocol="%s"`, ports, r.protocol)
	case r.protocol != "any":
		out += fmt.Sprintf(` protocol value="%s"`, r.protocol)
	}
	return out + " " + map[string]string{"allow": "accept", "deny": "drop", "reject": "reject"}[r.action]
}

var richPriority = regexp.MustCompile(`^--remove-rich-rule=rule (?:family="\w+" )?priority="(-\d+)"`)

// nextPriority viene prima di tutte le regole con un indirizzo già presenti.
func nextPriority(rules []rule) int {
	next := sourcePriority
	for _, r := range rules {
		for native := range strings.Lines(r.native) {
			if match := richPriority.FindStringSubmatch(native); match != nil {
				if priority, _ := strconv.Atoi(match[1]); priority > panelPriority && priority <= next {
					next = priority - 1
				}
			}
		}
	}
	return max(next, panelPriority+1)
}

func (f firewalld) add(r rule, first bool) error {
	if r.action == "limit" {
		return errors.New("firewalld non sa limitare i tentativi di ogni indirizzo: scegli «consenti»")
	}
	priority := 0
	if r.source != "" {
		rules, err := f.rules()
		if err != nil {
			return err
		}
		priority = nextPriority(rules)
	} else if first {
		priority = panelPriority
	}
	options := []string{}
	comments, err := readComments()
	if err != nil {
		return err
	}
	for _, one := range r.variants() {
		options = append(options, "--add-"+one.firewalldOption(priority))
		delete(comments, one.text)
		if r.comment != "" {
			comments[one.text] = r.comment
		}
	}
	if err := f.change(options...); err != nil {
		return err
	}
	return writeComments(comments)
}

func (f firewalld) remove(r rule) error {
	if r.native == "" {
		return errors.New("questa regola non si può togliere da qui: usa firewall-cmd")
	}
	if err := f.change(strings.Split(r.native, "\n")...); err != nil {
		return err
	}
	comments, err := readComments()
	if err != nil || comments[r.text] == "" {
		return err
	}
	delete(comments, r.text)
	return writeComments(comments)
}

// change esegue le modifiche alla zona, nei file e, se è acceso, anche subito. Non
// ricarica: toglierebbe ciò che altri programmi, come fail2ban, hanno aggiunto.
func (f firewalld) change(options ...string) error {
	options = append([]string{"--zone=" + currentZone()}, options...)
	if active, err := f.active(); err != nil || !active {
		return errors.Join(err, firewallCommand("firewall-offline-cmd", options...))
	}
	if err := firewallCommand("firewall-cmd", append([]string{"--permanent"}, options...)...); err != nil {
		return err
	}
	return firewallCommand("firewall-cmd", options...)
}

func firewallCommand(binary string, args ...string) error {
	stdout, stderr, err := system.Exec(nil, binary, args...)
	if err == nil {
		return nil
	}
	text := strings.TrimSpace(stderr + "\n" + stdout)
	return errors.New("firewalld: " + strings.TrimPrefix(text, "Error: "))
}

func (f firewalld) enable() error {
	if !f.defaultDeny() {
		// il valore "default" blocca ciò che nessuna regola consente
		if err := firewallCommand("firewall-offline-cmd", "--zone="+currentZone(), "--set-target=default"); err != nil {
			return err
		}
	}
	if err := errors.Join(service("unmask"), service("enable", "--now")); err != nil {
		return err
	}
	return loaded()
}

// loaded aspetta che le regole siano attive: per systemd firewalld è partito
// qualche decimo di secondo prima, quando le porte sono ancora tutte aperte.
func loaded() error {
	for try := 0; ; try++ {
		err := firewallCommand("firewall-cmd", "--state")
		if err == nil || try == 50 {
			return err
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func (firewalld) disable() error { return service("disable", "--now") }

func service(args ...string) error {
	_, stderr, err := system.Exec(nil, "systemctl", append(args, firewalldService)...)
	if text := strings.TrimSpace(stderr); err != nil && text != "" {
		return errors.New(text)
	}
	return err
}

// files sono quelli che cambiano con i comandi usati qui.
func (firewalld) files() []string {
	return []string{firewalldConf, zoneFile(currentZone()), commentsFile()}
}

func (f firewalld) snapshot() (out saved, err error) {
	if out.Active, err = f.active(); err != nil {
		return out, err
	}
	out.Files = map[string][]byte{}
	for _, path := range f.files() {
		content, err := os.ReadFile(path)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return out, err
		}
		out.Files[path] = content // nil se non c'era
	}
	return out, nil
}

func (f firewalld) restore(before saved) error {
	if !before.Active {
		if err := f.disable(); err != nil {
			return err
		}
	}
	for path, content := range before.Files {
		if path != firewalldConf && path != commentsFile() && filepath.Dir(path) != filepath.Dir(zoneFile("")) {
			continue
		}
		if content == nil {
			if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			continue
		}
		mode := fs.FileMode(0o600)
		if info, err := os.Stat(path); err == nil {
			mode = info.Mode().Perm()
		}
		if err := system.WriteAtomic(path, content, mode); err != nil {
			return err
		}
	}
	if !before.Active {
		return nil
	}
	if active, err := f.active(); err != nil || !active {
		return errors.Join(err, service("enable", "--now"))
	}
	return firewallCommand("firewall-cmd", "--reload")
}

func (f firewalld) dockerState() (string, bool) { return f.stateOf(f.files()) }

// firewalld non ha descrizioni per le porte: le tiene Nyra.
func readComments() (map[string]string, error) {
	out := map[string]string{}
	content, err := os.ReadFile(commentsFile())
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err == nil {
		err = json.Unmarshal(content, &out)
	}
	return out, err
}

func writeComments(comments map[string]string) error {
	content, err := json.Marshal(comments)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(commentsFile()), 0o755); err != nil {
		return err
	}
	return system.WriteAtomic(commentsFile(), append(content, '\n'), 0o600)
}
