package firewall

import (
	"errors"
	"strings"
	"testing"
)

const zone = `<?xml version="1.0" encoding="utf-8"?>
<zone>
  <short>Public</short>
  <description>…</description>
  <service name="ssh"/>
  <service name="dhcpv6-client"/>
  <service name="dns"/>
  <port port="80" protocol="tcp"/>
  <port port="3000-3010" protocol="tcp"/>
  <port port="4000" protocol="tcp"/>
  <forward/>
  <rule><port port="25" protocol="tcp"/><drop/></rule>
  <rule priority="-100" family="ipv4"><source address="10.0.0.0/8"/><port port="53" protocol="udp"/><accept/></rule>
  <rule priority="-101" family="ipv6"><source address="2001:db8::1"/><reject/></rule>
  <rule priority="-32000"><port port="4000" protocol="tcp"/><accept/></rule>
  <rule family="ipv4"><source address="1.2.3.4" invert="True"/><service name="http"/><accept><limit value="5/m"/></accept></rule>
  <rule priority="5"><port port="9" protocol="udp"/><reject type="tcp-reset"/></rule>
</zone>`

func services(name string) ([]byte, error) {
	text, ok := map[string]string{
		"ssh":           `<service><short>SSH</short><port protocol="tcp" port="22"/></service>`,
		"dns":           `<service><port protocol="tcp" port="53"/><port protocol="udp" port="53"/></service>`,
		"dhcpv6-client": `<service><port protocol="udp" port="546"/><destination ipv6="fe80::/64"/></service>`,
	}[name]
	if !ok {
		return nil, errors.New("no service")
	}
	return []byte(text), nil
}

func TestParseZone(t *testing.T) {
	rules, err := parseZone([]byte(zone), map[string]string{"allow 80/tcp": "Siti web", "allow 4000/tcp": panelComment}, services)
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, r := range rules {
		got = append(got, r.text+"|"+r.comment)
	}
	want := []string{
		"allow 4000/tcp|" + panelComment,
		"reject from 2001:db8::1|",
		"allow from 10.0.0.0/8 to any port 53 proto udp|",
		"deny 25/tcp|",
		"allow 22/tcp|servizio ssh",
		"service dhcpv6-client|",
		"allow 53/tcp|servizio dns",
		"allow 53/udp|servizio dns",
		"allow 80/tcp|Siti web",
		"allow 3000:3010/tcp|",
		`rule family="ipv4" source NOT address="1.2.3.4" service name="http" accept limit value="5/m"|`,
		`rule priority="5" port port="9" protocol="udp" reject type="tcp-reset"|`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if native := rules[0].native; native != "--remove-rich-rule=rule priority=\"-32000\" port port=\"4000\" protocol=\"tcp\" accept\n--remove-port=4000/tcp" {
		t.Errorf("both forms must be removed: %q", native)
	}
	if !panelReachable(rules, 4000) || reach(rules, 22, "tcp", true) != "open" || reach(rules[:6], 81, "tcp", true) != "closed" {
		t.Error("wrong reach")
	}
	if got := nextPriority(rules); got != -102 {
		t.Errorf("next priority: %d", got)
	}
}

// TestFirewalldRoundTrip: ciò che Nyra scrive lo deve anche riconoscere.
func TestFirewalldRoundTrip(t *testing.T) {
	for _, r := range []rule{
		{action: "allow", protocol: "tcp", ports: "8080"},
		{action: "deny", protocol: "udp", ports: "10:20"},
		{action: "deny", protocol: "any", source: "10.0.0.0/8"},
		{action: "allow", protocol: "tcp", source: "2001:db8::/32"},
		{action: "reject", protocol: "tcp", ports: "22", source: "1.2.3.4"},
	} {
		for _, priority := range []int{0, -100} {
			option := r.firewalldOption(priority)
			content := ""
			if value, ok := strings.CutPrefix(option, "port="); ok {
				port, protocol, _ := strings.Cut(value, "/")
				content = `<port port="` + port + `" protocol="` + protocol + `"/>`
			} else {
				content = richToXML(strings.TrimPrefix(option, "rich-rule="))
			}
			rules, err := parseZone([]byte("<zone>"+content+"</zone>"), nil, services)
			if err != nil || len(rules) != 1 || rules[0].custom || rules[0].text != r.spec() {
				t.Errorf("%s: %+v %v", option, rules, err)
			} else if rules[0].native != "--remove-"+option {
				t.Errorf("%s is removed with %s", option, rules[0].native)
			}
		}
	}
	if both := (rule{action: "allow", protocol: "any", ports: "53"}).variants(); len(both) != 2 || both[1].text != "allow 53/udp" {
		t.Errorf("unexpected variants: %+v", both)
	}
}

// richToXML fa ciò che fa firewalld quando salva una regola.
func richToXML(text string) string {
	out, open := "", ""
	for i, word := range strings.Fields(text) {
		name, value, attribute := strings.Cut(word, "=")
		switch {
		case i == 0:
			out = "<rule"
		case attribute:
			out += " " + name + "=" + value
		default:
			out += map[bool]string{true: "/>", false: ">"}[open != ""] + "<" + name
			open = name
		}
	}
	return out + "/></rule>"
}

func TestOtherZones(t *testing.T) {
	got := otherZones(`table inet firewalld {
	chain filter_INPUT_ZONES {
		iifname "docker0" goto filter_IN_docker
		iifname "eth1" goto filter_IN_internal
		iifname "eth0" goto filter_IN_public
		goto filter_IN_public
	}
}`, "public")
	if len(got) != 1 || got[0] != "zona internal per eth1" {
		t.Errorf("got %q", got)
	}
}
