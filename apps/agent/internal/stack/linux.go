package stack

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"nyra/agent/internal/jobs"
	"nyra/agent/internal/packages"
	"nyra/agent/internal/system"
)

// linux installa davvero, con apt per la verifica dei pacchetti e systemd per i
// servizi. Il nome del file non è *_linux.go: compila ovunque.
type linux struct{}

func (linux) message() string { return "" }

func (linux) versions(app *recipe) ([]Version, error) {
	return app.versions(packages.Distro())
}

// record è ciò che Nyra ricorda di un'istanza. Resta anche dopo una rimozione
// che conserva i dati, perché dice quale versione li ha scritti.
type record struct {
	Version string `json:"version"`
	Port    int    `json:"port"`
	// Extensions sono quelle aggiunte a PHP
	Extensions []string `json:"extensions,omitempty"`
}

func (linux) instances() ([]Instance, error) {
	out := []Instance{}
	for _, app := range recipes {
		files, err := filepath.Glob(place(app, "*", 0).record())
		if err != nil {
			return nil, err
		}
		for _, file := range files {
			instance, err := load(app, filepath.Base(filepath.Dir(file)))
			if err != nil {
				return nil, err
			}
			if instance == nil { // rimossa nel frattempo
				continue
			}
			out = append(out, *instance)
		}
	}
	withHealth(out)
	slices.SortFunc(out, func(a, b Instance) int {
		if a.App != b.App {
			return strings.Compare(a.App, b.App)
		}
		return compare(b.Series, a.Series)
	})
	return out, nil
}

func serviceState(service string) string {
	// is-active esce con errore se il servizio è fermo, ma stampa lo stato
	stdout, _, _ := system.Exec(nil, "systemctl", "is-active", service)
	state := strings.TrimSpace(stdout)
	if !slices.Contains([]string{"active", "inactive", "failed"}, state) {
		return "unknown"
	}
	return state
}

func (linux) service(instance Instance, action string) error {
	_, stderr, err := system.Exec(nil, "systemctl", action, pathsOf(instance).service())
	if text := strings.TrimSpace(stderr); err != nil && text != "" {
		return errors.New(text)
	}
	return err
}

func (l linux) install(app *recipe, version Version) (plan, error) {
	all, err := l.instances()
	if err != nil {
		return plan{}, err
	}
	port, err := choosePort(app, version.Series, all)
	if err != nil {
		return plan{}, err
	}
	p := place(app, version.Series, port)
	extensions := []string{} // di un'installazione precedente, se ci sono ancora
	for _, instance := range all {
		if instance.App == app.ID && instance.Series == version.Series {
			extensions = slices.DeleteFunc(instance.Extensions, func(name string) bool { return !slices.Contains(version.extensions, name) })
		}
	}
	download, clean, err := prepare(app, p, version, extensions)
	if err != nil {
		return plan{}, err
	}
	created, started := false, false // da annullare se qualcosa va storto
	steps := append(download,
		step("preparo utente, cartelle e configurazione", func(logLine func(string)) error {
			started = true
			if app.unit == nil { // niente utente né log: è solo un programma
				if err := os.MkdirAll(p.data(), 0o755); err != nil {
					return err
				}
			} else if err := folders(app, p); err != nil {
				return err
			}
			if err := os.MkdirAll(p.etc(), 0o755); err != nil {
				return err
			}
			if err := activate(p, version.Version); err != nil {
				return err
			}
			files := map[string]string{}
			if app.config != nil {
				var err error
				if files, err = app.config(p); err != nil {
					return err
				}
			}
			for name, content := range files {
				// una configurazione già presente può contenere modifiche dell'utente
				if _, err := os.Stat(p.config(name)); err == nil {
					logLine("conservo la configurazione esistente: " + p.config(name))
				} else if err := writeConfig(app, p, name, content); err != nil {
					return err
				}
				if app.secret == name {
					logLine("la password è in " + p.config(name))
				}
			}
			if app.prepare != nil {
				return app.prepare(p)
			}
			return nil
		}))
	if app.initialize != nil {
		steps = append(steps, step("inizializzo i dati in "+p.data(), func(logLine func(string)) error {
			if app.initialized(p) {
				logLine("ritrovati i dati di un'installazione precedente: li riuso")
				return nil
			}
			created = true
			return execute(logLine, "", app.initialize(p)...)
		}))
	}
	if app.unit != nil {
		steps = append(steps, step("avvio "+p.service(), func(logLine func(string)) error {
			if port != 0 {
				logLine(fmt.Sprintf("porta %d", port))
			}
			if err := system.WriteAtomic(p.unit(), []byte(app.unit(p)), 0o644); err != nil {
				return err
			}
			if err := rotateLogs(app, p); err != nil {
				return err
			}
			if err := execute(logLine, "", "systemctl", "daemon-reload"); err != nil {
				return err
			}
			if err := execute(logLine, "", "systemctl", "enable", p.service()); err != nil {
				return err
			}
			if app == nginx {
				// anche per la verifica serve la cartella di /run; poi la rifà systemd
				if err := os.MkdirAll(p.runtime(), 0o755); err != nil {
					return err
				}
				FirstStart(newInstance(app, version.Version, port), logLine)
				if err := os.RemoveAll(p.runtime()); err != nil {
					return err
				}
			}
			if err := run(p, logLine); err != nil {
				return err
			}
			if created || app.migrate == nil {
				return nil
			}
			return execute(logLine, "", app.migrate(p)...)
		}))
	}
	steps = append(steps, step("registro l'installazione", func(func(string)) error { return save(p, version.Version, extensions) }))
	if app.Category == "php" {
		steps = append(steps, composerStep(l))
	}
	return plan{steps, clean, func(err error) {
		clean()
		if err == nil || !started {
			return
		}
		uninstall(p)
		if created { // dati incompleti di un'installazione mai riuscita
			for _, dir := range []string{p.data(), p.logs(), p.etc()} {
				os.RemoveAll(dir)
			}
		}
	}}, nil
}

func (linux) modules(instance Instance) ([]string, error) {
	modules, problems, err := phpModules(pathsOf(instance))
	if err != nil {
		return nil, errors.New(strings.Join(problems, "\n"))
	}
	return modules, nil
}

func (linux) upgrade(app *recipe, from Instance, to Version, copyData bool, extensions []string) (plan, error) {
	p := pathsOf(from)
	copyData = copyData && app.Category == "database"
	if copyData {
		if err := roomForCopy(p); err != nil {
			return plan{}, err
		}
	}
	download, clean, err := prepare(app, p, to, extensions)
	if err != nil {
		return plan{}, err
	}
	switched, copied := false, false
	// activateNew passa al programma nuovo; un PHP deve anche caricare le estensioni
	activateNew := func(before []string) error {
		if err := activate(p, to.Version); err != nil || app.extensions == nil {
			return err
		}
		return loads(p, before)
	}
	label := "passo alla versione " + to.Version
	if from.Version == to.Version {
		label = "attivo le estensioni"
	}
	var before []string // i problemi che PHP aveva già
	if app.extensions != nil {
		download = append([]jobs.Step{step("controllo "+from.Name, func(func(string)) error {
			_, before, _ = phpModules(p)
			return nil
		})}, download...)
	}
	steps := append(download,
		step(label, func(logLine func(string)) error {
			switched = true
			if app.unit == nil {
				return activateNew(before)
			}
			if err := execute(logLine, "", "systemctl", "stop", p.service()); err != nil {
				return err
			}
			if copyData {
				logLine("copio i dati in " + p.dataCopy())
				if err := copyFolder(logLine, p.data(), p.dataCopy()); err != nil {
					return err
				}
				copied = true
			}
			if err := activateNew(before); err != nil {
				return err
			}
			if err := run(p, logLine); err != nil {
				return err
			}
			if app.migrate == nil {
				return nil
			}
			return execute(logLine, "", app.migrate(p)...)
		}),
		step("registro l'aggiornamento", func(func(string)) error { return save(p, to.Version, extensions) }),
	)
	if app.unit == nil {
		steps = append(steps, step("riavvio i siti che lo usano", func(logLine func(string)) error {
			Upgraded(app.ID, from.Series, logLine)
			return nil
		}))
	}
	return plan{steps, clean, func(err error) {
		defer func() { clean() }()
		if err == nil {
			if from.Version != to.Version {
				os.RemoveAll(p.release(from.Version))
			}
			if copied {
				os.RemoveAll(p.dataCopy())
			}
			return
		}
		if switched { // torna alla versione che funzionava
			if app.unit != nil {
				system.Exec(nil, "systemctl", "stop", p.service())
			}
			if copied {
				if err := restoreCopy(p); err != nil {
					log.Printf("cannot restore the data of %s, the copy is in %s: %v", from.Name, p.dataCopy(), err)
				}
			}
		}
		if from.Version != to.Version {
			if switched {
				activate(p, from.Version)
			}
			os.RemoveAll(p.release(to.Version))
		} else if err := restorePrevious(p, from.Version); err != nil {
			log.Printf("cannot restore %s, the program is in %s: %v", from.Name, p.previous(), err)
			clean = func() {} // l'unica copia buona
		}
		if switched && app.unit != nil {
			system.Exec(nil, "systemctl", "start", p.service())
		}
	}}, nil
}

// restorePrevious rimette il programma sostituito da uno della stessa versione,
// se si era arrivati a sostituirlo.
func restorePrevious(p paths, version string) error {
	if _, err := os.Lstat(p.previous()); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return errors.Join(os.RemoveAll(p.release(version)), os.Rename(p.previous(), p.release(version)))
}

// roomForCopy controlla prima di fermare il servizio che i dati si possano copiare.
func roomForCopy(p paths) error {
	if _, err := os.Lstat(p.dataCopy()); err == nil {
		return fmt.Errorf("un aggiornamento interrotto ha lasciato una copia dei dati in %s: se il database funziona eliminala, poi riprova", p.dataCopy())
	}
	// il codice di uscita non conta: il database può eliminare file durante la lettura
	stdout, stderr, _ := system.Exec(nil, "du", "-s", "--block-size=1", p.data())
	size, _, _ := strings.Cut(stdout, "\t")
	needed, err := strconv.ParseInt(size, 10, 64)
	if err != nil {
		return fmt.Errorf("du: %s", strings.TrimSpace(stderr))
	}
	free, err := system.FreeBytes(filepath.Dir(p.data()))
	if err != nil {
		return err
	}
	needed += 512 << 20 // resta libero
	if free < needed {
		return fmt.Errorf("per copiare i dati servono %d MB liberi e ce ne sono %d: libera spazio oppure aggiorna senza copia",
			needed>>20, free>>20)
	}
	return nil
}

// copyFolder lascia target solo se è completa.
func copyFolder(logLine func(string), source, target string) error {
	partial := target + ".partial"
	if err := os.RemoveAll(partial); err != nil {
		return err
	}
	// dove il filesystem lo permette (btrfs, XFS) la copia è immediata
	if err := execute(logLine, "", "cp", "-a", "--reflink=auto", source, partial); err != nil {
		os.RemoveAll(partial)
		return err
	}
	return os.Rename(partial, target)
}

// restoreCopy rimette i dati copiati prima dell'aggiornamento.
func restoreCopy(p paths) error {
	failed := p.dataCopy() + ".failed"
	if err := os.RemoveAll(failed); err != nil {
		return err
	}
	if err := os.Rename(p.data(), failed); err != nil {
		return err
	}
	if err := os.Rename(p.dataCopy(), p.data()); err != nil {
		return errors.Join(err, os.Rename(failed, p.data()))
	}
	return os.RemoveAll(failed)
}

func (linux) remove(app *recipe, instance Instance, deleteData bool) (plan, error) {
	p := pathsOf(instance)
	var steps []jobs.Step
	if app.unit == nil {
		// senza pacchetti globali non resta niente da conservare
		entries, err := os.ReadDir(p.data())
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return plan{}, err
		}
		deleteData = deleteData || len(entries) == 0
	}
	if instance.Installed {
		if app.unit != nil {
			steps = append(steps,
				jobs.Step{Label: "fermo " + p.service(), Binary: "systemctl", Args: []string{"disable", "--now", p.service()}})
		}
		steps = append(steps,
			step("rimuovo il programma", func(func(string)) error { return uninstall(p) }))
	}
	if deleteData {
		steps = append(steps, step("elimino dati, log e configurazione", func(logLine func(string)) error {
			// etc per ultima: finché c'è, l'istanza resta visibile e si può riprovare
			for _, dir := range []string{p.data(), p.dataCopy(), p.logs(), p.etc()} {
				logLine(dir)
				if err := os.RemoveAll(dir); err != nil {
					return err
				}
			}
			return nil
		}))
	} else {
		steps = append(steps, step("conservo i dati", func(logLine func(string)) error {
			logLine(p.data())
			return nil
		}))
	}
	return plan{steps: steps}, nil
}

func uninstall(p paths) error {
	system.Exec(nil, "systemctl", "disable", "--now", p.service())
	if err := os.Remove(p.unit()); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.Remove(logrotateFile(p)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	system.Exec(nil, "systemctl", "daemon-reload")
	system.Exec(nil, "systemctl", "reset-failed", p.service())
	return os.RemoveAll(p.server())
}

// prepare restituisce i passi che portano il programma in p.release(version).
// Un programma già presente con quella versione resta in p.previous() fino a clean.
func prepare(app *recipe, p paths, wanted Version, extensions []string) (steps []jobs.Step, clean func(), err error) {
	version, from := wanted.Version, wanted.source
	_, codename := packages.Distro()
	dir, err := os.MkdirTemp("", "nyra-stack-")
	if err != nil {
		return nil, nil, err
	}
	partial := p.release("." + filepath.Base(dir)) // nome casuale, come dir
	clean = func() {
		os.RemoveAll(dir)
		os.RemoveAll(partial)
		os.RemoveAll(p.previous())
	}
	debs := filepath.Join(dir, "debs")
	if err := os.Mkdir(debs, 0o700); err != nil {
		clean()
		return nil, nil, err
	}
	needs := &rpmNeeds{}
	if len(from.files) > 0 {
		steps = []jobs.Step{signedFiles(app, version, from, dir, debs)}
	} else if packages.RHEL() {
		steps = rpmPackages(app, wanted, extensions, dir, debs, needs)
	} else if steps, err = aptPackages(app, wanted, extensions, codename, dir, debs); err != nil {
		clean()
		return nil, nil, err
	}
	return append(steps,
		step("estraggo in "+p.release(version), func(logLine func(string)) error {
			if err := os.RemoveAll(partial); err != nil {
				return err
			}
			if err := os.MkdirAll(partial, 0o755); err != nil {
				return err
			}
			files, err := filepath.Glob(filepath.Join(debs, "*"))
			if err != nil {
				return err
			}
			for _, file := range files {
				if strings.HasSuffix(file, ".rpm") {
					if err := extractRPM(file, partial, logLine); err != nil {
						return err
					}
					continue
				}
				extract := command{"dpkg-deb", "-x", file, partial}
				if strings.HasSuffix(file, ".tar.gz") {
					extract = command{"tar", "--no-same-owner", "--strip-components=1", "-C", partial, "-xzf", file}
				}
				if err := execute(logLine, "", extract...); err != nil {
					return err
				}
			}
			if app.arrange != nil {
				if err := app.arrange(partial, p); err != nil {
					return err
				}
			}
			return nil
		}),
		step("installo le librerie di sistema necessarie", func(logLine func(string)) error {
			if packages.RHEL() {
				return rpmLibraries(app, *needs, dir, partial, logLine)
			}
			return libraries(app, debs, partial, logLine)
		}),
		step("attivo il programma", func(func(string)) error {
			if err := dropSetuid(partial); err != nil {
				return err
			}
			if err := os.RemoveAll(p.previous()); err != nil {
				return err
			}
			if err := os.Rename(p.release(version), p.previous()); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			return os.Rename(partial, p.release(version))
		}),
	), clean, nil
}

// aptPackages scarica in debs i pacchetti da un repository: apt verifica firma e
// hash usando solo la chiave dell'app e una configurazione propria, in dir,
// senza toccare i repository del sistema.
func aptPackages(app *recipe, wanted Version, extensions []string, codename, dir, debs string) ([]jobs.Step, error) {
	version, from := wanted.Version, wanted.source
	key, list := filepath.Join(dir, "key.asc"), filepath.Join(dir, "sources.list")
	line := fmt.Sprintf("deb [arch=%s signed-by=%s] %s %s %s\n", runtime.GOARCH, key, from.url, cmp.Or(from.suite, codename), from.component)
	var err error
	for _, folder := range []string{"parts", "lists/partial", "cache/archives/partial"} {
		err = errors.Join(err, os.MkdirAll(filepath.Join(dir, folder), 0o700))
	}
	err = errors.Join(err, os.WriteFile(key, from.key, 0o600), os.WriteFile(list, []byte(line), 0o600),
		os.WriteFile(filepath.Join(dir, "status"), nil, 0o600))
	if err != nil {
		return nil, err
	}
	options := aptOptions(dir)
	apt := func(args ...string) command { return append(append(command{"apt-get"}, options...), args...) }

	return []jobs.Step{
		step("leggo il repository ufficiale di "+app.Name+" "+version, func(logLine func(string)) error {
			logLine(from.url)
			return execute(logLine, "", apt("update")...)
		}),
		step("scarico e verifico i pacchetti", func(logLine func(string)) error {
			stdout, stderr, err := system.Exec(nil, "apt-cache", append(slices.Clone(options), "pkgnames")...)
			if err != nil {
				return errors.New(strings.TrimSpace(stderr))
			}
			names, wantedNames, all := []string{}, app.packages(wanted.Series), strings.Fields(stdout)
			for _, name := range all {
				if wantedNames.MatchString(name) {
					names = append(names, name)
				}
			}
			if len(names) == 0 {
				return errors.New("il repository non contiene i pacchetti attesi")
			}
			if len(extensions) > 0 {
				prefix := app.extensions(wanted.Series)
				for _, extension := range extensions {
					if !slices.Contains(all, prefix+extension) {
						return fmt.Errorf("il repository non pubblica più l'estensione %s: toglila da quelle di %s e riprova", extension, app.Name)
					}
					names = append(names, prefix+extension)
				}
				if names, err = withExtensions(options, names, prefix); err != nil {
					return err
				}
			}
			if app.follow != nil {
				if names, err = withDependencies(options, names, app.follow); err != nil {
					return err
				}
			}
			slices.Sort(names)
			if from.pin != "" {
				stdout, stderr, err := system.Exec(nil, "apt-cache", slices.Concat(options, []string{"madison"}, names)...)
				if err != nil {
					return errors.New(strings.TrimSpace(stderr))
				}
				if names, err = pinned(names, stdout, from.pin); err != nil {
					return err
				}
			}
			return execute(logLine, debs, apt(append([]string{"download"}, names...)...)...)
		}),
	}, nil
}

// aptOptions isola apt in dir. Anche lo stato di dpkg è quello, vuoto, in dir:
// con quello del sistema apt elencherebbe pure i pacchetti installati o rimossi
// lasciando la configurazione, come mariadb-client-10.6 dopo l'aggiornamento da
// Ubuntu 22.04, che il repository non pubblica e non si possono scaricare.
func aptOptions(dir string) []string {
	return []string{
		"-o", "Dir::Etc::sourcelist=" + filepath.Join(dir, "sources.list"),
		"-o", "Dir::Etc::sourceparts=" + filepath.Join(dir, "parts"),
		"-o", "Dir::State::lists=" + filepath.Join(dir, "lists"),
		"-o", "Dir::State::status=" + filepath.Join(dir, "status"),
		"-o", "Dir::Cache=" + filepath.Join(dir, "cache"),
		"-o", "APT::Sandbox::User=root", // la cartella è leggibile solo da root
		"-o", "APT::Update::Error-Mode=any",
		"-o", "APT::Get::AllowUnauthenticated=false",
		"-o", "Acquire::AllowInsecureRepositories=false",
	}
}

// withExtensions aggiunge le estensioni richieste da altre: memcached vuole
// igbinary. Non segue i pacchetti virtuali, che indicano ogni tipo di PHP.
func withExtensions(options, names []string, prefix string) ([]string, error) {
	for missing := names; len(missing) > 0; {
		stdout, stderr, err := system.Exec(nil, "apt-cache", slices.Concat(options, []string{"depends", "--important"}, missing)...)
		if err != nil {
			return nil, errors.New(strings.TrimSpace(stderr))
		}
		missing = requiredExtensions(stdout, prefix, names)
		names = append(names, missing...)
	}
	return names, nil
}

// requiredExtensions legge le righe "  Depends: php8.5-igbinary".
func requiredExtensions(depends, prefix string, known []string) (out []string) {
	for line := range strings.Lines(depends) {
		kind, name, _ := strings.Cut(strings.TrimSpace(line), ": ")
		extension, ok := strings.CutPrefix(name, prefix)
		if ok && strings.HasSuffix(kind, "Depends") && !notExtensions.MatchString(extension) &&
			!slices.Contains(known, name) && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

// withDependencies aggiunge le dipendenze, anche indirette, con quel nome.
func withDependencies(options, names []string, wanted *regexp.Regexp) ([]string, error) {
	args := slices.Concat(options, []string{"depends", "--recurse", "--no-recommends", "--no-suggests",
		"--no-conflicts", "--no-breaks", "--no-replaces", "--no-enhances"}, names)
	stdout, stderr, err := system.Exec(nil, "apt-cache", args...)
	if err != nil {
		return nil, errors.New(strings.TrimSpace(stderr))
	}
	// i pacchetti sono a inizio riga; quelli virtuali tra < e >
	for line := range strings.Lines(stdout) {
		if name := strings.TrimRight(line, "\r\n"); wanted.MatchString(name) && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names, nil
}

// pinned chiede a apt la versione scelta per i pacchetti che la pubblicano
// (madison: "nome | versione | origine"); gli altri, come le estensioni di PHP
// mantenute a parte, hanno una numerazione loro.
func pinned(names []string, madison, version string) ([]string, error) {
	matching := map[string]bool{}
	for _, line := range strings.Split(madison, "\n") {
		fields := strings.Split(line, "|")
		if len(fields) >= 2 && strings.TrimSpace(fields[1]) == version {
			matching[strings.TrimSpace(fields[0])] = true
		}
	}
	if len(matching) == 0 {
		return nil, fmt.Errorf("la versione %s non è più pubblicata: aggiorna l'elenco e riprova", version)
	}
	out := []string{}
	for _, name := range names {
		if matching[name] {
			name += "=" + version
		}
		out = append(out, name)
	}
	return out, nil
}

// dropSetuid: i pacchetti contano sui permessi impostati dai loro script, che
// qui non girano. Un programma setuid root resterebbe eseguibile da chiunque.
func dropSetuid(root string) error {
	return filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.Type()&fs.ModeSymlink != 0 {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if info.Mode()&(fs.ModeSetuid|fs.ModeSetgid) != 0 {
			return os.Chmod(path, info.Mode().Perm())
		}
		return nil
	})
}

// dependency estrae il nome dalla prima alternativa: "libaio1t64 (>= 0.3) | libaio1".
var dependency = regexp.MustCompile(`^\s*((?:ps|z)?lib[a-z0-9.+-]+)`)

// libraries installa con apt le librerie richieste dai pacchetti estratti: a
// differenza del programma, restano aggiornate insieme al sistema.
func libraries(app *recipe, debs, root string, logLine func(string)) error {
	// un repository di terzi rotto non deve bloccare l'installazione
	if err := execute(logLine, "", "apt-get", "update"); err != nil {
		logLine("aggiornamento degli elenchi non riuscito: proseguo con quelli presenti")
	}
	if len(app.extra) > 0 {
		dir := filepath.Join(debs, "extra")
		if err := os.Mkdir(dir, 0o700); err != nil {
			return err
		}
		download := command{"apt-get", "-o", "APT::Sandbox::User=root", "download"}
		if err := execute(logLine, dir, append(download, app.extra...)...); err != nil {
			return err
		}
		packages, err := filepath.Glob(filepath.Join(dir, "*.deb"))
		if err != nil {
			return err
		}
		for _, file := range packages {
			if err := execute(logLine, "", "dpkg-deb", "-x", file, root); err != nil {
				return err
			}
		}
	}
	files, err := filepath.Glob(filepath.Join(debs, "*.deb"))
	if err != nil {
		return err
	}
	others, err := filepath.Glob(filepath.Join(debs, "extra", "*.deb"))
	if err != nil {
		return err
	}
	files = append(files, others...)
	names := slices.Clone(app.system)
	if !app.rotatesLogs {
		names = append(names, "logrotate")
	}
	for _, file := range files {
		stdout, stderr, err := system.Exec(nil, "dpkg-deb", "-f", file, "Pre-Depends", "Depends")
		if err != nil {
			return errors.New(strings.TrimSpace(stderr))
		}
		for _, line := range strings.Split(stdout, "\n") {
			_, list, _ := strings.Cut(line, ": ")
			for _, item := range strings.Split(list, ",") {
				match := dependency.FindStringSubmatch(item)
				if match == nil || slices.Contains(names, match[1]) ||
					app.skip != nil && app.skip.MatchString(match[1]) {
					continue
				}
				names = append(names, match[1])
			}
		}
	}
	slices.Sort(names)
	// aggiornare anche le librerie già presenti trascinerebbe con sé systemd,
	// udev e l'immagine di avvio: si fa solo se il programma non parte senza
	if err := aptInstall(logLine, "--no-upgrade", names...); err != nil {
		return err
	}
	if err := linked(app, root); err != nil {
		logLine(err.Error() + "\naggiorno le librerie già presenti")
		if err := aptInstall(logLine, "--upgrade", names...); err != nil {
			return err
		}
		return linked(app, root)
	}
	return nil
}

// linked controlla che i programmi trovino tutte le loro librerie.
func linked(app *recipe, root string) error {
	binaries := []string{}
	for _, pattern := range app.binaries {
		found, err := filepath.Glob(filepath.Join(root, pattern))
		if err != nil {
			return err
		}
		if len(found) == 0 {
			return fmt.Errorf("i pacchetti non contengono %s", pattern)
		}
		binaries = append(binaries, found...)
	}
	for _, path := range binaries {
		binary := filepath.Base(path)
		args := []string{"ldd", path}
		if app.libraries != "" {
			args = append([]string{"LD_LIBRARY_PATH=" + filepath.Join(root, app.libraries)}, args...)
		}
		stdout, stderr, err := system.Exec(nil, "env", args...)
		if err != nil {
			return fmt.Errorf("%s: %s", binary, strings.TrimSpace(stderr))
		}
		// una libreria troppo vecchia è segnalata su stderr
		for _, line := range strings.Split(stdout+"\n"+stderr, "\n") {
			if strings.Contains(line, "not found") {
				return fmt.Errorf("%s: libreria mancante: %s", binary, strings.TrimSpace(line))
			}
		}
	}
	return nil
}

var unknownPackage = regexp.MustCompile(`Unable to locate package (\S+)`)

// aptInstall installa i pacchetti che mancano. mode decide cosa fare di quelli
// già presenti: --no-upgrade o --upgrade. Se un'installazione precedente è stata
// interrotta, per esempio da un riavvio, prima la completa.
func aptInstall(logLine func(string), mode string, names ...string) error {
	args := append(command{"apt-get", "-o", "DPkg::Lock::Timeout=300", "install", "-y", "--no-install-recommends", mode}, names...)
	interrupted, missing := false, []string(nil)
	err := execute(func(text string) {
		interrupted = interrupted || strings.Contains(text, "dpkg --configure -a")
		missing = append(missing, unknownPackage.FindStringSubmatch(text)...)
		logLine(text)
	}, "", args...)
	if err != nil && len(missing) > 0 {
		return fmt.Errorf("questa distribuzione non ha la libreria %s, quindi il programma non può funzionare", missing[1])
	}
	if err == nil || !interrupted {
		return err
	}
	logLine("completo l'installazione interrotta e riprovo")
	if err := execute(logLine, "", "dpkg", "--force-confdef", "--force-confold", "--configure", "-a"); err != nil {
		return err
	}
	return execute(logLine, "", args...)
}

// folders crea l'utente del servizio e le sue cartelle.
func folders(app *recipe, p paths) error {
	if err := ensureUser(p.user()); err != nil {
		return err
	}
	for dir, owner := range map[string]string{p.data(): p.user(), p.logs(): logsOwner(app, p)} {
		// l'utente dell'app deve poter attraversare le cartelle superiori
		if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
			return err
		}
		if err := os.Mkdir(dir, 0o750); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
		if err := own(dir, owner); err != nil {
			return err
		}
	}
	return nil
}

// activate sposta "current" in un colpo solo.
func activate(p paths, version string) error {
	temporary := p.current() + ".new"
	if err := os.Remove(temporary); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.Symlink(version, temporary); err != nil {
		return err
	}
	return os.Rename(temporary, p.current())
}

// writeConfig: un file con una password resta di root e la legge solo il
// gruppo del servizio, che non deve poterla modificare.
func writeConfig(app *recipe, p paths, name, content string) error {
	path := p.config(name)
	if app.secret != name {
		return system.WriteAtomic(path, []byte(content), 0o644)
	}
	account, err := user.Lookup(p.user())
	if err != nil {
		return err
	}
	gid, err := strconv.Atoi(account.Gid)
	if err != nil {
		return err
	}
	if err := system.WriteAtomic(path, []byte(content), 0o600); err != nil {
		return err
	}
	return errors.Join(os.Chown(path, 0, gid), os.Chmod(path, 0o640))
}

func save(p paths, version string, extensions []string) error {
	content, err := json.Marshal(record{version, p.port, extensions})
	if err != nil {
		return err
	}
	return system.WriteAtomic(p.record(), append(content, '\n'), 0o644)
}

// choosePort riusa la porta di un'installazione precedente se è ancora libera.
// Le porte delle altre istanze restano loro anche quando sono ferme.
func choosePort(app *recipe, series string, all []Instance) (int, error) {
	for _, port := range app.fixed {
		if !free(port) {
			return 0, fmt.Errorf("la porta %d è già in uso: ferma il programma che la occupa (di solito un altro web server) e riprova", port)
		}
	}
	if len(app.fixed) > 0 {
		return app.fixed[0], nil
	}
	if app.port == 0 {
		return 0, nil
	}
	candidates, taken := []int{}, map[int]bool{}
	for _, instance := range all {
		if instance.App == app.ID && (app.Single || instance.Series == series) {
			candidates = append(candidates, instance.Port)
		} else {
			taken[instance.Port] = true
		}
	}
	for port := app.port; port < app.port+100; port++ {
		candidates = append(candidates, port)
	}
	for _, port := range candidates {
		if !taken[port] && free(port) {
			return port, nil
		}
	}
	return 0, fmt.Errorf("nessuna porta libera tra %d e %d", app.port, app.port+99)
}

func free(port int) bool {
	listener, err := net.Listen("tcp", ":"+strconv.Itoa(port))
	if err != nil {
		return false
	}
	listener.Close()
	return true
}

func ensureUser(name string) error {
	if _, err := user.Lookup(name); err == nil {
		return nil
	}
	_, stderr, err := system.Exec(nil, "useradd", "--system", "--user-group", "--no-create-home",
		"--home-dir", "/nonexistent", "--shell", "/usr/sbin/nologin", name)
	if err != nil {
		return fmt.Errorf("useradd %s: %s", name, strings.TrimSpace(stderr))
	}
	return nil
}

func own(dir, name string) error {
	account, err := user.Lookup(name)
	if err != nil {
		return err
	}
	uid, err := strconv.Atoi(account.Uid)
	if err != nil {
		return err
	}
	gid, err := strconv.Atoi(account.Gid)
	if err != nil {
		return err
	}
	return os.Chown(dir, uid, gid)
}

func step(label string, run func(logLine func(string)) error) jobs.Step {
	return jobs.Step{Label: label, Run: run}
}

// execute lancia un comando in dir ("" per la radice, leggibile da ogni utente)
// e ne riporta l'output nel log del job.
func execute(logLine func(string), dir string, args ...string) error {
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir = cmp.Or(dir, "/")
	cmd.Env = append(os.Environ(), "DEBIAN_FRONTEND=noninteractive", "LC_ALL=C.UTF-8")
	output, err := cmd.CombinedOutput()
	if text := strings.TrimSpace(string(output)); text != "" {
		logLine(text)
	}
	if err != nil {
		return fmt.Errorf("%s: %w", filepath.Base(args[0]), err)
	}
	return nil
}

// run avvia il servizio e controlla che resti attivo: alcuni programmi si
// fermano subito dopo che systemctl li ha dati per avviati.
func run(p paths, logLine func(string)) error {
	err := execute(logLine, "", "systemctl", "start", p.service())
	if err == nil {
		time.Sleep(time.Second)
		if state := serviceState(p.service()); state != "active" {
			err = fmt.Errorf("il servizio non è rimasto attivo (%s)", state)
		}
	}
	if err != nil {
		explain(p, logLine)
	}
	return err
}

// explain aggiunge al log del job il motivo per cui il servizio non parte.
func explain(p paths, logLine func(string)) {
	stdout, _, _ := system.Exec(nil, "journalctl", "--no-pager", "-n", "20", "-u", p.service())
	logLine(strings.TrimSpace(stdout))
	if tail, err := system.ExecTail(4096, "tail", "-n", "30", filepath.Join(p.logs(), "error.log")); err == nil {
		logLine(strings.TrimSpace(tail))
	}
}
