package packages

import (
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"

	"nyra/agent/internal/jobs"
)

// Nyra conosce due famiglie di distribuzioni: quelle con apt (Debian e Ubuntu)
// e RHEL con le sue copie, che usano dnf.

// rhelReleases sono le versioni della famiglia RHEL che Nyra copre.
var (
	rhelNames    = []string{"rhel", "almalinux", "rocky"}
	rhelReleases = []string{"9", "10"}
)

func (d distro) rhel() bool {
	return slices.Contains(rhelNames, d.id) && slices.Contains(rhelReleases, d.release())
}

// release è il solo numero principale: "9" per la 9.9.
func (d distro) release() string {
	major, _, _ := strings.Cut(d.version, ".")
	return major
}

// RHEL dice se il server è RHEL, AlmaLinux o Rocky Linux, in una versione coperta.
var RHEL = sync.OnceValue(func() bool { return readDistro().rhel() })

var hasAPT = sync.OnceValue(func() bool {
	_, err := os.Stat("/usr/bin/apt-get")
	return err == nil
})

// Supported dice se i pacchetti di sistema si possono installare da qui.
func Supported() bool { return hasAPT() || RHEL() }

const Unsupported = "questa distribuzione non è supportata: servono Ubuntu, Debian, oppure RHEL, AlmaLinux o Rocky Linux 9 e 10"

// InstallSteps installa dei pacchetti di sistema; i nomi cambiano tra le due famiglie.
func InstallSteps(debian, rhel []string) []jobs.Step {
	if RHEL() {
		return []jobs.Step{{Label: "dnf install " + strings.Join(rhel, " "), Binary: "dnf", Args: DNFInstall(rhel...)}}
	}
	return []jobs.Step{
		{Label: "apt-get update", Binary: "apt-get", Args: []string{"update"}, AllowFailure: true},
		{Label: "apt-get install " + strings.Join(debian, " "), Binary: "apt-get",
			Args: append([]string{"-o", "DPkg::Lock::Timeout=300", "install", "-y", "--no-install-recommends"}, debian...)},
	}
}

// DNFInstall sono gli argomenti di dnf. Aspetta da sé se è già in uso.
func DNFInstall(names ...string) []string {
	return append([]string{"-y", "--setopt=install_weak_deps=False", "install"}, names...)
}

// Has dice se un comando c'è.
func Has(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}
