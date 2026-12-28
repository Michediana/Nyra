package stack

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"time"

	"nyra/agent/internal/protocol"
	"nyra/agent/internal/system"
)

// Lo stato dei servizi come lo racconta systemd, con il motivo per cui uno ha
// un problema.

// Health va insieme a ServiceState, per le sole app che sono un servizio.
type Health struct {
	// Problem è null se non c'è niente da segnalare
	Problem     *string `json:"problem"`
	StartedAt   *string `json:"startedAt"`
	MemoryBytes *int64  `json:"memoryBytes"`
}

// recentRestart: dopo un riavvio imprevisto l'avviso resta per questo tempo.
const recentRestart = 15 * time.Minute

// unitProperties sono le proprietà di un servizio, per nome.
type unitProperties map[string]string

// showUnits interroga systemd una volta sola per tutti i servizi.
func showUnits(services ...string) map[string]unitProperties {
	if len(services) == 0 {
		return nil
	}
	args := append([]string{"show", "--no-pager", "--property=" +
		"Id,ActiveState,SubState,Result,ExecMainCode,ExecMainStatus,NRestarts,MemoryCurrent,TasksCurrent,UnitFileState,ActiveEnterTimestampMonotonic"}, services...)
	stdout, _, _ := system.Exec(nil, "systemctl", args...)
	return parseUnits(stdout)
}

// parseUnits: un blocco di righe nome=valore per servizio, separati da una riga vuota.
func parseUnits(output string) map[string]unitProperties {
	out := map[string]unitProperties{}
	for block := range strings.SplitSeq(output, "\n\n") {
		unit := unitProperties{}
		for line := range strings.Lines(block) {
			if name, value, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
				unit[name] = value
			}
		}
		if id := unit["Id"]; id != "" {
			out[id] = unit
		}
	}
	return out
}

// number è nil se systemd non conosce il valore ("[not set]" o il massimo).
func (u unitProperties) number(name string) *int64 {
	value, err := strconv.ParseInt(u[name], 10, 64)
	if err != nil {
		return nil
	}
	return &value
}

func (u unitProperties) state() string {
	switch state := u["ActiveState"]; state {
	case "active", "inactive", "failed":
		return state
	case "reloading":
		return "active"
	}
	return "unknown"
}

// runningFor è nil se il servizio non è attivo. uptime è quello della macchina.
func (u unitProperties) runningFor(uptime time.Duration) *time.Duration {
	since := u.number("ActiveEnterTimestampMonotonic")
	if u.state() != "active" || since == nil || *since == 0 || uptime == 0 {
		return nil
	}
	running := max(0, uptime-time.Duration(*since)*time.Microsecond)
	return &running
}

// failure spiega perché il servizio si è fermato.
func (u unitProperties) failure() string {
	switch u["Result"] {
	case "oom-kill":
		return "il sistema l'ha chiuso perché la memoria era finita"
	case "timeout":
		return "non ha risposto entro il tempo previsto"
	case "start-limit-hit":
		return "troppi avvii falliti di seguito"
	case "signal", "core-dump":
		return "il programma si è interrotto (segnale " + u["ExecMainStatus"] + ")"
	case "exit-code":
		return "il programma è uscito con il codice " + u["ExecMainStatus"]
	}
	return "motivo indicato da systemd: " + cmp.Or(u["Result"], "sconosciuto")
}

// problem è vuoto se il servizio sta bene o è stato fermato da qualcuno.
// listening dice se qualcuno ascolta su una porta.
func (u unitProperties) problem(port int, uptime time.Duration, listening func(int) bool) string {
	restarts := int64(0)
	if value := u.number("NRestarts"); value != nil {
		restarts = *value
	}
	switch {
	case u["ActiveState"] == "failed":
		return "Si è fermato per un errore: " + u.failure()
	case u["SubState"] == "auto-restart":
		return "Non riesce a restare acceso: " + u.failure()
	case u.state() != "active":
		return ""
	case port != 0 && !listening(port):
		return fmt.Sprintf("È acceso ma non risponde sulla porta %d", port)
	}
	if running := u.runningFor(uptime); restarts > 0 && running != nil && *running < recentRestart {
		return "Si è interrotto da poco ed è ripartito da solo"
	}
	return ""
}

func (u unitProperties) health(port int, uptime time.Duration, listening func(int) bool) Health {
	health := Health{}
	if problem := u.problem(port, uptime, listening); problem != "" {
		health.Problem = &problem
	}
	if u.state() != "active" {
		return health
	}
	health.MemoryBytes = u.number("MemoryCurrent")
	if running := u.runningFor(uptime); running != nil {
		started := time.Now().Add(-*running).UTC().Format("2006-01-02T15:04:05Z")
		health.StartedAt = &started
	}
	return health
}

// uptime è 0 se non si può leggere.
func uptime() time.Duration {
	content, _ := os.ReadFile("/proc/uptime")
	first, _, _ := strings.Cut(string(content), " ")
	seconds, _ := strconv.ParseFloat(first, 64)
	return time.Duration(seconds * float64(time.Second))
}

// listeningPorts legge le porte aperte dal kernel. Collegarsi per prova no:
// MySQL e MariaDB contano ogni connessione interrotta come un errore.
func listeningPorts() func(int) bool {
	ports, known := map[int]bool{}, false
	for _, path := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		if content, err := os.ReadFile(path); err == nil {
			known = true
			parseListening(string(content), ports)
		}
	}
	return func(port int) bool { return !known || ports[port] }
}

func parseListening(table string, ports map[int]bool) {
	for line := range strings.Lines(table) {
		fields := strings.Fields(line)
		if len(fields) < 4 || fields[3] != "0A" { // LISTEN
			continue
		}
		_, port, _ := strings.Cut(fields[1], ":")
		if value, err := strconv.ParseInt(port, 16, 32); err == nil {
			ports[int(value)] = true
		}
	}
}

// withHealth completa le istanze installate che sono un servizio.
func withHealth(instances []Instance) {
	services := []string{}
	for _, i := range instances {
		if i.Installed && recipeByID(i.App).unit != nil {
			services = append(services, pathsOf(i).service())
		}
	}
	if len(services) == 0 {
		return
	}
	units, up, listening := showUnits(services...), uptime(), listeningPorts()
	for index := range instances {
		i := &instances[index]
		if !i.Installed || recipeByID(i.App).unit == nil {
			continue
		}
		unit := units[pathsOf(*i).service()]
		state := unit.state()
		i.ServiceState, i.Health = &state, unit.health(i.Port, up, listening)
	}
}

type statusResult struct {
	Service   string   `json:"service"`
	Autostart bool     `json:"autostart"`
	Restarts  *int64   `json:"restarts"`
	Tasks     *int64   `json:"tasks"`
	Program   string   `json:"program"`
	Config    string   `json:"config"`
	Data      string   `json:"data"`
	Logs      string   `json:"logs"`
	Sites     []string `json:"sites"`
}

// serviceOf è l'istanza richiesta, purché installata e con un servizio.
func serviceOf(request *protocol.Request) (*Instance, error) {
	app, instance, err := configurable(request)
	if err == nil && app.unit == nil {
		err = fmt.Errorf("%s non è un servizio", instance.Name)
	}
	return instance, err
}

// Status aggiunge a List ciò che serve solo guardando un singolo servizio.
func Status(request *protocol.Request) (any, error) {
	instance, err := serviceOf(request)
	if err != nil {
		return nil, err
	}
	p := pathsOf(*instance)
	result := statusResult{
		Service: p.service(), Program: p.current(), Config: p.etc(), Data: p.data(), Logs: p.logs(),
		Sites: InUse(instance.App, instance.Series),
	}
	if result.Sites == nil {
		result.Sites = []string{}
	}
	if Simulated() {
		restarts, tasks := int64(0), int64(8)
		result.Autostart, result.Restarts, result.Tasks = true, &restarts, &tasks
		return result, nil
	}
	unit := showUnits(p.service())[p.service()]
	result.Autostart = unit["UnitFileState"] == "enabled"
	result.Restarts, result.Tasks = unit.number("NRestarts"), unit.number("TasksCurrent")
	return result, nil
}

// Logs restituisce le ultime righe del log degli errori dell'app, oppure degli
// avvii e arresti del suo servizio.
func Logs(request *protocol.Request) (any, error) {
	instance, err := serviceOf(request)
	if err != nil {
		return nil, err
	}
	payload, p := request.Operation.Payload, pathsOf(*instance)
	lines := 200
	if value := payload.OptionalInt("tail"); value != nil {
		lines = *value
	}
	if Simulated() {
		return map[string]any{"logs": "log simulato di " + instance.Name}, nil
	}
	if payload.String("source") == "service" {
		output, err := system.ExecTail(system.MaxLogBytes, "journalctl", "--no-pager", "--quiet",
			"--output=short-iso", "--lines="+strconv.Itoa(lines), "--unit="+p.service())
		if err != nil {
			return nil, errors.Join(err, errors.New(strings.TrimSpace(output)))
		}
		return map[string]any{"logs": strings.ToValidUTF8(strings.TrimSpace(output), "�")}, nil
	}
	// la cartella può essere del servizio: un collegamento non deve portare fuori
	root, err := os.OpenRoot(p.logs())
	if err != nil {
		return nil, err
	}
	defer root.Close()
	file, err := root.Open("error.log")
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]any{"logs": ""}, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	logs, err := system.LastLines(file, lines)
	return map[string]any{"logs": logs}, err
}
