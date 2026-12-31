package sites

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path"
	"regexp"
	"strings"
	"syscall"

	"nyra/agent/internal/jobs"
	"nyra/agent/internal/protocol"
	"nyra/agent/internal/stack"
)

// project è ciò che si capisce dal package.json di un sito Node.js.
type project struct {
	Framework *string `json:"framework"`
	// Manager è npm, pnpm o yarn
	Manager string `json:"manager"`
	// Start è il comando di avvio consigliato, nil se non si capisce
	Start *string `json:"start"`
	// Install e Build sono i comandi che userebbe Nyra; Build è nil se non serve
	Install   string  `json:"install"`
	Build     *string `json:"build"`
	Installed bool    `json:"installed"`
	Engine    *string `json:"engine"` // la versione di Node.js che chiede
}

type packageJSON struct {
	Main            string            `json:"main"`
	Scripts         map[string]string `json:"scripts"`
	Dependencies    map[string]string `json:"dependencies"`
	DevDependencies map[string]string `json:"devDependencies"`
	PackageManager  string            `json:"packageManager"`
	Engines         map[string]string `json:"engines"`
}

// frameworks, dal più specifico. start vale se il progetto non ha uno script suo.
var frameworks = []struct{ dependency, name, start string }{
	{"next", "Next.js", "npm start"},
	{"nuxt", "Nuxt", "node .output/server/index.mjs"},
	{"@sveltejs/adapter-node", "SvelteKit", "node build"},
	{"@astrojs/node", "Astro", "node ./dist/server/entry.mjs"},
	{"@nestjs/core", "NestJS", "node dist/main"},
	{"@remix-run/serve", "Remix", ""},
	{"@react-router/serve", "React Router", ""},
	{"@strapi/strapi", "Strapi", ""},
	{"fastify", "Fastify", ""},
	{"express", "Express", ""},
	{"koa", "Koa", ""},
}

var (
	// un avvio che si può copiare così com'è: npm resterebbe acceso senza motivo
	plainStart   = regexp.MustCompile(`^node( [A-Za-z0-9_./=-]+)+$`)
	entryFile    = regexp.MustCompile(`^(\./)?[A-Za-z0-9_][A-Za-z0-9_./-]*\.(js|mjs|cjs)$`)
	managerField = regexp.MustCompile(`^(npm|pnpm|yarn)@(\d+\.\d+\.\d+)`)
)

// project legge i file con os.Root: li scrive il sito, che potrebbe farli
// puntare fuori. nil se non c'è un package.json leggibile.
func (r *record) project() *project { return r.projectIn("") }

func (r *record) projectIn(dir string) *project {
	root, err := os.OpenRoot(r.Root)
	if err != nil {
		return nil
	}
	defer root.Close()
	content, err := readSmall(root, path.Join(dir, "package.json"))
	if err != nil {
		return nil
	}
	var p packageJSON
	if json.Unmarshal(content, &p) != nil {
		return nil
	}
	has := func(name string) bool {
		info, err := root.Stat(path.Join(dir, name))
		return err == nil && (info.Mode().IsRegular() || info.IsDir())
	}
	out := p.describe(has)
	return &out
}

func readSmall(root *os.Root, name string) ([]byte, error) {
	// O_NONBLOCK: una pipe con questo nome fermerebbe l'agent
	file, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	if info, err := file.Stat(); err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return nil, errors.New("not a small file")
	}
	return io.ReadAll(io.LimitReader(file, 1<<20))
}

func (p packageJSON) describe(has func(string) bool) project {
	out := project{Manager: "npm", Installed: has("node_modules")}
	version := ""
	if match := managerField.FindStringSubmatch(p.PackageManager); match != nil {
		out.Manager, version = match[1], match[2]
	} else if has("pnpm-lock.yaml") {
		out.Manager = "pnpm"
	} else if has("yarn.lock") {
		out.Manager = "yarn"
	}
	program := out.Manager
	switch {
	case out.Manager == "pnpm" && version == "":
		program = "npx --yes pnpm@latest"
	case out.Manager == "pnpm":
		program = "npx --yes pnpm@" + version
	case out.Manager == "yarn" && (version == "" || strings.HasPrefix(version, "1.")):
		program = "npx --yes yarn@1"
	case out.Manager == "yarn": // da yarn 2 il pacchetto ha un altro nome
		program = "npx --yes --package=@yarnpkg/cli-dist@" + version + " yarn"
	}
	// non "npm ci": cancella node_modules mentre l'app la sta usando
	out.Install = program + " install"
	if out.Manager == "npm" {
		out.Install += " --no-audit --no-fund"
	}
	if strings.TrimSpace(p.Scripts["build"]) != "" {
		build := program + " run build"
		out.Build = &build
	}
	if engine := p.Engines["node"]; engine != "" && len(engine) <= 50 {
		out.Engine = &engine
	}

	start := ""
	for _, f := range frameworks {
		if p.Dependencies[f.dependency] != "" || p.DevDependencies[f.dependency] != "" {
			out.Framework, start = &f.name, f.start
			break
		}
	}
	script := strings.TrimSpace(p.Scripts["start"])
	if out.Framework != nil && *out.Framework == "NestJS" && (script == "" || strings.HasPrefix(script, "nest ")) {
		script = "" // "nest start" ricompila a ogni avvio
	}
	switch {
	case plainStart.MatchString(script):
		start = script
	case script != "":
		start = "npm start"
	case start != "":
	case entryFile.MatchString(p.Main) && has(p.Main):
		start = "node " + p.Main
	default:
		for _, name := range []string{"server.js", "index.js", "app.js", "server.mjs", "index.mjs"} {
			if has(name) {
				start = "node " + name
				break
			}
		}
	}
	if start == "npm start" && script == "" {
		start = "npx next start" // solo Next.js arriva qui senza script
	}
	if start != "" {
		out.Start = &start
	}
	return out
}

// PrepareApp installa le dipendenze, compila e riavvia, con l'utente del sito.
func PrepareApp(request *protocol.Request) (any, error) {
	payload := request.Operation.Payload
	domain, command := payload.String("domain"), payload.OptionalString("startCommand")
	r, err := readApp(domain)
	if err != nil {
		return nil, err
	}
	if r.User == "" || stack.Simulated() {
		return nil, errors.New("serve l'nginx installato dall'App Store di Nyra")
	}
	p := r.project()
	if p == nil {
		return nil, errors.New("nella cartella del sito non c'è un package.json valido")
	}
	steps := []jobs.Step{}
	add := func(command string) {
		steps = append(steps, jobs.Step{Label: command, Run: func(logLine func(string)) error { return r.runTool(command, logLine) }})
	}
	if payload.Bool("install", false) {
		add(p.Install)
	}
	if payload.Bool("build", false) && p.Build != nil {
		add(*p.Build)
	}
	steps = append(steps, jobs.Step{Label: "avvio dell'app", Run: func(logLine func(string)) error {
		if err := setStartCommand(domain, command, logLine); err != nil {
			return err
		}
		restarts.request(domain)
		warning, err := restarts.wait(domain, swapWait+appWait)
		if err != nil {
			return err
		}
		if warning != "" {
			logLine("attenzione: " + warning)
		} else {
			logLine("l'app risponde")
		}
		return nil
	}})
	return start(runner.Start(jobMeta{"app.prepare", domain}, steps, nil))
}

func setStartCommand(domain string, command *string, logLine func(string)) error {
	mu.Lock()
	defer mu.Unlock()
	r, err := readApp(domain)
	if err != nil {
		return err
	}
	if command != nil && *command != *r.StartCommand {
		logLine("comando di avvio: " + *command)
		r.StartCommand = command
	}
	app := r.appSettings()
	app.Stopped = false
	r.App = &app
	return r.saveSettings()
}

// runTool esegue un comando nella cartella del sito, come uno script di deploy.
func (r *record) runTool(command string, logLine func(string)) error {
	if err := r.prepareTools(); err != nil {
		return err
	}
	unit := r.gitUnit()
	unit.name, unit.timeout = gitUnitName(), scriptTimeout
	unit.folder, unit.tools = r.Root, cliDir(r.User)
	unit.script = r.readEnv().exports() + "exec 2>&1\nset -e\n" + command
	output := &lineWriter{line: logLine}
	cmd := unit.command()
	cmd.Stdout, cmd.Stderr = output, output
	err := cmd.Run()
	output.flush()
	return err
}

// lineWriter divide un output in righe.
type lineWriter struct {
	line func(string)
	rest string
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.rest += string(p)
	for {
		line, rest, found := strings.Cut(w.rest, "\n")
		if !found {
			break
		}
		w.line(strings.TrimRight(line, "\r"))
		w.rest = rest
	}
	return len(p), nil
}

func (w *lineWriter) flush() {
	if w.rest != "" {
		w.line(w.rest)
		w.rest = ""
	}
}
