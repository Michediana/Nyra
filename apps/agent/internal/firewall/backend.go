package firewall

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"

	"nyra/agent/internal/jobs"
	"nyra/agent/internal/packages"
	"nyra/agent/internal/system"
)

var current = sync.OnceValue(func() backend {
	if packages.Simulated() || runtime.GOOS == "windows" {
		return &simulated{}
	}
	if packages.RHEL() {
		return firewalld{}
	}
	return linux{}
})

// linux è UFW, il firewall di Ubuntu e Debian, più ciò che vale su ogni Linux.
type linux struct{}

func (linux) engine() string { return "ufw" }

const ufwBinary = "/usr/sbin/ufw"

// ufwFiles sono tutti quelli che UFW cambia con i comandi usati qui.
var ufwFiles = []string{"/etc/ufw/user.rules", "/etc/ufw/user6.rules", "/etc/ufw/ufw.conf", "/etc/default/ufw"}

func (linux) message() (string, bool) {
	if runtime.GOOS != "linux" {
		return "il firewall si gestisce solo su Linux", false
	}
	if stdout, _, _ := system.Exec(nil, "systemctl", "is-active", "firewalld"); strings.TrimSpace(stdout) == "active" {
		return "su questo server c'è già firewalld: due firewall insieme si ostacolano", false
	}
	if _, err := os.Stat(ufwBinary); err == nil {
		return "", false
	}
	if _, err := os.Stat("/usr/bin/apt-get"); err != nil {
		return "questa distribuzione non è supportata: serve ufw", false
	}
	return "ufw, il firewall di Ubuntu e Debian, non è installato", true
}

func (linux) installSteps() []jobs.Step {
	return []jobs.Step{
		{Label: "apt-get update", Binary: "apt-get", Args: []string{"update"}, AllowFailure: true},
		{Label: "apt-get install ufw nftables", Binary: "apt-get",
			Args: []string{"-o", "DPkg::Lock::Timeout=300", "install", "-y", "--no-install-recommends", "ufw", "nftables"}},
	}
}

func (linux) ufw(args ...string) error {
	stdout, stderr, err := system.Exec(nil, ufwBinary, args...)
	if err != nil {
		text := strings.TrimSpace(stderr + "\n" + stdout)
		text, _, _ = strings.Cut(text, "\n") // il resto sono le istruzioni d'uso
		return errors.New("ufw: " + strings.TrimPrefix(text, "ERROR: "))
	}
	return nil
}

func (linux) active() (bool, error) {
	stdout, stderr, err := system.Exec(nil, ufwBinary, "status")
	if err != nil {
		return false, errors.New("ufw: " + strings.TrimSpace(stderr))
	}
	return strings.HasPrefix(stdout, "Status: active"), nil
}

func (linux) rules() ([]rule, error) {
	stdout, stderr, err := system.Exec(nil, ufwBinary, "show", "added")
	if err != nil {
		return nil, errors.New("ufw: " + strings.TrimSpace(stderr))
	}
	return parseRules(stdout), nil
}

func (l linux) add(r rule, first bool) error { return l.ufw(addition(r, first)...) }

func (l linux) remove(r rule) error {
	args, err := removal(r)
	if err != nil {
		return err
	}
	return l.ufw(args...)
}

func (l linux) enable() error {
	if err := l.ufw("default", "deny", "incoming"); err != nil {
		return err
	}
	return l.ufw("--force", "enable")
}

func (l linux) disable() error { return l.ufw("disable") }

// addition e removal sono gli argomenti di ufw.
func addition(r rule, first bool) []string {
	args := strings.Fields(r.text)
	if first {
		args = append([]string{"prepend"}, args...)
	}
	if r.comment != "" {
		args = append(args, "comment", r.comment)
	}
	return args
}

func removal(r rule) ([]string, error) {
	words, err := splitWords(r.text)
	if err != nil {
		return nil, err
	}
	if words[0] == "route" {
		return append([]string{"--force", "route", "delete"}, words[1:]...), nil
	}
	return append([]string{"--force", "delete"}, words...), nil
}

func (linux) defaultDeny() bool {
	content, _ := os.ReadFile("/etc/default/ufw")
	return !strings.Contains(string(content), "\nDEFAULT_INPUT_POLICY=\"ACCEPT\"")
}

func (l linux) snapshot() (out saved, err error) {
	if out.Active, err = l.active(); err != nil {
		return out, err
	}
	out.Files = map[string][]byte{}
	for _, path := range ufwFiles {
		if out.Files[path], err = os.ReadFile(path); err != nil {
			return out, err
		}
	}
	return out, nil
}

func (l linux) restore(before saved) error {
	if !before.Active { // disable riscrive ufw.conf, quindi va prima
		if err := l.ufw("disable"); err != nil {
			return err
		}
	}
	for path, content := range before.Files {
		if !slices.Contains(ufwFiles, path) {
			continue
		}
		info, err := os.Stat(path)
		if err != nil {
			return err
		}
		if err := system.WriteAtomic(path, content, info.Mode().Perm()); err != nil {
			return err
		}
	}
	if !before.Active {
		return nil
	}
	// nel frattempo può essere stato spento. Se invece è acceso enable non rilegge
	// i file: senza reload UFW mostrerebbe le regole di prima, ma varrebbero le nuove
	if err := l.ufw("--force", "enable"); err != nil {
		return err
	}
	return l.ufw("reload")
}

// sshPorts sono quelle configurate e quelle su cui sshd ascolta davvero: con
// l'avvio a richiesta di Ubuntu le due cose possono differire.
func (l linux) sshPorts() (out []int) {
	add := func(port int) {
		if port > 0 && !slices.Contains(out, port) {
			out = append(out, port)
		}
	}
	stdout, _, _ := system.Exec(nil, "/usr/sbin/sshd", "-T")
	for line := range strings.Lines(stdout) {
		if value, found := strings.CutPrefix(strings.TrimSpace(line), "port "); found {
			port, _ := strconv.Atoi(value)
			add(port)
		}
	}
	for _, item := range l.listening() {
		if item.Process == "sshd" {
			add(item.Port)
		}
	}
	for _, port := range sshSocketPorts() {
		add(port)
	}
	// sshd -T fallisce se manca /run/sshd: meglio aprire la porta solita che
	// lasciare fuori chi amministra il server
	if _, err := os.Stat("/usr/sbin/sshd"); err == nil && len(out) == 0 {
		add(22)
	}
	return out
}

// sshSocketPorts: su Ubuntu è systemd ad ascoltare per SSH, e sshd parte solo
// quando qualcuno si collega.
func sshSocketPorts() []int {
	stdout, _, _ := system.Exec(nil, "systemctl", "show", "ssh.socket", "sshd.socket", "--property=ActiveState,Listen")
	return parseSocketPorts(stdout)
}

func parseSocketPorts(text string) (out []int) {
	for unit := range strings.SplitSeq(text, "\n\n") {
		if !strings.Contains(unit, "ActiveState=active") {
			continue
		}
		for line := range strings.Lines(unit) {
			address, found := strings.CutPrefix(strings.TrimSpace(line), "Listen=")
			address, stream := strings.CutSuffix(address, " (Stream)")
			port, err := strconv.Atoi(address[strings.LastIndex(address, ":")+1:])
			if found && stream && err == nil && !slices.Contains(out, port) {
				out = append(out, port)
			}
		}
	}
	return out
}

func (linux) listening() []listener {
	sockets := map[string]listener{} // per inode
	for name, protocol := range map[string]string{"tcp": "tcp", "tcp6": "tcp", "udp": "udp", "udp6": "udp"} {
		if table, err := os.ReadFile("/proc/net/" + name); err == nil {
			parseSockets(string(table), protocol, sockets)
		}
	}
	owners := map[string]string{}
	links, _ := filepath.Glob("/proc/[0-9]*/fd/*")
	for _, link := range links {
		target, _ := os.Readlink(link)
		inode, found := strings.CutPrefix(strings.TrimSuffix(target, "]"), "socket:[")
		if _, wanted := sockets[inode]; !found || !wanted {
			continue
		}
		name, _ := os.ReadFile(filepath.Join(filepath.Dir(filepath.Dir(link)), "comm"))
		// systemd tiene aperti i socket dei servizi che avvia a richiesta
		if owner := strings.TrimSpace(string(name)); owners[inode] == "" || owners[inode] == "systemd" {
			owners[inode] = owner
		}
	}
	out, ssh := []listener{}, []int(nil)
	for inode, item := range sockets {
		item.Process = owners[inode]
		if item.Process == "systemd" {
			if ssh == nil {
				ssh = append([]int{0}, sshSocketPorts()...)
			}
			if item.Protocol == "tcp" && slices.Contains(ssh, item.Port) {
				item.Process = "sshd"
			}
		}
		item.Docker = item.Process == "docker-proxy"
		// lo stesso programma ascolta spesso su IPv4 e IPv6
		if !slices.Contains(out, item) {
			out = append(out, item)
		}
	}
	slices.SortFunc(out, func(a, b listener) int {
		if a.Port != b.Port {
			return a.Port - b.Port
		}
		return strings.Compare(a.Protocol+a.Process, b.Protocol+b.Process)
	})
	return out
}

// firstEphemeral: oltre, le porte UDP sono quasi sempre risposte attese da un client.
const firstEphemeral = 32768

// dhcpClient: chi riceve l'indirizzo della macchina, su IPv4 e IPv6. UFW lo
// lascia sempre passare.
var dhcpClient = []int64{68, 546}

// parseSockets tiene quelli in ascolto e raggiungibili da fuori.
func parseSockets(table, protocol string, out map[string]listener) {
	for line := range strings.Lines(table) {
		fields := strings.Fields(line)
		if len(fields) < 10 || protocol == "tcp" && fields[3] != "0A" || protocol == "udp" && fields[3] != "07" {
			continue
		}
		address, hex, _ := strings.Cut(fields[1], ":")
		port, err := strconv.ParseInt(hex, 16, 32)
		if err != nil || protocol == "udp" && (port >= firstEphemeral || slices.Contains(dhcpClient, port)) {
			continue
		}
		// a gruppi di 4 byte rovesciati: 127.x.x.x finisce con 7F, anche dentro IPv6
		v4 := len(address) == 8 || strings.HasPrefix(address, "0000000000000000FFFF0000")
		if v4 && strings.HasSuffix(address, "7F") || address == "00000000000000000000000001000000" {
			continue
		}
		out[fields[9]] = listener{Port: int(port), Protocol: protocol}
	}
}

// simulated tiene le regole in memoria, per sviluppare l'interfaccia.
type simulated struct {
	on    bool
	lines []string // come "ufw show added"
	table string
}

func (*simulated) message() (string, bool)   { return "", false }
func (*simulated) installSteps() []jobs.Step { return nil }
func (*simulated) defaultDeny() bool         { return true }
func (*simulated) sshPorts() []int           { return []int{22} }
func (s *simulated) active() (bool, error)   { return s.on, nil }
func (*simulated) engine() string            { return "ufw" }
func (s *simulated) rules() ([]rule, error)  { return parseRules(strings.Join(s.lines, "\n")), nil }
func (s *simulated) enable() error           { s.on = true; return nil }
func (s *simulated) disable() error          { s.on = false; return nil }

func (s *simulated) add(r rule, first bool) error {
	line := "ufw " + r.text
	if r.comment != "" {
		line += " comment '" + r.comment + "'"
	}
	if first {
		s.lines = slices.Insert(s.lines, 0, line)
	} else {
		s.lines = append(s.lines, line)
	}
	return nil
}

func (s *simulated) remove(r rule) error {
	text := "ufw " + r.text
	s.lines = slices.DeleteFunc(s.lines, func(line string) bool { return line == text || strings.HasPrefix(line, text+" comment ") })
	return nil
}

func (*simulated) docker() (bool, bool)             { return true, true }
func (*simulated) bridges() ([]string, []string)    { return nil, nil }
func (*simulated) dockerState() (string, bool)      { return "simulated", true }
func (s *simulated) applyDocker(table string) error { s.table = table; return nil }
func (*simulated) published() ([]listener, bool) {
	return []listener{{8080, "tcp", "web-1", true}}, true
}

func (*simulated) listening() []listener {
	return []listener{{22, "tcp", "sshd", false}, {80, "tcp", "nginx", false}, {3000, "tcp", "node", false},
		{4000, "tcp", "nyra-server", false}, {8080, "tcp", "docker-proxy", true}}
}

func (s *simulated) snapshot() (saved, error) {
	return saved{s.on, map[string][]byte{"rules": []byte(strings.Join(s.lines, "\n"))}}, nil
}

func (s *simulated) restore(before saved) error {
	s.on, s.lines = before.Active, nil
	if text := string(before.Files["rules"]); text != "" {
		s.lines = strings.Split(text, "\n")
	}
	return nil
}
