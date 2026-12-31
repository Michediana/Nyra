package firewall

import (
	"slices"
	"strings"
	"testing"
)

// l'uscita vera di ufw 0.36.2
const added = `Added user rules (see 'ufw status' for running firewall):
ufw allow 4000/tcp comment 'Nyra: pannello'
ufw deny from 10.1.2.3 to any port 3306 proto tcp
ufw limit 2222/tcp
ufw allow from 10.0.0.0/8 to any port 53 proto udp
ufw allow 8443
ufw deny from 2001:db8::1
ufw allow 3000:3010/tcp comment 'App (prova)'
ufw allow 'Nginx Full'
ufw route allow in on eth0 out on eth1
`

func TestParseRules(t *testing.T) {
	rules := parseRules(added)
	if len(rules) != 9 {
		t.Fatalf("%d rules", len(rules))
	}
	for i, want := range []rule{
		{text: "allow 4000/tcp", comment: panelComment, action: "allow", protocol: "tcp", ports: "4000"},
		{text: "deny from 10.1.2.3 to any port 3306 proto tcp", action: "deny", protocol: "tcp", ports: "3306", source: "10.1.2.3"},
		{text: "limit 2222/tcp", action: "limit", protocol: "tcp", ports: "2222"},
		{text: "allow from 10.0.0.0/8 to any port 53 proto udp", action: "allow", protocol: "udp", ports: "53", source: "10.0.0.0/8"},
		{text: "allow 8443", action: "allow", protocol: "any", ports: "8443"},
		{text: "deny from 2001:db8::1", action: "deny", protocol: "any", source: "2001:db8::1"},
		{text: "allow 3000:3010/tcp", comment: "App (prova)", action: "allow", protocol: "tcp", ports: "3000:3010"},
		{text: "allow 'Nginx Full'", custom: true},
		{text: "route allow in on eth0 out on eth1", custom: true},
	} {
		if rules[i] != want {
			t.Errorf("got %+v, want %+v", rules[i], want)
		}
	}
	if words, err := splitWords(rules[7].text); err != nil || len(words) != 2 || words[1] != "Nginx Full" {
		t.Errorf("unexpected words: %q %v", words, err)
	}
}

func TestReach(t *testing.T) {
	for _, test := range []struct {
		rules, want string
	}{
		{"", "closed"},
		{"allow 80/tcp", "open"},
		{"allow 80/udp", "closed"},
		{"allow 70:90/tcp", "open"},
		{"allow from 10.0.0.1 to any port 80 proto tcp", "partial"},
		{"allow from 10.0.0.1", "partial"},
		{"deny 80|allow 80/tcp", "closed"},
		{"deny from 10.0.0.1|allow 80/tcp", "open"},
		{"allow OpenSSH", "unknown"},
		{"allow 80/tcp|allow OpenSSH", "open"},
		{"route allow in on eth0", "closed"},
	} {
		text := "ufw " + strings.ReplaceAll(test.rules, "|", "\nufw ")
		if got := reach(parseRules(text), 80, "tcp", true); got != test.want {
			t.Errorf("%q: %s, want %s", test.rules, got, test.want)
		}
	}
}

func TestPanelReachable(t *testing.T) {
	for rules, want := range map[string]bool{
		"":                                  false,
		"allow 4000/tcp":                    true,
		"deny 4000/tcp":                     false,
		"deny from 10.0.0.1|allow 4000/tcp": false, // il blocco non deve valere per il pannello
		"allow 4000/tcp|deny from 10.0.0.1": true,
		"allow 22/tcp|allow 4000/tcp":       true,
		"allow from 10.0.0.1|allow 80/tcp":  false,
		"allow from 10.0.0.1 to any port 4000 proto tcp": true, // scelta di chi amministra il server
		"reject in on eth0|allow 4000/tcp":               false,
		"allow 4000/udp":                                 false,
	} {
		text := "ufw " + strings.ReplaceAll(rules, "|", "\nufw ")
		if got := panelReachable(parseRules(text), 4000); got != want {
			t.Errorf("%q: %v", rules, got)
		}
	}
}

func TestNewRule(t *testing.T) {
	existing := parseRules(added)
	for _, test := range []struct{ action, protocol, ports, source, want, fails string }{
		{"allow", "tcp", "9000", "", "allow 9000/tcp", ""},
		{"deny", "any", "", "10.9.8.7/16", "deny from 10.9.0.0/16", ""},
		{"allow", "any", "53", "2001:DB8::0:1", "allow from 2001:db8::1 to any port 53", ""},
		{"allow", "tcp", "9000", "1.2.3.4/32", "allow from 1.2.3.4 to any port 9000 proto tcp", ""},
		{"deny", "tcp", "4000", "", "", "riservata"},
		{"allow", "tcp", "4000", "1.2.3.4", "", "riservata"},
		{"deny", "tcp", "1:65535", "", "", "riservata"},
		{"deny", "tcp", "3005", "", "", "contraddice"},
		{"allow", "any", "8443", "", "", "c'è già"},
		{"allow", "any", "", "", "", "indica una porta"},
		{"allow", "any", "10:20", "", "", "TCP o UDP"},
		{"allow", "tcp", "0", "", "", "non è valida"},
		{"allow", "tcp", "70000", "", "", "non è valida"},
		{"allow", "tcp", "80", "0.0.0.0/0", "", "lascia vuoto"},
		{"allow", "tcp", "80", "any", "", "non è valido"},
	} {
		got, err := newRule(test.action, test.protocol, test.ports, test.source, "", []int{4000}, existing)
		if test.fails != "" {
			if err == nil || !strings.Contains(err.Error(), test.fails) {
				t.Errorf("%+v: %v", test, err)
			}
		} else if err != nil || got.text != test.want {
			t.Errorf("%+v: %q %v", test, got.text, err)
		}
	}
}

func TestProtect(t *testing.T) {
	s := &simulated{lines: []string{"ufw deny from 10.0.0.1", "ufw allow 4000/tcp", "ufw allow 3999/tcp comment 'Nyra: pannello'"}}
	for range 2 { // la seconda volta non cambia niente
		if err := protect(s, []int{4000}); err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(s.lines, "|"); got != "ufw allow 4000/tcp comment 'Nyra: pannello'|ufw deny from 10.0.0.1" {
			t.Errorf("unexpected rules: %s", got)
		}
	}
}

func TestParseSockets(t *testing.T) {
	out := map[string]listener{}
	parseSockets(`  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 00000000:0050 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 100 1
   1: 0100007F:0CEA 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 101 1
   2: 0000000000000000FFFF00000100007F:0CEA 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 102 1
   3: 00000000000000000000000001000000:0CEA 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 103 1
   4: 0B00007F:1F90 0B00007F:0CEA 01 00000000:00000000 00:00000000 00000000     0        0 104 1
`, "tcp", out)
	if len(out) != 1 || out["100"].Port != 80 {
		t.Errorf("only port 80 is reachable: %v", out)
	}
	out = map[string]listener{}
	parseSockets(`  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode ref
   0: 0F02000A:0044 00000000:0000 07 00000000:00000000 00:00000000 00000000     0        0 200 2
   1: 00000000:0035 00000000:0000 07 00000000:00000000 00:00000000 00000000     0        0 201 2
`, "udp", out)
	if len(out) != 1 || out["201"].Port != 53 {
		t.Errorf("the DHCP client is not a service: %v", out)
	}
}

func TestParseSocketPorts(t *testing.T) {
	got := parseSocketPorts("Listen=0.0.0.0:2222 (Stream)\nListen=[::]:2222 (Stream)\nListen=22 (Stream)\nListen=/run/x (Stream)\nActiveState=active\n\nListen=[::]:99 (Stream)\nActiveState=inactive\n")
	if !slices.Equal(got, []int{2222, 22}) {
		t.Errorf("got %v", got)
	}
}

func TestOpenAndClosePorts(t *testing.T) {
	s := &simulated{lines: []string{"ufw allow 4000/tcp", "ufw allow 21/tcp"}}
	for range 2 { // ripeterla non aggiunge doppioni
		if err := openPorts(s, "Nyra: FTPS", []string{"21", "30000:30099"}); err != nil {
			t.Fatal(err)
		}
	}
	if len(s.lines) != 3 {
		t.Errorf("unexpected rules: %q", s.lines)
	}
	if err := closePorts(s, "Nyra: FTPS"); err != nil {
		t.Fatal(err)
	}
	// la 21 l'aveva aperta chi amministra: resta
	if got := strings.Join(s.lines, "|"); got != "ufw allow 4000/tcp|ufw allow 21/tcp" {
		t.Errorf("unexpected rules: %s", got)
	}
}
