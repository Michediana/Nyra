package firewall

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"nyra/agent/internal/system"
)

const (
	dockerUnit     = "nyra-firewall-docker.service"
	dockerUnitPath = "/etc/systemd/system/" + dockerUnit
)

func dockerRules() string { return filepath.Join(system.Home(), "panel", "firewall-docker.nft") }

// docker dice se c'è Docker e se c'è nft, che serve a proteggerlo.
func (linux) docker() (installed, ready bool) {
	_, dockerErr := exec.LookPath("docker")
	_, nftErr := exec.LookPath("nft")
	return dockerErr == nil, nftErr == nil
}

func (linux) published() (out []listener, ok bool) {
	stdout, _, err := system.Exec(nil, "docker", "ps", "--format", "{{.Names}}|{{.Ports}}")
	if err != nil {
		return nil, false
	}
	for line := range strings.Lines(stdout) {
		name, ports, _ := strings.Cut(strings.TrimSpace(line), "|")
		out = append(out, parsePublished(name, ports)...)
	}
	return out, true
}

var (
	knownMu      sync.Mutex
	knownBridges []string // gli ultimi letti: Docker può essere fermo
	bridgesFresh bool

	generatedBridge = regexp.MustCompile(`^br-[0-9a-f]{12}$`)
	savedBridge     = regexp.MustCompile(`(?m)^\t\tiifname "([^"*]+)" accept$`)
)

func systemBridges() (out []string) {
	paths, _ := filepath.Glob("/sys/class/net/*/bridge")
	for _, path := range paths {
		out = append(out, filepath.Base(filepath.Dir(path)))
	}
	return out
}

func (linux) bridges() (docker, others []string) {
	knownMu.Lock()
	defer knownMu.Unlock()
	bridgesFresh = false
	if ids, _, err := system.Exec(nil, "docker", "network", "ls", "--quiet", "--no-trunc", "--filter", "driver=bridge"); err == nil {
		args := append([]string{"network", "inspect", "--format", `{{index .Options "com.docker.network.bridge.name"}}`}, strings.Fields(ids)...)
		if names, _, err := system.Exec(nil, "docker", args...); err == nil {
			knownBridges, bridgesFresh = strings.Fields(names), true
		}
	}
	if !bridgesFresh && knownBridges == nil {
		saved, _ := os.ReadFile(dockerRules())
		for _, match := range savedBridge.FindAllStringSubmatch(string(saved), -1) {
			knownBridges = append(knownBridges, match[1])
		}
	}
	for _, name := range knownBridges {
		if name != "docker0" && name != "docker_gwbridge" && !slices.Contains(docker, name) {
			docker = append(docker, name)
		}
	}
	for _, name := range systemBridges() {
		if strings.HasPrefix(name, "br-") && !generatedBridge.MatchString(name) && !slices.Contains(docker, name) {
			others = append(others, name)
		}
	}
	return docker, others
}

func nft(input string) error {
	_, stderr, err := system.Exec([]byte(input), "nft", "-f", "-")
	if text := strings.TrimSpace(stderr); err != nil && text != "" {
		return errors.New("nft: " + text)
	}
	return err
}

func dockerTableLoaded() bool {
	_, _, err := system.Exec(nil, "nft", "list", "table", "inet", "nyra_docker")
	return err == nil
}

// applyDocker carica la tabella e la salva: all'avvio del server la rimette un
// servizio, prima che parta Docker. Con un testo vuoto la toglie.
func (linux) applyDocker(text string) error {
	saved, err := os.ReadFile(dockerRules())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	loaded := dockerTableLoaded()
	if text == "" {
		if loaded {
			if err := nft("delete table " + dockerTableName + "\n"); err != nil {
				return err
			}
		}
		if saved == nil {
			return nil
		}
		_, _, _ = system.Exec(nil, "systemctl", "disable", dockerUnit)
		for _, path := range []string{dockerUnitPath, dockerRules()} {
			if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
		_, _, _ = system.Exec(nil, "systemctl", "daemon-reload")
		return nil
	}
	if loaded && string(saved) == text {
		return nil
	}
	if err := nft(text); err != nil { // tutto o niente: se fallisce resta quella di prima
		return err
	}
	if err := system.WriteAtomic(dockerRules(), []byte(text), 0o600); err != nil {
		return err
	}
	binary, err := exec.LookPath("nft")
	if err != nil {
		return err
	}
	unit := fmt.Sprintf(`# Creato da Nyra: viene riscritto dal pannello.
[Unit]
Description=Regole del firewall per i container Docker (Nyra)
DefaultDependencies=no
After=local-fs.target nftables.service
Before=network-pre.target docker.service
Wants=network-pre.target

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=%s -f %s

[Install]
WantedBy=multi-user.target
`, binary, dockerRules())
	if current, _ := os.ReadFile(dockerUnitPath); string(current) == unit {
		return nil
	}
	if err := system.WriteAtomic(dockerUnitPath, []byte(unit), 0o644); err != nil {
		return err
	}
	for _, args := range [][]string{{"daemon-reload"}, {"enable", dockerUnit}} {
		if _, stderr, err := system.Exec(nil, "systemctl", args...); err != nil {
			return errors.New(strings.TrimSpace(stderr))
		}
	}
	return nil
}

// dockerState riassume ciò da cui dipende la tabella, senza chiederlo al
// firewall o a
// Docker che sono più lenti. settled è false se conviene riprovare comunque.
func (l linux) dockerState() (state string, settled bool) { return l.stateOf(ufwFiles) }

func (l linux) stateOf(files []string) (state string, settled bool) {
	installed, ready := l.docker()
	if !installed || !ready {
		return "none", true
	}
	parts := []string{fmt.Sprint(systemBridges(), dockerTableLoaded())}
	for _, path := range append(slices.Clone(files), settingsFile()) {
		if info, err := os.Stat(path); err == nil {
			parts = append(parts, fmt.Sprint(info.ModTime().UnixNano(), info.Size()))
		}
	}
	knownMu.Lock()
	defer knownMu.Unlock()
	_, err := os.Stat(dockerRules())
	return strings.Join(parts, " "), err != nil || bridgesFresh
}
