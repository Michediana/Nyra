package packages

import (
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"regexp"
	"slices"
	"strings"

	"nyra/agent/internal/jobs"
	"nyra/agent/internal/system"
)

type apt struct{}

func (apt) message() string { return "" }

var (
	epoch     = regexp.MustCompile(`^\d+:`)
	candidate = regexp.MustCompile(`Candidate:\s*(\S+)`)
)

// matches: la versione, senza epoch ("1:11.4.5" → "11.4.5"), appartiene alla
// serie della ricetta.
func (r aptRecipe) matches(version string) bool {
	return version != "" && strings.HasPrefix(epoch.ReplaceAllString(version, ""), r.series)
}

func (apt) status() ([]AppStatus, error) {
	distro := readDistro()
	return forEachApp(func(app App) AppStatus {
		recipe := aptRecipes[app.ID]

		installed := ""
		stdout, _, err := system.Exec(nil, "dpkg-query", "-W", "-f", "${db:Status-Status}\t${Version}", recipe.statusPackage)
		if state, version, _ := strings.Cut(stdout, "\t"); err == nil && state == "installed" {
			installed = strings.TrimSpace(version)
		}
		// più voci condividono lo stesso pacchetto (es. mariadb-server): la
		// versione installata decide a quale appartiene
		if !recipe.matches(installed) {
			installed = ""
		}

		// il candidato riflette i repository configurati ora: se è di un'altra
		// serie, quello giusto verrà aggiunto all'installazione
		available := ""
		stdout, _, _ = system.Exec(nil, "apt-cache", "policy", recipe.statusPackage)
		if match := candidate.FindStringSubmatch(stdout); match != nil && match[1] != "(none)" && recipe.matches(match[1]) {
			available = match[1]
		}

		status := AppStatus{
			ID:               app.ID,
			Available:        installed != "" || available != "" || recipe.hasRepository(distro),
			Installed:        installed != "",
			InstalledVersion: optional(installed),
			CandidateVersion: optional(available),
			UpdateAvailable:  installed != "" && available != "" && installed != available,
		}
		if status.Installed && app.ServiceName != nil {
			// is-active esce con errore se il servizio è fermo, ma stampa lo stato
			stdout, _, _ := system.Exec(nil, "systemctl", "is-active", *app.ServiceName)
			state := strings.TrimSpace(stdout)
			if !slices.Contains([]string{"active", "inactive", "failed"}, state) {
				state = "unknown"
			}
			status.ServiceState = &state
		}
		return status
	}), nil
}

func aptGet(args ...string) jobs.Step {
	return jobs.Step{Label: "apt-get " + strings.Join(args, " "), Binary: "apt-get", Args: args}
}

func (apt) steps(app App, action string) ([]jobs.Step, func(error), error) {
	recipe := aptRecipes[app.ID]
	switch action {
	case "remove":
		// autoremove: le dipendenze rimaste (es. mariadb-server-core)
		// andrebbero in conflitto con le app alternative
		return []jobs.Step{
			aptGet(append([]string{"remove", "-y"}, recipe.packages...)...),
			aptGet("autoremove", "-y"),
		}, func(error) {}, nil
	case "upgrade":
		return []jobs.Step{
			aptGet("update"),
			aptGet(append([]string{"install", "--only-upgrade", "-y"}, recipe.packages...)...),
		}, func(error) {}, nil
	}

	var steps []jobs.Step
	cleanup := func(error) {}
	if recipe.repository != nil {
		distro := readDistro()
		if !recipe.hasRepository(distro) {
			return nil, nil, fmt.Errorf("%s non è disponibile per questa distribuzione (%s %s)", app.Name, distro.id, distro.codename)
		}
		// cartella privata: qui finiscono chiavi e script eseguiti da root, che
		// in un percorso fisso di /tmp potrebbero essere manomessi
		dir, err := os.MkdirTemp("", "nyra-repository-")
		if err != nil {
			return nil, nil, err
		}
		restore := func() {}
		if recipe.sourcesList != "" {
			restore = backup(sourcesDir + recipe.sourcesList)
		}
		cleanup = func(err error) {
			os.RemoveAll(dir)
			if err != nil {
				restore()
			}
		}
		steps = recipe.repository(distro, dir)
	}
	install := []string{"install", "-y"}
	for _, name := range recipe.packages {
		if recipe.installVersion != "" {
			name += "=" + recipe.installVersion
		}
		install = append(install, name)
	}
	return append(steps, aptGet("update"), aptGet(install...)), cleanup, nil
}

// backup restituisce una funzione che riporta il file com'è adesso. Un
// repository rotto farebbe fallire ogni "apt-get update" successivo.
func backup(path string) (restore func()) {
	content, err := os.ReadFile(path)
	return func() {
		if err != nil {
			err = os.Remove(path)
		} else {
			err = os.WriteFile(path, content, 0o644)
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			log.Printf("cannot restore %s: %v", path, err)
		}
	}
}

func (apt) restart(app App) error {
	if app.ServiceName == nil {
		return errors.New("questa app non ha un servizio gestibile")
	}
	return runService("systemctl", "restart", *app.ServiceName)
}
