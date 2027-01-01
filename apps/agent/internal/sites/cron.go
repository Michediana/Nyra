package sites

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"nyra/agent/internal/protocol"
	"nyra/agent/internal/stack"
	"nyra/agent/internal/system"
)

// Le attività pianificate di un sito si scrivono come in un crontab, ma le avvia
// systemd: con l'utente del sito e le protezioni degli script di deploy, senza un
// demone in più e con il log di ognuna separato. Ci sono solo finché il sito è
// abilitato.

type cronJob struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Schedule string `json:"schedule"`
	Command  string `json:"command"`
	Enabled  bool   `json:"enabled"`
}

const maxCronJobs = 50

// cronFile: i comandi possono contenere password, quindi non stanno in site.json né
// nei servizi, che ogni utente del server può leggere.
func (r *record) cronFile(name string) string { return filepath.Join(siteDir(r.Domain), "cron", name) }

func (r *record) cronName(id string) string { return "nyra-" + r.User + "-cron-" + id }

func (r *record) hasCron() bool { return exists(r.cronFile("jobs.json")) }

func (r *record) cronJobs() ([]cronJob, error) {
	content, err := os.ReadFile(r.cronFile("jobs.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return []cronJob{}, nil
	}
	if err != nil {
		return nil, err
	}
	jobs := []cronJob{}
	return jobs, json.Unmarshal(content, &jobs)
}

func (r *record) saveCronJobs(jobs []cronJob) error {
	content, err := json.MarshalIndent(jobs, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(r.cronFile(""), 0o700); err != nil {
		return err
	}
	return system.WriteAtomic(r.cronFile("jobs.json"), content, 0o600)
}

func (r *record) cronProblem() string {
	switch {
	case r.Kind == "proxy":
		return "Un sito proxy non ha una cartella in cui eseguire comandi."
	case r.User == "" || stack.Simulated():
		return "Serve l'nginx installato dall'App Store di Nyra."
	}
	return ""
}

func (r *record) cronTimer(job cronJob, schedule *cronSchedule) string {
	lines := ""
	for _, calendar := range schedule.calendars() {
		lines += "OnCalendar=" + calendar + "\n"
	}
	return fmt.Sprintf(`# Creato da Nyra: viene riscritto dal pannello.
[Unit]
Description=Cron %s di %s (Nyra)

[Timer]
%sAccuracySec=1s

[Install]
WantedBy=timers.target
`, strings.ReplaceAll(job.Name, "%", "%%"), r.Domain, lines)
}

// cronService: lo script arriva dallo stdin, che systemd apre come root, quindi il
// comando non si vede dal servizio. Inizio ed esito restano in un file, perché
// systemd li dimentica a ogni riavvio.
func (r *record) cronService(job cronJob) string {
	home, cli := siteData(r.User), filepath.Join(system.Home(), "cli")
	// i lavori lasciati in background continuano: il servizio finisce con loro
	exit := "ExitType=cgroup"
	if systemdVersion() < 250 {
		exit = "KillMode=process"
	}
	return fmt.Sprintf(`# Creato da Nyra: viene riscritto dal pannello.
[Unit]
Description=Cron %[1]s di %[2]s (Nyra)
After=network-online.target
Wants=network-online.target
StartLimitIntervalSec=0

[Service]
Type=exec
%[3]s
RuntimeMaxSec=86400
User=%[4]s
Group=%[4]s
WorkingDirectory=%[5]s
ExecStartPre=+/bin/sh -c "date +%%%%s >%[6]s"
ExecStart=/bin/bash -s
ExecStopPost=+/bin/sh -c "echo $$SERVICE_RESULT $$EXIT_STATUS $$(date +%%%%s) >>%[6]s"
StandardInput=file:%[7]s
StandardOutput=journal
StandardError=journal
Environment=HOME=%[8]s LANG=C.UTF-8 LC_ALL=C.UTF-8
Environment=PATH=%[8]s/bin:%[8]s/.local/bin:%[9]s/bin:/usr/local/bin:/usr/bin:/bin
BindReadOnlyPaths=%[10]s:%[9]s
SyslogIdentifier=cron
SyslogLevel=notice
LogLevelMax=notice
TimeoutStopSec=15
Nice=5
OOMScoreAdjust=500
NoNewPrivileges=true
CapabilityBoundingSet=
PrivateTmp=true
PrivateDevices=true
ProtectHome=true
ProtectSystem=strict
ReadWritePaths=%[5]s %[8]s
`, strings.ReplaceAll(job.Name, "%", "%%"), r.Domain, exit, r.User, r.Root, r.cronFile(job.ID+".last"),
		r.cronFile(job.ID+".sh"), home, cli, cliDir(r.User))
}

// syncCron allinea i servizi alle attività salvate. Quella in corso non si
// interrompe, a meno che venga tolta. Va chiamata tenendo mu.
func (r *record) syncCron() error {
	if r.User == "" || stack.Simulated() {
		return nil
	}
	units, scripts, timers := map[string]string{}, map[string]string{}, []string{}
	if r.hasCron() && r.cronProblem() == "" && isEnabled(r.Domain) {
		jobs, err := r.cronJobs()
		if err != nil {
			return err
		}
		environment := ""
		if r.Kind == "node" {
			environment = r.readEnv().exports()
		}
		for _, job := range jobs {
			schedule, err := parseCron(job.Schedule)
			if err != nil {
				return fmt.Errorf("%s: %w", job.Name, err)
			}
			// tra graffe bash lo legge tutto prima di cominciare: i comandi non ne consumano il resto
			scripts[r.cronFile(job.ID+".sh")] = "{\n" + environment + job.Command + "\nexit\n} </dev/null\n"
			// anche se spenta, il servizio serve per eseguirla a mano
			units[r.cronName(job.ID)+".service"] = r.cronService(job)
			if job.Enabled {
				units[r.cronName(job.ID)+".timer"] = r.cronTimer(job, schedule)
			}
		}
	}
	present, err := filepath.Glob(systemUnit(r.cronName("*")))
	if err != nil {
		return err
	}
	var failures []error
	reload := false
	for _, path := range present {
		name := filepath.Base(path)
		if units[name] != "" {
			continue
		}
		verb := []string{"stop", name}
		if strings.HasSuffix(name, ".timer") {
			verb = []string{"disable", "--now", name}
		}
		failures = append(failures, systemctl(verb...), remove(path))
		reload = true
	}
	if len(units) > 0 {
		if err := errors.Join(os.MkdirAll(filepath.Join(system.Home(), "cli"), 0o755), r.writeCLI()); err != nil {
			return errors.Join(append(failures, err)...)
		}
	}
	for path, content := range scripts {
		if current, err := os.ReadFile(path); err != nil || string(current) != content {
			failures = append(failures, system.WriteAtomic(path, []byte(content), 0o600))
		}
	}
	for name, content := range units {
		changed, err := writeUnit(systemUnit(name), content)
		failures = append(failures, err)
		reload = reload || changed
		if changed && strings.HasSuffix(name, ".timer") {
			timers = append(timers, name)
		}
	}
	if reload {
		failures = append(failures, systemctl("daemon-reload"))
	}
	for _, name := range timers {
		failures = append(failures, systemctl("enable", name), systemctl("restart", name))
	}
	return errors.Join(failures...)
}

// ------------------------------------------------------------- operazioni

type cronStatus struct {
	cronJob
	Command     *string `json:"command"`
	Running     bool    `json:"running"`
	Next        *string `json:"nextRunAt"`
	LastStarted *string `json:"lastStartedAt"`
	LastEnded   *string `json:"lastFinishedAt"`
	LastSuccess *bool   `json:"lastSuccess"`
	LastError   string  `json:"lastError"`
}

func isoTime(at time.Time) *string {
	text := at.UTC().Format("2006-01-02T15:04:05.000Z")
	return &text
}

// readLast legge ciò che ha annotato il servizio: una riga con l'inizio, una con
// l'esito.
func (s *cronStatus) readLast(content string) {
	started, rest, _ := strings.Cut(content, "\n")
	seconds, err := strconv.ParseInt(strings.TrimSpace(started), 10, 64)
	if err != nil {
		return
	}
	s.LastStarted = isoTime(time.Unix(seconds, 0))
	fields := strings.Fields(rest)
	if len(fields) < 2 { // in corso, o interrotta da uno spegnimento improvviso
		return
	}
	if seconds, err = strconv.ParseInt(fields[len(fields)-1], 10, 64); err != nil {
		return
	}
	success := fields[0] == "success"
	s.LastEnded, s.LastSuccess = isoTime(time.Unix(seconds, 0)), &success
	switch {
	case success:
	case fields[0] == "timeout":
		s.LastError = "timeout"
	case len(fields) == 3:
		s.LastError = fields[1]
	default:
		s.LastError = fields[0]
	}
}

func CronJobs(request *protocol.Request) (any, error) {
	mu.Lock()
	defer mu.Unlock()
	r := readRecord(request.Operation.Payload.String("domain"))
	if r == nil {
		return nil, errNotFound
	}
	out := struct {
		Problem  *string      `json:"problem"`
		Timezone string       `json:"timezone"`
		Jobs     []cronStatus `json:"jobs"`
	}{Timezone: timezone(), Jobs: []cronStatus{}}
	if problem := r.cronProblem(); problem != "" {
		out.Problem = &problem
		return out, nil
	}
	jobs, err := r.cronJobs()
	if err != nil {
		return nil, err
	}
	names := []string{}
	for _, job := range jobs {
		names = append(names, r.cronName(job.ID)+".service")
	}
	states := map[string]map[string]string{}
	if len(names) > 0 {
		states = unitStates(names...)
	}
	for i, job := range jobs {
		status := cronStatus{cronJob: job}
		if request.Identity.Role == "admin" {
			status.Command = &job.Command
		}
		state := states[names[i]]["ActiveState"]
		status.Running = state == "active" || state == "activating" || state == "deactivating"
		if job.Enabled && isEnabled(r.Domain) {
			if schedule, err := parseCron(job.Schedule); err == nil {
				status.Next = isoTime(schedule.next(time.Now()))
			}
		}
		if content, err := os.ReadFile(r.cronFile(job.ID + ".last")); err == nil {
			status.readLast(string(content))
		}
		out.Jobs = append(out.Jobs, status)
	}
	return out, nil
}

func timezone() string {
	if target, err := os.Readlink("/etc/localtime"); err == nil {
		if _, name, found := strings.Cut(filepath.ToSlash(target), "zoneinfo/"); found {
			return name
		}
	}
	name, _ := time.Now().Zone()
	return name
}

// changeCron applica una modifica all'elenco e, se non riesce, la annulla.
func changeCron(domain string, change func([]cronJob) ([]cronJob, error)) (any, error) {
	mu.Lock()
	defer mu.Unlock()
	r := readRecord(domain)
	if r == nil {
		return nil, errNotFound
	}
	if problem := r.cronProblem(); problem != "" {
		return nil, errors.New(problem)
	}
	previous, err := r.cronJobs()
	if err != nil {
		return nil, err
	}
	next, err := change(slices.Clone(previous))
	if err != nil {
		return nil, err
	}
	if err := r.saveCronJobs(next); err != nil {
		return nil, err
	}
	if err := r.syncCron(); err != nil {
		return nil, errors.Join(err, r.saveCronJobs(previous), r.syncCron())
	}
	for _, job := range previous {
		if !slices.ContainsFunc(next, func(other cronJob) bool { return other.ID == job.ID }) {
			if err := errors.Join(remove(r.cronFile(job.ID+".sh")), remove(r.cronFile(job.ID+".last"))); err != nil {
				return nil, err
			}
		}
	}
	if len(next) > 0 && !isEnabled(domain) {
		return result("Il sito è sospeso: le attività partiranno quando lo riattivi."), nil
	}
	return result(""), nil
}

var errNoCron = errors.New("attività non trovata")

func SaveCron(request *protocol.Request) (any, error) {
	payload := request.Operation.Payload
	job := cronJob{Name: payload.String("name"), Schedule: strings.Join(strings.Fields(payload.String("schedule")), " "),
		Command: strings.TrimSpace(payload.String("command")), Enabled: payload.Bool("enabled", true)}
	if job.Command == "" {
		return nil, errors.New("scrivi il comando da eseguire")
	}
	if _, err := parseCron(job.Schedule); err != nil {
		return nil, err
	}
	return changeCron(payload.String("domain"), func(jobs []cronJob) ([]cronJob, error) {
		if id := payload.OptionalString("id"); id != nil {
			index := slices.IndexFunc(jobs, func(other cronJob) bool { return other.ID == *id })
			if index < 0 {
				return nil, errNoCron
			}
			job.ID = *id
			jobs[index] = job
			return jobs, nil
		}
		if len(jobs) >= maxCronJobs {
			return nil, fmt.Errorf("un sito può avere al massimo %d attività", maxCronJobs)
		}
		job.ID = strings.ToLower(rand.Text()[:8])
		return append(jobs, job), nil
	})
}

func DeleteCron(request *protocol.Request) (any, error) {
	payload := request.Operation.Payload
	return changeCron(payload.String("domain"), func(jobs []cronJob) ([]cronJob, error) {
		kept := slices.DeleteFunc(slices.Clone(jobs), func(job cronJob) bool { return job.ID == payload.String("id") })
		if len(kept) == len(jobs) {
			return nil, errNoCron
		}
		return kept, nil
	})
}

// cronJob cerca un'attività del sito indicato nella richiesta.
func findCron(payload protocol.Object) (*record, string, error) {
	r := readRecord(payload.String("domain"))
	if r == nil {
		return nil, "", errNotFound
	}
	jobs, err := r.cronJobs()
	if err != nil {
		return nil, "", err
	}
	id := payload.String("id")
	if r.cronProblem() != "" || !slices.ContainsFunc(jobs, func(job cronJob) bool { return job.ID == id }) {
		return nil, "", errNoCron
	}
	return r, r.cronName(id) + ".service", nil
}

// RunCron avvia subito un'attività, anche spenta, o interrompe quella in corso.
func RunCron(request *protocol.Request) (any, error) {
	mu.Lock()
	defer mu.Unlock()
	payload := request.Operation.Payload
	r, service, err := findCron(payload)
	if err != nil {
		return nil, err
	}
	if !payload.Bool("running", true) {
		return nil, systemctl("stop", "--no-block", service)
	}
	if !isEnabled(r.Domain) {
		return nil, errors.New("il sito è sospeso: riattivalo per eseguire le sue attività")
	}
	return nil, systemctl("start", "--no-block", service)
}

func CronLogs(request *protocol.Request) (any, error) {
	payload := request.Operation.Payload
	_, service, err := findCron(payload)
	if err != nil {
		return nil, err
	}
	return map[string]any{"logs": journal(payloadLines(payload), service)}, nil
}
