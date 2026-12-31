package sites

import (
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"nyra/agent/internal/selinux"
	"nyra/agent/internal/stack"
	"nyra/agent/internal/system"
)

//go:embed jail.sh
var jailScript string

func jailDir(account string) string   { return filepath.Join(system.Home(), "jail", account) }
func (r *record) jailService() string { return "nyra-jail-" + r.User + ".service" }
func (r *record) jailUnit() string    { return "/etc/systemd/system/" + r.jailService() }
func cliDir(account string) string    { return filepath.Join(sshDir(account), "cli") }

// startJail prepara la gabbia con un servizio, così torna a ogni avvio del
// server anche senza l'agent.
func (r *record) startJail() error {
	// jail.sh le monta: devono esistere anche se non c'è ancora nessuna app
	for _, dir := range []string{"server", "data/node"} {
		if err := os.MkdirAll(filepath.Join(system.Home(), dir), 0o755); err != nil {
			return err
		}
	}
	script := filepath.Join(system.Home(), "panel", "ssh", "jail.sh")
	if err := system.WriteAtomic(script, []byte(strings.ReplaceAll(jailScript, "\r\n", "\n")), 0o755); err != nil {
		return err
	}
	args := strings.Join([]string{jailDir(r.User), r.User, r.Domain, r.Root, siteData(r.User), cliDir(r.User), system.Home()}, " ")
	unit := fmt.Sprintf(`# Creato da Nyra: viene riscritto dal pannello.
[Unit]
Description=Ambiente SSH di %[1]s (Nyra)
After=local-fs.target
Before=%[2]s
RequiresMountsFor=%[3]s

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=/bin/sh %[4]s up %[5]s
ExecStop=/bin/sh %[4]s down %[5]s

[Install]
WantedBy=multi-user.target
`, r.Domain, sshdUnit, system.Home(), script, args)
	previous, err := os.ReadFile(r.jailUnit())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if string(previous) == unit && systemctl("is-active", "--quiet", r.jailService()) == nil {
		return nil // riavviarla chiuderebbe le sessioni aperte
	}
	if err := system.WriteAtomic(r.jailUnit(), []byte(unit), 0o644); err != nil {
		return err
	}
	if err := errors.Join(systemctl("daemon-reload"), systemctl("enable", r.jailService())); err != nil {
		return err
	}
	if err := systemctl("restart", r.jailService()); err != nil {
		_, log, _ := system.Exec(nil, "journalctl", "--no-pager", "-o", "cat", "-n", "5", "-u", r.jailService())
		return fmt.Errorf("l'ambiente SSH del sito non si avvia: %w\n%s", err, strings.TrimSpace(log))
	}
	return nil
}

func (r *record) stopJail() error {
	if !exists(r.jailUnit()) {
		return nil
	}
	return errors.Join(systemctl("disable", "--now", r.jailService()), remove(r.jailUnit()), systemctl("daemon-reload"))
}

// syncCLI prepara i comandi php, composer, node, mysql e psql per la riga di comando, con le
// versioni del sito o, se non ne usa, le più recenti: servono all'accesso SSH,
// agli script di deploy, al cron e ai servizi di Laravel. La cartella è montata
// nella gabbia: le modifiche valgono subito, anche per le sessioni aperte.
func (r *record) syncCLI() error {
	if len(r.SSHKeys) == 0 && !r.hasGit() && !r.Laravel.active() && !r.hasCron() {
		return nil
	}
	return r.writeCLI()
}

func (r *record) writeCLI() error {
	php, node, err := []string{}, []string{}, error(nil)
	if php, err = stack.Series(r.phpApp()); err != nil {
		return err
	}
	if node, err = stack.Series("node"); err != nil {
		return err
	}
	bin := filepath.Join(cliDir(r.User), "bin")
	if !exists(bin) {
		// i servizi avviano i programmi da qui, tra le cartelle delle chiavi SSH
		if err := errors.Join(os.MkdirAll(bin, 0o755), selinux.Relabel(cliDir(r.User))); err != nil {
			return err
		}
	}
	wanted := []string{}
	add := func(name string, write func(path string) error) error {
		wanted = append(wanted, name)
		return write(filepath.Join(bin, name))
	}
	link := func(target string) func(string) error {
		return func(path string) error {
			if current, err := os.Readlink(path); err == nil && current == target {
				return nil
			}
			temporary := path + ".new"
			return errors.Join(remove(temporary), os.Symlink(target, temporary), os.Rename(temporary, path))
		}
	}
	for index, series := range php {
		instance, err := stack.Installed(r.phpApp(), series)
		if err != nil {
			return err
		}
		script, ini, err := phpCLI(instance, series)
		if err != nil {
			return err
		}
		folder := filepath.Join(cliDir(r.User), "php", series)
		if err := os.MkdirAll(folder, 0o755); err != nil {
			return err
		}
		if err := system.WriteAtomic(filepath.Join(folder, "php.ini"), ini, 0o644); err != nil {
			return err
		}
		if err := add("php"+series, func(path string) error { return system.WriteAtomic(path, script, 0o755) }); err != nil {
			return err
		}
		if r.Kind == "php" && *r.PHPVersion == series || r.Kind != "php" && index == 0 {
			if err := add("php", link("php"+series)); err != nil {
				return err
			}
			// un collegamento al file e non uno script: così vale anche "php8.3 $(command -v composer)"
			composer, _, err := instance.ComposerFor()
			if err != nil {
				return err
			}
			if composer != "" {
				if err := add("composer", link(composer)); err != nil {
					return err
				}
			}
			if program := stack.WPCLI(); program != "" && r.Kind == "php" {
				if err := add("wp", link(program)); err != nil {
					return err
				}
			}
			// se lo trova, "octane:install" non ne scarica una copia nel sito
			if r.usesFrankenPHP() {
				if err := add("frankenphp", link(instance.FrankenPHPServer())); err != nil {
					return err
				}
			}
		}
	}
	for index, series := range node {
		if r.Kind == "node" && *r.NodeVersion != series || r.Kind != "node" && index != 0 {
			continue
		}
		instance, err := stack.Installed("node", series)
		if err != nil {
			return err
		}
		for _, name := range []string{"node", "npm", "npx", "corepack"} {
			if program := instance.Program("bin/" + name); exists(program) {
				if err := add(name, link(program)); err != nil {
					return err
				}
			}
		}
	}
	if err := addDatabaseClients(add); err != nil {
		return err
	}
	entries, err := os.ReadDir(bin)
	if err != nil {
		return err
	}
	for _, entry := range entries { // di versioni che non ci sono più
		if !slices.Contains(wanted, entry.Name()) {
			if err := os.Remove(filepath.Join(bin, entry.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

// phpCLI: la configurazione passa dall'ambiente, così vale anche per i processi
// che PHP avvia da sé (Composer lo fa).
func phpCLI(instance *stack.Instance, series string) (script, ini []byte, err error) {
	if ini, err = os.ReadFile(instance.Config("php.ini")); err != nil {
		return nil, nil, err
	}
	ini = phpCLISettings(ini)
	script = fmt.Appendf(nil, `#!/bin/sh
export PHPRC=%s PHP_INI_SCAN_DIR=%s
exec %s "$@"
`, filepath.Join(system.Home(), "cli", "php", series), instance.PHPScanDir(), instance.PHPProgram())
	return script, ini, nil
}

// Come nei pacchetti di Debian il limite di memoria serve alle pagine, non ai
// comandi. Lo stesso vale per le funzioni disattivate: proteggono dal codice
// raggiungibile dal web, mentre chi arriva qui ha già una shell, e Composer senza
// proc_open non funziona.
const phpCLIDefaults = `
; --- Aggiunto da Nyra per la riga di comando
memory_limit = -1
disable_functions =
`

var phpConditional = regexp.MustCompile(`(?im)^[ \t]*\["?(?:PATH|HOST)[ \t]*=`)

// phpCLISettings aggiunge i valori in fondo, perché vince l'ultimo, ma prima delle
// sezioni [PATH=…] e [HOST=…]: ciò che le segue vale solo per quegli indirizzi, e
// nemmeno un titolo come [PHP] le chiude.
func phpCLISettings(ini []byte) []byte {
	end := len(ini)
	if at := phpConditional.FindIndex(ini); at != nil {
		end = at[0]
	}
	return slices.Concat(ini[:end], []byte(phpCLIDefaults), ini[end:])
}

// addDatabaseClients: servono ad esempio a "wp db export".
func addDatabaseClients(add func(string, func(string) error) error) error {
	for _, app := range []string{"mariadb", "mysql"} {
		installed, err := stack.Series(app)
		if err != nil {
			return err
		}
		if len(installed) == 0 {
			continue
		}
		instance, err := stack.Installed(app, installed[0])
		if err != nil {
			return err
		}
		for name, candidates := range map[string][]string{
			"mysql":     {"mariadb", "mysql"},
			"mysqldump": {"mariadb-dump", "mysqldump"},
		} {
			for _, candidate := range candidates {
				if program := instance.Client(candidate); exists(program) {
					// non un symlink: MariaDB, chiamato mysql, avvisa ogni volta che è un vecchio nome
					script := fmt.Appendf(nil, "#!/bin/sh\nexec %s \"$@\"\n", program)
					if err := add(name, func(path string) error { return system.WriteAtomic(path, script, 0o755) }); err != nil {
						return err
					}
					break
				}
			}
		}
		break
	}
	installed, err := stack.Series("postgresql")
	if err != nil || len(installed) == 0 {
		return err
	}
	instance, err := stack.Installed("postgresql", installed[0])
	if err != nil {
		return err
	}
	for _, name := range []string{"psql", "pg_dump", "pg_restore"} {
		// copiati e non collegati: sono script che indicano il programma per intero
		script, err := os.ReadFile(instance.Client(name))
		if err != nil {
			return err
		}
		if err := add(name, func(path string) error { return system.WriteAtomic(path, script, 0o755) }); err != nil {
			return err
		}
	}
	return nil
}
