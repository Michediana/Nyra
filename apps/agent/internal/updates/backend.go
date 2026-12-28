package updates

import (
	_ "embed"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"nyra/agent/internal/system"
)

//go:embed update.sh
var script string

const scope = "nyra-system-update.scope"

type linux struct{}

func (linux) message() string {
	if runtime.GOOS == "linux" {
		if _, err := os.Stat("/usr/bin/apt-get"); err == nil {
			return ""
		}
	}
	return "gli aggiornamenti di sistema si gestiscono solo su Ubuntu e Debian"
}

func (linux) simulate() (string, error) {
	stdout, stderr, err := system.Exec(nil, "apt-get", "-s", "--with-new-pkgs", "upgrade")
	if text := strings.TrimSpace(stderr); err != nil && text != "" {
		err = errors.New(text)
	}
	return stdout, err
}

// checked: gli elenchi li aggiorna anche il sistema, una volta al giorno.
func (linux) checked() (latest time.Time) {
	for _, path := range []string{file("checked"), "/var/lib/apt/periodic/update-success-stamp"} {
		if info, err := os.Stat(path); err == nil && info.ModTime().After(latest) {
			latest = info.ModTime()
		}
	}
	return latest
}

func (linux) reboot() (bool, []string) {
	if _, err := os.Stat("/run/reboot-required"); err != nil {
		return false, []string{}
	}
	content, _ := os.ReadFile("/run/reboot-required.pkgs")
	names := strings.Fields(string(content))
	slices.Sort(names)
	return true, append([]string{}, slices.Compact(names)...)
}

// restart lascia il tempo di rispondere al pannello.
func (linux) restart() error {
	_, stderr, err := system.Exec(nil, "systemd-run", "--quiet", "--collect", "--on-active=1", "--timer-property=AccuracySec=100ms", "systemctl", "reboot")
	if text := strings.TrimSpace(stderr); err != nil && text != "" {
		return errors.New(text)
	}
	return err
}

func (linux) installing() bool {
	files, _ := filepath.Glob("/proc/[0-9]*/comm")
	return slices.ContainsFunc(files, func(path string) bool {
		name, _ := os.ReadFile(path)
		return slices.Contains([]string{"dpkg", "apt", "apt-get"}, strings.TrimSpace(string(name)))
	})
}

// start usa uno scope e non un servizio: needrestart, che dopo un aggiornamento
// riavvia i servizi con librerie vecchie, potrebbe riavviare anche questo.
func (linux) start(kind string, log *os.File, done func(int)) error {
	cmd := exec.Command("systemd-run", "--quiet", "--scope", "--collect", "--unit="+scope,
		"bash", "-c", script, "nyra-update", kind, dir(), log.Name())
	cmd.Dir = "/"
	cmd.Env = append(os.Environ(), "DEBIAN_FRONTEND=noninteractive", "LC_ALL=C.UTF-8")
	cmd.Stdout, cmd.Stderr = log, log // un file, non una pipe: resta se l'agent si ferma
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() {
		_ = cmd.Wait()
		done(cmd.ProcessState.ExitCode())
	}()
	return nil
}

func (linux) running() bool {
	stdout, _, _ := system.Exec(nil, "systemctl", "is-active", scope)
	return slices.Contains([]string{"active", "activating", "deactivating"}, strings.TrimSpace(stdout))
}

// simulated serve a sviluppare l'interfaccia.
type simulated struct {
	updated bool
	at      time.Time
}

func (*simulated) message() string  { return "" }
func (*simulated) installing() bool { return false }
func (*simulated) running() bool    { return false }
func (s *simulated) checked() time.Time {
	return s.at
}

func (s *simulated) simulate() (string, error) {
	if s.updated {
		return "0 upgraded, 0 newly installed, 0 to remove and 1 not upgraded.\n", nil
	}
	return `2 upgraded, 1 newly installed, 0 to remove and 1 not upgraded.
Inst curl [8.18.0-1ubuntu2] (8.18.0-1ubuntu2.1 Ubuntu:26.04/resolute-updates [amd64])
Inst libssl3t64 [3.5.5-1ubuntu3] (3.5.5-1ubuntu3.2 Ubuntu:26.04/resolute-updates, Ubuntu:26.04/resolute-security [amd64])
Inst linux-image-7.0.0-60-generic (7.0.0-60.60 Ubuntu:26.04/resolute-updates [amd64])
`, nil
}

func (s *simulated) reboot() (bool, []string) {
	if s.updated {
		return true, []string{"linux-image-7.0.0-60-generic"}
	}
	return false, []string{}
}

func (s *simulated) restart() error {
	s.updated = false
	return nil
}

func (s *simulated) start(kind string, log *os.File, done func(int)) error {
	if _, err := log.WriteString("==> simulazione: " + kind + "\n"); err != nil {
		return err
	}
	go func() {
		time.Sleep(300 * time.Millisecond)
		mu.Lock()
		s.at = time.Now()
		s.updated = s.updated || kind == "install"
		_ = system.WriteAtomic(file("exit"), []byte("0"), 0o600)
		mu.Unlock()
		done(0)
	}()
	return nil
}
