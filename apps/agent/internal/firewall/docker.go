package firewall

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"nyra/agent/internal/system"
)

// Le porte pubblicate dai container non passano da UFW: Docker devia il traffico
// verso il container prima. Nyra ricopia le regole di UFW in una tabella di
// nftables sua, che controlla solo il traffico deviato verso le reti di Docker.
// Docker e UFW non la toccano, e vale con entrambi i modi in cui Docker scrive
// le proprie regole (iptables e nftables).

const dockerTableName = "inet nyra_docker"

type settings struct {
	Docker bool `json:"docker"`
}

func settingsFile() string { return filepath.Join(system.Home(), "panel", "firewall.json") }

// protectsDocker è false finché nessuno lo ha chiesto dal pannello: su un server
// con UFW già acceso i container in uso non devono chiudersi da soli.
func protectsDocker() bool {
	var s settings
	content, err := os.ReadFile(settingsFile())
	if err == nil {
		err = json.Unmarshal(content, &s)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Printf("firewall: %s: %v", settingsFile(), err)
	}
	return s.Docker
}

func setProtectsDocker(value bool) error {
	content, err := json.Marshal(settings{value})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(settingsFile()), 0o755); err != nil {
		return err
	}
	return system.WriteAtomic(settingsFile(), append(content, '\n'), 0o644)
}

// syncDocker allinea la tabella alle regole di UFW, o la toglie se non serve.
func syncDocker(b backend) error {
	if installed, ready := b.docker(); !installed || !ready {
		return nil
	}
	active, err := b.active()
	if err != nil {
		return err
	}
	if !active || !protectsDocker() {
		return b.applyDocker("")
	}
	rules, err := b.rules()
	if err != nil {
		return err
	}
	docker, others := b.bridges()
	return b.applyDocker(dockerTable(rules, b.defaultDeny(), docker, others))
}

var interfaceName = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,15}$`)

// dockerTable: docker sono i nomi scelti a mano per le reti di Docker, others i
// ponti che le somigliano ma non sono suoi.
func dockerTable(rules []rule, defaultDeny bool, docker, others []string) string {
	valid := func(names []string) []string {
		return slices.DeleteFunc(slices.Clone(names), func(name string) bool { return !interfaceName.MatchString(name) })
	}
	networks := append([]string{"docker0", "docker_gwbridge", "br-*"}, valid(docker)...)
	out := &strings.Builder{}
	line := func(format string, args ...any) { fmt.Fprintf(out, format+"\n", args...) }
	line("# Creato da Nyra dalle regole del firewall: viene riscritto a ogni modifica.")
	line("table %s", dockerTableName) // così il delete riesce anche la prima volta
	line("delete table %s", dockerTableName)
	line("table %s {", dockerTableName)
	line("\tchain forward {")
	line("\t\ttype filter hook forward priority filter - 10; policy accept;")
	for _, name := range valid(others) {
		line("\t\toifname %q accept", name)
	}
	for _, name := range networks {
		line("\t\toifname %q jump inbound", name)
	}
	line("\t}")
	line("\tchain inbound {")
	line("\t\tct state established,related accept")
	for _, name := range networks { // tra container, e dai container alle porte pubblicate
		line("\t\tiifname %q accept", name)
	}
	line("\t\tct status dnat jump published")
	line("\t}")
	line("\tchain published {")
	for _, r := range rules {
		if match, ok := r.nft(); ok {
			line("\t\t%s", match)
		}
	}
	if defaultDeny {
		line("\t\tdrop")
	}
	line("\t}")
	line("}")
	return out.String()
}

// nft traduce una regola. Quelle non interpretate non aprono niente, e limit
// consente senza contare i tentativi. La porta è quella pubblicata, che dopo la
// deviazione si ritrova solo nella connessione originale.
func (r rule) nft() (string, bool) {
	if r.custom {
		return "", false
	}
	words := []string{}
	if r.source != "" {
		family := "ip"
		address, _, _ := strings.Cut(r.source, "/")
		if parsed, err := netip.ParseAddr(address); err != nil {
			return "", false
		} else if parsed.Is6() {
			family = "ip6"
		}
		words = append(words, family, "saddr", r.source)
	}
	switch {
	case r.protocol != "any":
		words = append(words, "meta l4proto", r.protocol)
	case r.ports != "":
		words = append(words, "meta l4proto { tcp, udp }")
	}
	if r.ports != "" {
		ports := []string{}
		for _, span := range spans(r.ports) {
			if span[0] == span[1] {
				ports = append(ports, strconv.Itoa(span[0]))
			} else {
				ports = append(ports, fmt.Sprintf("%d-%d", span[0], span[1]))
			}
		}
		words = append(words, "ct original proto-dst { "+strings.Join(ports, ", ")+" }")
	}
	verdict := map[string]string{"allow": "accept", "limit": "accept", "deny": "drop", "reject": "reject"}[r.action]
	return strings.Join(append(words, verdict), " "), verdict != ""
}

// parsePublished legge "0.0.0.0:8080->80/tcp, [::]:3000-3001->3000-3001/tcp",
// senza le porte pubblicate solo su questa macchina.
func parsePublished(container, ports string) (out []listener) {
	for item := range strings.SplitSeq(ports, ", ") {
		from, to, found := strings.Cut(item, "->")
		at := strings.LastIndex(from, ":")
		_, protocol, hasProtocol := strings.Cut(to, "/")
		if !found || at < 0 || !hasProtocol {
			continue
		}
		address, err := netip.ParseAddr(strings.Trim(from[:at], "[]"))
		if err != nil || address.IsLoopback() {
			continue
		}
		first, last, ranged := strings.Cut(from[at+1:], "-")
		if !ranged {
			last = first
		}
		low, err1 := strconv.Atoi(first)
		high, err2 := strconv.Atoi(last)
		if err1 != nil || err2 != nil {
			continue
		}
		for port := low; port <= high && port < low+200; port++ {
			l := listener{port, protocol, container, true}
			if !slices.Contains(out, l) { // IPv4 e IPv6
				out = append(out, l)
			}
		}
	}
	return out
}

const watchEvery = 5 * time.Second

// Watch riallinea la tabella quando le regole di UFW cambiano fuori da Nyra,
// quando nasce una rete di Docker o se qualcuno ha svuotato nftables.
func Watch() {
	b, last := current(), ""
	for {
		if state, settled := b.dockerState(); state != last || !settled {
			mu.Lock()
			err := syncDocker(b)
			mu.Unlock()
			if err == nil {
				last, _ = b.dockerState()
			} else {
				if last != "error" {
					log.Printf("firewall: cannot protect the containers: %v", err)
				}
				last = "error"
			}
		}
		time.Sleep(watchEvery)
	}
}
