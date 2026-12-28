package firewall

import (
	"slices"
	"strings"
	"testing"
)

func TestDockerTable(t *testing.T) {
	rules := parseRules(added + "ufw reject 25/tcp\nufw allow 80,443/tcp\n")
	table := dockerTable(rules, true, []string{"custom0", `x" accept`}, []string{"br-lan"})
	for _, want := range []string{
		"oifname \"br-lan\" accept\n\t\toifname \"docker0\" jump inbound",
		`iifname "custom0" accept`,
		`meta l4proto tcp ct original proto-dst { 4000 } accept`,
		`ip saddr 10.1.2.3 meta l4proto tcp ct original proto-dst { 3306 } drop`,
		`ip saddr 10.0.0.0/8 meta l4proto udp ct original proto-dst { 53 } accept`,
		`meta l4proto { tcp, udp } ct original proto-dst { 8443 } accept`,
		"\t\tip6 saddr 2001:db8::1 drop",
		`ct original proto-dst { 3000-3010 } accept`,
		`ct original proto-dst { 80, 443 } accept`,
		`ct original proto-dst { 25 } reject`,
		"\t\tdrop\n\t}\n}\n",
	} {
		if !strings.Contains(table, want) {
			t.Errorf("missing %q in:\n%s", want, table)
		}
	}
	for _, unwanted := range []string{"Nginx", "eth0", `x"`} {
		if strings.Contains(table, unwanted) {
			t.Errorf("unexpected %q in:\n%s", unwanted, table)
		}
	}
	if open := dockerTable(nil, false, nil, nil); strings.Contains(open, "\t\tdrop") {
		t.Errorf("nothing should be blocked:\n%s", open)
	}
}

func TestParsePublished(t *testing.T) {
	got := parsePublished("web", "0.0.0.0:8080->80/tcp, [::]:8080->80/tcp, 127.0.0.1:9000->9000/tcp, 0.0.0.0:53->53/udp, 3306/tcp, 10.0.0.5:3000-3001->3000-3001/tcp")
	want := []listener{{8080, "tcp", "web", true}, {53, "udp", "web", true}, {3000, "tcp", "web", true}, {3001, "tcp", "web", true}}
	if !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if got := parsePublished("idle", ""); len(got) != 0 {
		t.Errorf("no ports: %v", got)
	}
}
