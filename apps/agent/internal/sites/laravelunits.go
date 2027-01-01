package sites

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"nyra/agent/internal/protocol"
	"nyra/agent/internal/stack"
	"nyra/agent/internal/system"
)

// Attività pianificate e code di Laravel, con systemd e l'utente del sito. Ci sono
// solo finché il sito è abilitato, e di base tra un'esecuzione e l'altra non resta
// acceso niente.

// laravelSettings è salvato in site.json.
type laravelSettings struct {
	Path      string       `json:"path"`
	Scheduler bool         `json:"scheduler"`
	Queue     laravelQueue `json:"queue"`
}

type laravelQueue struct {
	Enabled  bool   `json:"enabled"`
	Mode     string `json:"mode"` // demand o always
	Queues   string `json:"queues"`
	Tries    int    `json:"tries"`
	Timeout  int    `json:"timeout"`
	MemoryMB int    `json:"memoryMb"`
	MaxJobs  *int   `json:"maxJobs"`
	MaxTime  *int   `json:"maxTime"`
}

// laravelSettings: i valori di partenza sono quelli di Laravel.
func (r *record) laravelSettings() laravelSettings {
	if r.Laravel == nil {
		return laravelSettings{Queue: laravelQueue{Mode: "demand", Tries: 1, Timeout: 60, MemoryMB: 128}}
	}
	return *r.Laravel
}

func (s *laravelSettings) active() bool { return s != nil && (s.Scheduler || s.Queue.Enabled) }

// laravelStop è quanto può durare ancora un job quando si spegne la coda. Vale
// anche per lo spegnimento del server; dopo un deploy invece il job finisce sempre.
const laravelStop = 15

type schedulerStatus struct {
	Enabled bool    `json:"enabled"`
	Active  bool    `json:"active"`
	LastRun *string `json:"lastRunAt"`
}

type queueStatus struct {
	laravelQueue
	State  string `json:"state"`
	Memory *int64 `json:"memoryBytes"`
}

// ---------------------------------------------------------------- servizi

func (r *record) laravelName(suffix string) string { return "nyra-" + r.User + "-" + suffix }

// laravelGroup sono i servizi di una funzione. Il primo si avvia da solo.
type laravelGroup struct {
	names []string // tutti quelli che possono esserci
	units map[string]string
	start string // da avviare, vuoto se la funzione è spenta
}

// laravelGroups sono i servizi che dovrebbero esserci adesso.
func (r *record) laravelGroups() ([]laravelGroup, error) {
	scheduler := laravelGroup{names: []string{r.laravelName("schedule.timer"), r.laravelName("schedule.service"), r.laravelName("schedule@.service")}, units: map[string]string{}}
	queue := laravelGroup{names: []string{r.laravelName("queue.timer"), r.laravelName("queue.service")}, units: map[string]string{}}
	if r.Kind != "php" || r.User == "" || !r.Laravel.active() || !isEnabled(r.Domain) {
		return []laravelGroup{scheduler, queue}, nil
	}
	php, err := stack.Installed(r.phpApp(), *r.PHPVersion)
	if err != nil {
		return nil, err
	}
	if php == nil {
		return nil, fmt.Errorf("PHP %s non è installato", *r.PHPVersion)
	}
	version := r.phpApp() + " " + php.Version // cambiando questa si riparte
	if r.Laravel.Scheduler {
		timer, launcher, task := scheduler.names[0], scheduler.names[1], scheduler.names[2]
		scheduler.start = timer
		scheduler.units[timer] = laravelTimer("Attività pianificate di "+r.Domain, "*-*-* *:*:00")
		// come con cron, ogni minuto parte per conto suo: un'attività lunga non ferma le altre
		scheduler.units[launcher] = fmt.Sprintf(`# Creato da Nyra: viene riscritto dal pannello.
[Unit]
Description=Avvio delle attività pianificate di %s (Nyra)
ConditionPathExists=%s/vendor/autoload.php

[Service]
Type=oneshot
ExecStart=/bin/sh -c "exec systemctl start --no-block %s@$$(date +%%%%s).service"
LogLevelMax=notice
`, r.Domain, r.laravelFolder(), r.laravelName("schedule"))
		// senza le righe che dicono solo che non c'era niente da fare
		command := `/bin/sh -c "` + systemdQuote.Replace(r.artisan()+` schedule:run --no-interaction --no-ansi 2>&1 | sed -u -e '/^[[:space:]]*$/d' -e '/No scheduled commands are ready/d'`) + `"`
		// i lavori lasciati in background continuano: il servizio finisce con loro
		extra := "Type=exec\nExitType=cgroup\nRuntimeMaxSec=86400\n"
		if systemdVersion() < 250 {
			extra = "Type=exec\nKillMode=process\nRuntimeMaxSec=86400\n"
		}
		scheduler.units[task] = r.laravelService("Attività pianificate di "+r.Domain, version, command, extra, "CollectMode=inactive-or-failed\n", "")
	}
	if r.Laravel.Queue.Enabled {
		timer, worker := queue.names[0], queue.names[1]
		horizon := r.usesHorizon()
		command := r.artisan() + " " + r.Laravel.Queue.command(horizon)
		if horizon || r.Laravel.Queue.Mode == "always" {
			queue.start = worker
			queue.units[worker] = r.laravelService("Code di "+r.Domain, version, command,
				"Type=exec\nRestart=always\nRestartSec=3\n", "", "\n[Install]\nWantedBy=multi-user.target\n")
		} else {
			queue.start = timer
			// a metà minuto, per non partire insieme alle attività pianificate
			queue.units[timer] = laravelTimer("Code di "+r.Domain, "*-*-* *:*:30")
			queue.units[worker] = r.laravelService("Code di "+r.Domain, version, command, "Type=oneshot\n", "", "")
		}
	}
	return []laravelGroup{scheduler, queue}, nil
}

func laravelTimer(description, calendar string) string {
	return fmt.Sprintf(`# Creato da Nyra: viene riscritto dal pannello.
[Unit]
Description=%s (Nyra)

[Timer]
OnCalendar=%s
AccuracySec=1s

[Install]
WantedBy=timers.target
`, description, calendar)
}

func (r *record) laravelFolder() string {
	return filepath.Join(r.Root, filepath.FromSlash(r.Laravel.Path))
}

// artisan usa il php della riga di comando, che writeCLI tiene aggiornato.
func (r *record) artisan() string {
	return filepath.Join(system.Home(), "cli", "bin", "php") + " artisan"
}

func (r *record) usesHorizon() bool {
	root, err := os.OpenRoot(r.Root)
	if err != nil {
		return false
	}
	defer root.Close()
	return requires(root, r.Laravel.Path, "laravel/horizon")
}

// command: Horizon ha la sua configurazione e avvia da sé i worker.
func (q laravelQueue) command(horizon bool) string {
	if horizon {
		return "horizon --no-interaction --no-ansi"
	}
	command := fmt.Sprintf("queue:work --no-interaction --no-ansi --tries=%d --timeout=%d --memory=%d", q.Tries, q.Timeout, q.MemoryMB)
	if q.Queues != "" {
		command += " --queue=" + q.Queues
	}
	if q.Mode != "always" {
		command += " --stop-when-empty"
	}
	if q.MaxJobs != nil {
		command += " --max-jobs=" + strconv.Itoa(*q.MaxJobs)
	}
	if q.MaxTime != nil {
		command += " --max-time=" + strconv.Itoa(*q.MaxTime)
	}
	return command
}

// laravelService ha le stesse protezioni degli script di deploy: vedi gitUnit.
// Senza le dipendenze, ad esempio prima del primo deploy, non parte. Con 12 esce un
// worker che ha superato la memoria: riparte, non è un errore.
func (r *record) laravelService(description, version, command, service, unit, install string) string {
	home, cli := siteData(r.User), filepath.Join(system.Home(), "cli")
	return fmt.Sprintf(`# Creato da Nyra: viene riscritto dal pannello.
# %[1]s
[Unit]
Description=%[2]s (Nyra)
After=network-online.target
Wants=network-online.target
ConditionPathExists=%[3]s/vendor/autoload.php
StartLimitIntervalSec=0
%[4]s
[Service]
%[5]sUser=%[6]s
Group=%[6]s
WorkingDirectory=%[3]s
ExecStart=%[7]s
Environment=HOME=%[8]s LANG=C.UTF-8 LC_ALL=C.UTF-8
Environment=PATH=%[8]s/bin:%[8]s/.local/bin:%[9]s/bin:/usr/local/bin:/usr/bin:/bin
BindReadOnlyPaths=%[10]s:%[9]s
SyslogIdentifier=laravel
SyslogLevel=notice
LogLevelMax=notice
TimeoutStopSec=%[11]d
Nice=5
OOMScoreAdjust=500
SuccessExitStatus=12
NoNewPrivileges=true
CapabilityBoundingSet=
PrivateTmp=true
PrivateDevices=true
ProtectHome=true
ProtectSystem=strict
ReadWritePaths=%[12]s %[8]s
%[13]s`, version, description, r.laravelFolder(), unit, service, r.User, command, home, cli, cliDir(r.User), laravelStop, r.Root, install)
}

var systemdVersion = sync.OnceValue(func() int {
	stdout, _, _ := system.Exec(nil, "systemctl", "--version")
	fields := strings.Fields(stdout) // "systemd 257 (257.4-1ubuntu3)"
	if len(fields) < 2 {
		return 0
	}
	digits, _, _ := strings.Cut(fields[1], ".")
	version, _ := strconv.Atoi(digits)
	return version
})

func systemUnit(name string) string { return "/etc/systemd/system/" + name }

// current sono i file che ci sono adesso.
func (g laravelGroup) current() map[string]string {
	out := map[string]string{}
	for _, name := range g.names {
		if content, err := os.ReadFile(systemUnit(name)); err == nil {
			out[name] = string(content)
		}
	}
	return out
}

// remove ferma e toglie i servizi. Un job in corso ha laravelStop secondi.
func (g laravelGroup) remove(current map[string]string) error {
	if len(current) == 0 {
		return nil
	}
	stop := []string{"stop"}
	for _, name := range g.names {
		if current[name] == "" {
			continue
		}
		if strings.Contains(current[name], "[Install]") {
			if err := systemctl("disable", name); err != nil {
				return err
			}
		}
		stop = append(stop, strings.Replace(name, "@.", "@*.", 1))
	}
	if err := systemctl(stop...); err != nil {
		return err
	}
	for name := range current {
		if err := remove(systemUnit(name)); err != nil {
			return err
		}
	}
	return systemctl("daemon-reload")
}

func (g laravelGroup) apply() error {
	current := g.current()
	if maps.Equal(current, g.units) {
		return nil
	}
	if err := g.remove(current); err != nil || g.start == "" {
		return err
	}
	for name, content := range g.units {
		if err := system.WriteAtomic(systemUnit(name), []byte(content), 0o644); err != nil {
			return err
		}
	}
	return errors.Join(systemctl("daemon-reload"), systemctl("enable", g.start), systemctl("start", "--no-block", g.start))
}

// syncLaravel allinea i servizi alle impostazioni, toccando solo quelli cambiati.
// Va chiamata tenendo mu.
func (r *record) syncLaravel() error {
	groups, err := r.laravelGroups()
	if err != nil {
		return err
	}
	if slices.ContainsFunc(groups, func(g laravelGroup) bool { return g.start != "" }) {
		// il punto in cui i servizi montano i comandi
		if err := errors.Join(os.MkdirAll(filepath.Join(system.Home(), "cli"), 0o755), r.writeCLI()); err != nil {
			return err
		}
	}
	for _, group := range groups {
		err = errors.Join(err, group.apply())
	}
	return err
}

// reloadLaravel fa usare alle code il codice appena cambiato: ogni worker finisce
// il job che sta eseguendo e riparte. Va chiamata tenendo mu.
func (r *record) reloadLaravel() error {
	if err := r.syncLaravel(); err != nil || !r.runsQueue() {
		return err
	}
	worker := r.laravelName("queue.service")
	// il segnale al solo processo principale: i job possono avviarne altri. Se
	// non è acceso non c'è niente da fare
	system.Exec(nil, "systemctl", "kill", "--kill-who=main", "--signal=SIGTERM", worker)
	if strings.Contains(laravelGroup{names: []string{worker}}.current()[worker], "[Install]") {
		// spento se finora mancavano le dipendenze
		return systemctl("start", "--no-block", worker)
	}
	return nil
}

func (r *record) runsQueue() bool {
	return r.Kind == "php" && r.User != "" && r.Laravel.active() && r.Laravel.Queue.Enabled && isEnabled(r.Domain)
}

func (r *record) laravelJournal(source string) string {
	if source == "scheduler" {
		return r.laravelName("schedule@*.service")
	}
	return r.laravelName("queue.service")
}

// ------------------------------------------------------------------ stato

func (r *record) laravelStatus() (schedulerStatus, queueStatus) {
	settings := r.laravelSettings()
	scheduler := schedulerStatus{Enabled: settings.Scheduler}
	queue := queueStatus{laravelQueue: settings.Queue, State: "stopped"}
	if !r.Laravel.active() {
		return scheduler, queue
	}
	worker := r.laravelName("queue.service")
	units := unitStates(r.laravelName("schedule.timer"), r.laravelName("queue.timer"), worker)
	timer := units[r.laravelName("schedule.timer")]
	scheduler.Active = timer["ActiveState"] == "active"
	scheduler.LastRun = systemdTime(timer["LastTriggerUSec"])
	if settings.Queue.Enabled {
		queue.State = queueState(units[worker], units[r.laravelName("queue.timer")]["ActiveState"] == "active")
		if queue.State == "running" {
			queue.Memory = stack.RunningService(worker).Memory
		}
	}
	return scheduler, queue
}

// queueState: su richiesta il servizio è di tipo oneshot, che mentre lavora è
// "activating"; con SubState "auto-restart" è invece un worker che è caduto.
func queueState(worker map[string]string, timer bool) string {
	switch state := worker["ActiveState"]; {
	case state == "failed" || worker["SubState"] == "auto-restart" && worker["Result"] != "success":
		return "failed"
	case state == "active" || state == "activating" || state == "deactivating" || state == "reloading":
		return "running"
	case timer:
		return "waiting"
	}
	return "stopped"
}

// systemdTime converte una data di unitStates, nil se non c'è.
func systemdTime(value string) *string {
	at, err := time.Parse("Mon 2006-01-02 15:04:05 UTC", value)
	if err != nil {
		return nil
	}
	out := at.Format("2006-01-02T15:04:05.000Z")
	return &out
}

// unitStates: le date sono in UTC. Niente --timestamp=unix: Ubuntu 22.04 non lo
// accetta e fino a systemd 257 non vale per LastTriggerUSec.
func unitStates(names ...string) map[string]map[string]string {
	args := append([]string{"TZ=UTC", "systemctl", "show", "--no-pager", "--property=Id,ActiveState,SubState,Result,LastTriggerUSec"}, names...)
	stdout, _, _ := system.Exec(nil, "env", args...)
	out := map[string]map[string]string{}
	for block := range strings.SplitSeq(stdout, "\n\n") {
		unit := map[string]string{}
		for line := range strings.Lines(block) {
			if name, value, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
				unit[name] = value
			}
		}
		out[unit["Id"]] = unit
	}
	return out
}

// ------------------------------------------------------------- operazioni

// WriteLaravel accende o spegne attività pianificate e code.
func WriteLaravel(request *protocol.Request) (any, error) {
	payload := request.Operation.Payload
	mu.Lock()
	defer mu.Unlock()
	r := readRecord(payload.String("domain"))
	if r == nil {
		return nil, errNotFound
	}
	if problem := r.laravelProblem(); problem != "" {
		return nil, errors.New(problem)
	}
	previous := r.Laravel
	input, _ := payload.Object("queue")
	next := &laravelSettings{Path: r.laravelSettings().Path, Scheduler: payload.Bool("scheduler", false), Queue: laravelQueue{
		Enabled: input.Bool("enabled", false), Mode: input.String("mode"), Queues: input.String("queues"),
		Tries: *input.OptionalInt("tries"), Timeout: *input.OptionalInt("timeout"), MemoryMB: *input.OptionalInt("memoryMb"),
		MaxJobs: input.OptionalInt("maxJobs"), MaxTime: input.OptionalInt("maxTime"),
	}}
	if next.active() { // spegnere si può anche se il progetto non c'è più
		dir, found := r.laravelDir()
		if !found {
			return nil, errors.New("nella cartella del sito non c'è un progetto Laravel")
		}
		next.Path = dir
	}
	r.Laravel = next
	if err := r.saveSettings(); err != nil {
		return nil, err
	}
	if err := r.syncLaravel(); err != nil {
		r.Laravel = previous
		return nil, errors.Join(err, r.saveSettings(), r.syncLaravel())
	}
	if next.active() && !isEnabled(r.Domain) {
		return result("Il sito è sospeso: attività e code partiranno quando lo riattivi."), nil
	}
	return result(""), nil
}

//go:embed laravelqueue.php
var laravelQueueScript string

const (
	laravelMarker    = "\x1eNYRA"
	maxLaravelFailed = 100
)

type laravelFailed struct {
	Pending []struct {
		Queue string `json:"queue"`
		Size  int    `json:"size"`
	} `json:"pending"`
	Total int `json:"total"`
	Jobs  []struct {
		ID         string `json:"id"`
		Name       string `json:"name"`
		Connection string `json:"connection"`
		Queue      string `json:"queue"`
		FailedAt   string `json:"failedAt"`
		Error      string `json:"error"`
	} `json:"jobs"`
}

// LaravelFailed legge i job falliti e quelli in attesa. Lo fa uno script che usa
// le classi di Laravel, perché queue:failed ha un formato solo da leggere a occhio.
func LaravelFailed(request *protocol.Request) (any, error) {
	r, dir, err := laravelProject(request.Operation.Payload.String("domain"))
	if err != nil {
		return nil, err
	}
	script := "printf %s " + quote(strings.ReplaceAll(laravelQueueScript, "\r\n", "\n")) + " >/tmp/nyra-queue.php\n" +
		"php -d memory_limit=512M /tmp/nyra-queue.php " + quote(r.laravelSettings().Queue.Queues) + " " + strconv.Itoa(maxLaravelFailed)
	stdout, err := r.quick(dir, script, quickLaravel)
	if err != nil {
		return nil, err
	}
	return parseFailed(stdout)
}

func parseFailed(output string) (*laravelFailed, error) {
	_, text, found := strings.Cut(output, laravelMarker)
	var out struct {
		laravelFailed
		Problem string `json:"problem"`
	}
	if !found || json.NewDecoder(strings.NewReader(text)).Decode(&out) != nil {
		return nil, errors.New("Laravel non ha restituito l'elenco dei job")
	}
	if out.Problem != "" {
		return nil, errors.New("Laravel non riesce a leggere i job falliti: " + out.Problem)
	}
	return &out.laravelFailed, nil
}

func RunLaravelFailed(request *protocol.Request) (any, error) {
	payload := request.Operation.Payload
	r, dir, err := laravelProject(payload.String("domain"))
	if err != nil {
		return nil, err
	}
	ids, action := payload.Strings("ids"), payload.String("action")
	command := "php artisan --no-interaction --no-ansi "
	switch action {
	case "retry-all":
		command += "queue:retry all"
	case "flush":
		command += "queue:flush"
	default:
		if len(ids) == 0 {
			return nil, errors.New("scegli almeno un job")
		}
		if action == "retry" {
			command += "queue:retry " + strings.Join(ids, " ")
		} else { // ne accetta uno alla volta
			command = "set -e\nfor id in " + strings.Join(ids, " ") + "; do " + command + `queue:forget "$id"; done`
		}
	}
	_, err = r.quick(dir, command, 25*time.Second)
	return nil, err
}
