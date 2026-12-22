package packages

import (
	"encoding/json"
	"errors"
	"strings"

	"nyra/agent/internal/jobs"
	"nyra/agent/internal/system"
)

// brew è il percorso del binario Homebrew (macOS, per lo sviluppo).
type brew string

// brewRecipe: formula è anche il nome del servizio in `brew services`.
type brewRecipe struct{ formula, tap string }

// Il tap shivammathur/php pubblica tutte le versioni di PHP. OpenLiteSpeed non
// ha una formula. mariadb@11.8 non esiste: "mariadb" segue l'ultima stabile.
var brewRecipes = map[string]brewRecipe{
	"nginx":        {"nginx", ""},
	"apache":       {"httpd", ""},
	"php8.1":       {"php@8.1", "shivammathur/php"},
	"php8.2":       {"php@8.2", "shivammathur/php"},
	"php8.3":       {"php@8.3", "shivammathur/php"},
	"php8.4":       {"php@8.4", "shivammathur/php"},
	"mysql8.0":     {"mysql@8.0", ""},
	"mysql8.4":     {"mysql@8.4", ""},
	"mariadb10.11": {"mariadb@10.11", ""},
	"mariadb11.4":  {"mariadb@11.4", ""},
	"mariadb11.8":  {"mariadb", ""},
	"redis":        {"redis", ""},
	"mongodb7.0":   {"mongodb-community@7.0", "mongodb/brew"},
	"mongodb8.0":   {"mongodb-community@8.0", "mongodb/brew"},
}

var errNoFormula = errors.New("questa app non è disponibile via Homebrew")

func (brew) message() string {
	return "macOS con Homebrew: installazioni reali per sviluppo (i servizi girano via brew services / launchd)"
}

func (b brew) status() ([]AppStatus, error) {
	services := b.services()
	return forEachApp(func(app App) AppStatus {
		recipe, ok := brewRecipes[app.ID]
		if !ok {
			return AppStatus{ID: app.ID}
		}
		installed, candidate := "", b.candidate(recipe.formula)
		stdout, _, err := system.Exec(nil, string(b), "list", "--versions", recipe.formula)
		// "php@8.2 8.2.27 8.2.29": l'ultima è la più recente
		if words := strings.Fields(stdout); err == nil && len(words) > 0 {
			installed = words[len(words)-1]
		}
		status := AppStatus{
			ID: app.ID, Available: true, Installed: installed != "",
			InstalledVersion: optional(installed), CandidateVersion: optional(candidate),
			// le versioni installate possono avere un suffisso di revisione ("1.29.3_1")
			UpdateAvailable: installed != "" && candidate != "" && !strings.HasPrefix(installed, candidate),
		}
		if status.Installed {
			state := brewServiceState(services[recipe.formula])
			status.ServiceState = &state
		}
		return status
	}), nil
}

func (b brew) services() map[string]string {
	states := map[string]string{}
	stdout, _, err := system.Exec(nil, string(b), "services", "list", "--json")
	if err != nil {
		return states
	}
	var services []struct{ Name, Status string }
	_ = json.Unmarshal([]byte(stdout), &services)
	for _, service := range services {
		states[service.Name] = service.Status
	}
	return states
}

func (b brew) candidate(formula string) string {
	stdout, _, err := system.Exec(nil, string(b), "info", "--json=v2", formula)
	if err != nil {
		return ""
	}
	var info struct {
		Formulae []struct{ Versions struct{ Stable string } }
	}
	_ = json.Unmarshal([]byte(stdout), &info)
	if len(info.Formulae) == 0 {
		return ""
	}
	return info.Formulae[0].Versions.Stable
}

func brewServiceState(status string) string {
	switch status {
	case "started", "scheduled":
		return "active"
	case "error":
		return "failed"
	case "none", "stopped":
		return "inactive"
	}
	return "unknown"
}

func (b brew) step(allowFailure bool, args ...string) jobs.Step {
	return jobs.Step{
		Label: "brew " + strings.Join(args, " "), Binary: string(b), Args: args, AllowFailure: allowFailure,
		Env: []string{"HOMEBREW_NO_AUTO_UPDATE=1", "HOMEBREW_NO_ENV_HINTS=1", "HOMEBREW_NO_INSTALL_CLEANUP=1"},
	}
}

func (b brew) steps(app App, action string) ([]jobs.Step, func(error), error) {
	recipe, ok := brewRecipes[app.ID]
	if !ok {
		return nil, nil, errNoFormula
	}
	var steps []jobs.Step
	switch action {
	case "install":
		name := recipe.formula
		if recipe.tap != "" {
			steps = append(steps, b.step(false, "tap", recipe.tap))
			name = recipe.tap + "/" + name
		}
		steps = append(steps, b.step(false, "install", name), b.step(true, "services", "start", recipe.formula))
	case "upgrade":
		steps = append(steps, b.step(false, "upgrade", recipe.formula))
	case "remove":
		steps = append(steps, b.step(true, "services", "stop", recipe.formula), b.step(false, "uninstall", recipe.formula))
	}
	return steps, func(error) {}, nil
}

func (b brew) restart(app App) error {
	recipe, ok := brewRecipes[app.ID]
	if !ok {
		return errNoFormula
	}
	return runService(string(b), "services", "restart", recipe.formula)
}
