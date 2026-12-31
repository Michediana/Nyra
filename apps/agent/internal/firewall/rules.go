package firewall

import (
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
)

// Regola letta dal firewall. Il testo è come la scrive UFW, anche con firewalld, e
// la distingue dalle altre.
type rule struct {
	text    string // senza "ufw" e senza commento
	comment string
	// custom: scritta a mano in una forma che il pannello mostra ma non interpreta
	custom   bool
	action   string // allow, deny, reject, limit
	protocol string // tcp, udp, any
	ports    string // "80", "3000:3010", "80,443", vuota per tutte
	source   string // indirizzo o rete, vuota per chiunque
	// aside: non interpretata, ma non riguarda le altre porte
	aside bool
	// native sono le opzioni che la tolgono da firewalld, una per riga
	native string
}

// panelComment riconosce la regola del pannello, che nessuno può togliere da qui.
const panelComment = "Nyra: pannello"

var actions = []string{"allow", "deny", "reject", "limit"}

func (r rule) permits() bool { return r.action == "allow" || r.action == "limit" }

// spec è la forma con cui UFW stessa scrive la regola.
func (r rule) spec() string {
	if r.source == "" {
		if r.protocol == "any" {
			return r.action + " " + r.ports
		}
		return r.action + " " + r.ports + "/" + r.protocol
	}
	out := r.action + " from " + r.source
	if r.ports != "" {
		out += " to any port " + r.ports
	}
	if r.protocol != "any" {
		out += " proto " + r.protocol
	}
	return out
}

func parseRules(added string) (out []rule) {
	for line := range strings.Lines(added) {
		text, found := strings.CutPrefix(strings.TrimSpace(line), "ufw ")
		if !found {
			continue
		}
		r := rule{custom: true}
		// UFW non accetta apostrofi nei commenti
		if at := strings.LastIndex(text, " comment '"); at >= 0 && strings.HasSuffix(text, "'") {
			r.comment = text[at+len(" comment '") : len(text)-1]
			text = text[:at]
		}
		r.text = text
		if known, ok := interpret(strings.Fields(text)); ok && known.spec() == text {
			known.text, known.comment = r.text, r.comment
			r = known
		}
		out = append(out, r)
	}
	return out
}

func interpret(words []string) (r rule, ok bool) {
	if len(words) < 2 || !slices.Contains(actions, words[0]) {
		return r, false
	}
	r = rule{action: words[0], protocol: "any"}
	if len(words) == 2 {
		ports, protocol, found := strings.Cut(words[1], "/")
		if found {
			r.protocol = protocol
		}
		r.ports = ports
		return r, len(spans(ports)) > 0 && slices.Contains([]string{"tcp", "udp", "any"}, r.protocol)
	}
	words = words[1:]
	for len(words) > 0 {
		switch {
		case words[0] == "from" && len(words) > 1:
			r.source, words = words[1], words[2:]
		case words[0] == "to" && len(words) > 3 && words[1] == "any" && words[2] == "port":
			r.ports, words = words[3], words[4:]
			if len(spans(r.ports)) == 0 {
				return r, false
			}
		case words[0] == "proto" && len(words) > 1:
			r.protocol, words = words[1], words[2:]
		default:
			return r, false
		}
	}
	return r, r.source != "" && slices.Contains([]string{"tcp", "udp", "any"}, r.protocol)
}

// spans sono gli intervalli di "80,3000:3010". Vuoto se il testo non è valido.
func spans(ports string) (out [][2]int) {
	for part := range strings.SplitSeq(ports, ",") {
		first, last, ranged := strings.Cut(part, ":")
		if !ranged {
			last = first
		}
		low, err1 := strconv.Atoi(first)
		high, err2 := strconv.Atoi(last)
		if err1 != nil || err2 != nil || low < 1 || high > 65535 || low > high {
			return nil
		}
		out = append(out, [2]int{low, high})
	}
	return out
}

func (r rule) hasPort(port int) bool {
	return slices.ContainsFunc(spans(r.ports), func(s [2]int) bool { return s[0] <= port && port <= s[1] })
}

// matches: la regola riguarda quella porta, scritta o perché valgono tutte.
func (r rule) matches(port int, protocol string) bool {
	return !r.custom && (r.protocol == "any" || r.protocol == protocol) && (r.ports == "" || r.hasPort(port))
}

// reach dice chi raggiunge una porta con quelle regole: open, closed, partial
// (solo alcuni indirizzi) o unknown se dipende da una regola non interpretata.
func reach(rules []rule, port int, protocol string, defaultDeny bool) string {
	some, unknown := false, false
	for _, r := range rules {
		if r.aside {
			continue
		}
		if r.custom {
			// quelle in uscita o di inoltro non c'entrano
			words := strings.Fields(r.text)
			unknown = unknown || !slices.Contains(words, "out") && words[0] != "route"
			continue
		}
		if !r.matches(port, protocol) {
			continue
		}
		switch {
		case r.source != "":
			some = some || r.permits()
		case unknown:
			return "unknown"
		case r.permits():
			return "open"
		case some:
			return "partial"
		default:
			return "closed"
		}
	}
	switch {
	case unknown:
		return "unknown"
	case !defaultDeny:
		return "open"
	case some:
		return "partial"
	}
	return "closed"
}

// mentioned: qualcuno ha già deciso per quella porta.
func mentioned(rules []rule, port int) bool {
	return slices.ContainsFunc(rules, func(r rule) bool { return !r.custom && r.protocol != "udp" && r.hasPort(port) })
}

// panelReachable: la porta del pannello è aperta prima di qualsiasi blocco. Un
// limite ad alcuni indirizzi, scritto a mano nel server, viene rispettato.
func panelReachable(rules []rule, port int) bool {
	for _, r := range rules {
		if r.custom && !r.aside && !r.permits() && !strings.HasPrefix(r.text, "allow ") && !strings.HasPrefix(r.text, "limit ") {
			return false // potrebbe bloccarla
		}
		if !r.matches(port, "tcp") {
			continue
		}
		if r.permits() {
			if r.source == "" || r.hasPort(port) {
				return true
			}
			continue
		}
		return false
	}
	return false
}

// reserved: la regola è quella della porta del pannello.
func (r rule) reserved(panel []int) bool {
	return !r.custom && r.permits() && slices.ContainsFunc(panel, func(port int) bool { return r.ports == strconv.Itoa(port) }) &&
		r.protocol != "udp"
}

// newRule controlla una regola chiesta dal pannello.
func newRule(action, protocol, ports, source, comment string, panel []int, existing []rule) (rule, error) {
	r := rule{action: action, protocol: protocol, ports: ports, source: source, comment: strings.TrimSpace(comment)}
	if ports == "" && source == "" {
		return r, errors.New("indica una porta, un indirizzo o entrambi")
	}
	if ports != "" && len(spans(ports)) != 1 {
		return r, errors.New("la porta non è valida: usa un numero da 1 a 65535 o un intervallo come 3000:3010")
	}
	if strings.Contains(ports, ":") && protocol == "any" {
		return r, errors.New("per un intervallo di porte scegli TCP o UDP")
	}
	for _, port := range panel {
		if r.hasPort(port) {
			return r, fmt.Errorf("la porta %d è riservata a Nyra: è sempre aperta, altrimenti non entreresti più nel pannello", port)
		}
	}
	if source != "" {
		normal, err := normalSource(source)
		if err != nil {
			return r, err
		}
		r.source = normal
	}
	if strings.HasPrefix(strings.ToLower(r.comment), "nyra:") {
		return r, errors.New("la descrizione non può iniziare con «Nyra:»")
	}
	r.text = r.spec()
	for _, old := range existing {
		if old.text == r.text {
			return r, errors.New("questa regola c'è già")
		}
		// vale la prima che corrisponde: aggiunta dopo, questa non farebbe niente
		if r.source == "" && !old.custom && old.source == "" && old.permits() != r.permits() && overlap(old, r) {
			return r, fmt.Errorf("contraddice la regola «%s»: eliminala prima", old.text)
		}
	}
	return r, nil
}

func overlap(a, b rule) bool {
	if a.protocol != "any" && b.protocol != "any" && a.protocol != b.protocol {
		return false
	}
	for _, x := range spans(a.ports) {
		for _, y := range spans(b.ports) {
			if x[0] <= y[1] && y[0] <= x[1] {
				return true
			}
		}
	}
	return false
}

// normalSource scrive l'indirizzo come fa UFW: senza i bit oltre la rete.
func normalSource(source string) (string, error) {
	invalid := errors.New("l'indirizzo non è valido: usa un IP come 203.0.113.7 o una rete come 203.0.113.0/24")
	if !strings.Contains(source, "/") {
		address, err := netip.ParseAddr(source)
		if err != nil || address.Zone() != "" || address.Is4In6() || address.IsUnspecified() {
			return "", invalid
		}
		return address.String(), nil
	}
	prefix, err := netip.ParsePrefix(source)
	if err != nil || prefix.Addr().Is4In6() {
		return "", invalid
	}
	if prefix.Bits() == 0 {
		return "", errors.New("per indicare chiunque lascia vuoto l'indirizzo")
	}
	if prefix.IsSingleIP() {
		return prefix.Addr().String(), nil
	}
	return prefix.Masked().String(), nil
}
