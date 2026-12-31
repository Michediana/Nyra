// Package selinux dà le etichette ai file di Nyra dove SELinux è acceso, come su
// RHEL. I programmi di Nyra girano senza un profilo loro: a separarli sono gli
// utenti e i limiti di systemd. SELinux resta attivo e continua a proteggere il
// resto del server.
package selinux

import (
	_ "embed"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"nyra/agent/internal/system"
)

//go:embed nyra.cil
var module string

// Enabled dice se SELinux è acceso, anche se si limita ad avvisare.
func Enabled() bool {
	_, err := os.Stat("/sys/fs/selinux/enforce")
	return err == nil
}

// Prepare installa le etichette la prima volta, o se sono cambiate: ci vogliono
// alcuni secondi, dopo non fa niente.
func Prepare() error {
	if !Enabled() {
		return nil
	}
	home := system.Home()
	content := strings.ReplaceAll(strings.ReplaceAll(module, "\r\n", "\n"), "@HOME@", regexp.QuoteMeta(home))
	file := filepath.Join(home, "panel", "nyra.cil")
	if current, err := os.ReadFile(file); err == nil && string(current) == content {
		return nil
	}
	for _, dir := range []string{"server", "data", "logs", "panel/ssh", "panel/sftp"} {
		if err := os.MkdirAll(filepath.Join(home, dir), 0o755); err != nil {
			return err
		}
	}
	// il nome del modulo è quello del file
	temporary, err := os.MkdirTemp("", "nyra-selinux-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temporary)
	source := filepath.Join(temporary, "nyra.cil")
	if err := os.WriteFile(source, []byte(content), 0o600); err != nil {
		return err
	}
	for _, args := range [][]string{{"semodule", "-i", source}, {"restorecon", "-R", "-F", home}} {
		if _, stderr, err := system.Exec(nil, args[0], args[1:]...); err != nil {
			return errors.Join(err, errors.New(strings.TrimSpace(stderr)))
		}
	}
	return system.WriteAtomic(file, []byte(content), 0o644)
}

// Relabel dà a una cartella nuova la sua etichetta, quando non è quella della
// cartella in cui nasce. Ciò che vi si crea dopo la prende da lei.
func Relabel(path string) error {
	if !Enabled() {
		return nil
	}
	if _, stderr, err := system.Exec(nil, "restorecon", "-R", "-F", path); err != nil {
		return errors.Join(err, errors.New(strings.TrimSpace(stderr)))
	}
	return nil
}

// ExecStart è l'avvio di un programma del sistema, come Apache, che SELinux
// chiuderebbe nel profilo di quel programma, da cui i file dei siti non si
// raggiungono. Lo avvia sh, che può entrare nel profilo dei servizi senza limiti;
// l'argomento non può contenere apostrofi.
func ExecStart(command string) string {
	if !Enabled() {
		return "ExecStart=" + command + "\n"
	}
	return "SELinuxContext=system_u:system_r:unconfined_service_t:s0\nExecStart=/bin/sh -c 'exec " + command + "'\n"
}
