package updates

import (
	_ "embed"
	"errors"
	"log"
	"os"
	"slices"
	"strings"
	"time"

	"nyra/agent/internal/packages"
	"nyra/agent/internal/system"
)

// Su RHEL e le sue copie gli aggiornamenti li fa dnf.

//go:embed dnf.sh
var dnfScript string

type dnf struct{ linux }

func (dnf) message() string  { return "" }
func (dnf) manager() string  { return "dnf" }
func (dnf) commands() string { return dnfScript }

// query interroga gli elenchi già scaricati; se non ce ne sono li scarica.
func (dnf) query(args ...string) (string, error) {
	stdout, stderr, err := system.Exec(nil, "dnf", append([]string{"-q", "-C"}, args...)...)
	if err != nil {
		stdout, stderr, err = system.Exec(nil, "dnf", append([]string{"-q"}, args...)...)
	}
	if text := strings.TrimSpace(stderr); err != nil && text != "" {
		err = errors.New(text)
	}
	return stdout, err
}

const dnfPackage = "%{name}|%{arch}|%{evr}\n"

func (d dnf) list() ([]Package, int, error) {
	available, err := d.query("repoquery", "--upgrades", "--latest-limit=1", "--queryformat="+dnfPackage)
	if err != nil {
		return nil, 0, err
	}
	// un kernel nuovo si aggiunge a quello in uso: tra gli aggiornamenti c'è lo stesso
	security, err := d.query("repoquery", "--upgrades", "--security", "--queryformat="+dnfPackage)
	if err != nil {
		return nil, 0, err
	}
	installed, _, err := system.Exec(nil, "rpm", "--query", "--all", "--queryformat", "%{NAME}|%{ARCH}|%|EPOCH?{%{EPOCH}:}|%{VERSION}-%{RELEASE}\n")
	if err != nil {
		return nil, 0, err
	}
	return parseDNF(available, security, installed), 0, nil
}

// parseDNF: le righe sono "nome|architettura|versione". Un pacchetto è di
// sicurezza anche se la correzione era in una versione intermedia.
func parseDNF(available, security, installed string) []Package {
	fixes, versions, out := map[string]bool{}, map[string]string{}, []Package{}
	each := func(text string, use func(name, arch, version string)) {
		for line := range strings.Lines(text) {
			if fields := strings.Split(strings.TrimSpace(line), "|"); len(fields) == 3 {
				use(fields[0], fields[1], strings.TrimPrefix(fields[2], "0:"))
			}
		}
	}
	each(security, func(name, arch, _ string) { fixes[name+"."+arch] = true })
	each(installed, func(name, arch, version string) { versions[name+"."+arch] = version }) // resta l'ultima installata
	seen := map[string]bool{}
	each(available, func(name, arch, version string) {
		id := name + "." + arch
		if seen[id] {
			return
		}
		seen[id] = true
		item := Package{Name: name, Next: version, Security: fixes[id]}
		if current, ok := versions[id]; ok {
			item.Current = &current
		}
		out = append(out, item)
	})
	sortPackages(out)
	return out
}

func (dnf) checked() (latest time.Time) {
	for _, path := range []string{file("checked"), "/var/cache/dnf/last_makecache"} {
		if info, err := os.Stat(path); err == nil && info.ModTime().After(latest) {
			latest = info.ModTime()
		}
	}
	return latest
}

// reboot: "needs-restarting -r" esce con 1 se serve, ed elenca i pacchetti con
// "  * kernel".
func (dnf) reboot() (bool, []string) {
	stdout, _, err := system.Exec(nil, "dnf", "-q", "-C", "needs-restarting", "-r")
	names := []string{}
	for line := range strings.Lines(stdout) {
		if name, found := strings.CutPrefix(strings.TrimSpace(line), "* "); found {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return err != nil && len(names) > 0, slices.Compact(names)
}

func (dnf) installing() bool { return processRunning("dnf", "yum", "rpm") }

// prepare aggiunge ciò che manca nelle installazioni minime.
func (d dnf) prepare() {
	if _, _, err := system.Exec(nil, "dnf", "-q", "-C", "needs-restarting", "--help"); err == nil {
		return
	}
	if _, stderr, err := system.Exec(nil, "dnf", packages.DNFInstall("dnf-command(needs-restarting)")...); err != nil {
		log.Printf("updates: cannot install needs-restarting: %s", strings.TrimSpace(stderr))
	}
}
