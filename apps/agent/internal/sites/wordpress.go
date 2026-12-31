package sites

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"nyra/agent/internal/jobs"
	"nyra/agent/internal/protocol"
	"nyra/agent/internal/stack"
	"nyra/agent/internal/system"
)

// La scheda WordPress di un sito PHP: ciò che fa il WP Toolkit di Plesk, con WP-CLI
// e i pezzi di Nyra. WP-CLI gira con l'utente del sito e le protezioni degli script
// di deploy. Le operazioni lunghe sono in wordpressjobs.go, copie e cloni in
// wordpresscopy.go, le misure di sicurezza in wordpresssecurity.go.

//go:embed wordpress.php
var wpInspect string

const wpMarker = "NYRA_WORDPRESS:"

const quickWordPress = 25 * time.Second // il pannello si arrende dopo 30

// wpSettings è ciò che Nyra sa di un WordPress oltre a ciò che c'è nei suoi file.
type wpSettings struct {
	// WebPath è la sua cartella sul web, "" o "blog": serve alle regole di nginx
	WebPath string `json:"webPath,omitempty"`
	// Measures sono le misure di sicurezza che applica nginx
	Measures []string `json:"measures,omitempty"`
	// ProtectUser: per vedere il sito serve una password, che sta in htpasswd
	ProtectUser string `json:"protectUser,omitempty"`
	// CronID è l'attività di Nyra che sostituisce wp-cron
	CronID string `json:"cronId,omitempty"`
	Auto   wpAuto `json:"auto,omitzero"`
}

// wpAuto: con Managed gli aggiornamenti automatici li fa Nyra, di notte e con un
// punto di ripristino, al posto di WordPress.
type wpAuto struct {
	Managed bool   `json:"managed"`
	Core    string `json:"core"` // none, minor o all
	Plugins bool   `json:"plugins"`
	Themes  bool   `json:"themes"`
}

func (r *record) wp() wpSettings {
	if r.WordPress == nil {
		return wpSettings{Auto: wpAuto{Core: "minor"}}
	}
	out := *r.WordPress
	if out.Auto.Core == "" {
		out.Auto.Core = "minor"
	}
	return out
}

func (r *record) wordpressProblem() string {
	switch {
	case r.Kind != "php":
		return "WordPress richiede un sito PHP."
	case r.User == "" || stack.Simulated():
		return "Serve l'nginx installato dall'App Store di Nyra."
	}
	return ""
}

var wpFolder = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9_.-]*$`)

// wordpressDir trova WordPress nella cartella pubblica o in una sua sottocartella.
// dir è relativa alla cartella del sito.
func (r *record) wordpressDir() (dir string, found bool) {
	root, err := os.OpenRoot(r.Root)
	if err != nil {
		return "", false
	}
	defer root.Close()
	is := func(dir string) bool {
		return isRegular(root, path.Join(dir, "wp-load.php")) && isRegular(root, path.Join(dir, "wp-includes/version.php"))
	}
	if is(r.PublicDir) {
		return r.PublicDir, true
	}
	folder, err := root.Open(path.Join(".", r.PublicDir))
	if err != nil {
		return "", false
	}
	entries, _ := folder.ReadDir(500)
	folder.Close()
	names := []string{}
	for _, entry := range entries {
		if entry.IsDir() && wpFolder.MatchString(entry.Name()) {
			names = append(names, entry.Name())
		}
	}
	slices.Sort(names)
	for _, name := range names {
		if dir := path.Join(r.PublicDir, name); is(dir) {
			return dir, true
		}
	}
	return "", false
}

// webPath è la cartella vista dal web.
func (r *record) webPath(dir string) string {
	return strings.Trim(strings.TrimPrefix(dir, r.PublicDir), "/")
}

var wpVersion = regexp.MustCompile(`\$wp_version\s*=\s*'([0-9A-Za-z.-]{1,40})'`)

func (r *record) wordpressVersion(dir string) string {
	root, err := os.OpenRoot(r.Root)
	if err != nil {
		return ""
	}
	defer root.Close()
	content, err := readSmall(root, path.Join(dir, "wp-includes/version.php"))
	if err != nil {
		return ""
	}
	if match := wpVersion.FindSubmatch(content); match != nil {
		return string(match[1])
	}
	return ""
}

// wordpressSite è il sito con il suo WordPress, per le operazioni che ne hanno bisogno.
func wordpressSite(domain string) (r *record, dir string, err error) {
	if r = readRecord(domain); r == nil {
		return nil, "", errNotFound
	}
	if problem := r.wordpressProblem(); problem != "" {
		return nil, "", errors.New(problem)
	}
	dir, found := r.wordpressDir()
	if !found {
		return nil, "", errors.New("nella cartella del sito non c'è WordPress")
	}
	return r, dir, nil
}

// wpRun esegue uno script con WP-CLI e aspetta. Non va chiamata tenendo mu.
func (r *record) wpRun(dir, script string, timeout time.Duration) (string, error) {
	if err := stack.EnsureWPCLI(func(string) {}); err != nil {
		return "", fmt.Errorf("WP-CLI non è disponibile: %w", err)
	}
	return r.quickAs("WordPress", dir, "set -eu\n"+script, timeout)
}

// --------------------------------------------------------------- lettura

type wpUpdate struct {
	Slug    string  `json:"slug"`
	Name    string  `json:"name"`
	Version string  `json:"version"`
	Active  bool    `json:"active"`
	Parent  bool    `json:"parent"` // solo i temi: quello attivo dipende da lui
	Update  *string `json:"update"`
}

type wpAdmin struct {
	ID    int    `json:"id"`
	Login string `json:"login"`
	Email string `json:"email"`
}

type wpDebug struct {
	Enabled bool `json:"enabled"`
	Log     bool `json:"log"`
	Display bool `json:"display"`
	Scripts bool `json:"scripts"`
	Queries bool `json:"queries"`
}

// wpInfo è ciò che risponde wordpress.php.
type wpInfo struct {
	Version   string `json:"version"`
	Title     string `json:"title"`
	URL       string `json:"url"`
	Home      string `json:"home"`
	Locale    string `json:"locale"`
	Multisite bool   `json:"multisite"`
	Core      struct {
		Minor *string `json:"minor"`
		Major *string `json:"major"`
	} `json:"core"`
	Plugins          []wpUpdate `json:"plugins"`
	Themes           []wpUpdate `json:"themes"`
	Admins           []wpAdmin  `json:"admins"`
	Maintenance      bool       `json:"maintenance"`
	Indexing         bool       `json:"indexing"`
	Debug            wpDebug    `json:"debug"`
	CronDisabled     bool       `json:"cronDisabled"`
	UpdaterDisabled  bool       `json:"updaterDisabled"`
	AutomaticPlugins int        `json:"automaticPlugins"`
	Database         struct {
		Name   string `json:"name"`
		Host   string `json:"host"`
		Prefix string `json:"prefix"`
	} `json:"database"`
	Pages []string        `json:"pages"`
	Safe  map[string]bool `json:"safe"`
}

func outdated(list []wpUpdate) []string {
	out := []string{}
	for _, item := range list {
		if item.Update != nil {
			out = append(out, item.Slug)
		}
	}
	return out
}

func parseWordPress(output string) (*wpInfo, error) {
	_, content, found := strings.Cut(output, wpMarker)
	var info wpInfo
	if !found || json.NewDecoder(strings.NewReader(content)).Decode(&info) != nil {
		return nil, errors.New("WordPress non ha risposto come previsto")
	}
	return &info, nil
}

const wpRefresh = `wp eval 'delete_site_transient("update_plugins"); delete_site_transient("update_themes"); wp_version_check(array(), true); wp_update_plugins(); wp_update_themes();' >/dev/null || echo "controllo degli aggiornamenti non riuscito" >&2
`

// inspect chiede a WordPress com'è messo, e aggiorna il riassunto per l'elenco.
func (r *record) inspect(dir string, refresh bool) (*wpInfo, error) {
	script := "printf %s " + quote(wpInspect) + " >/tmp/nyra.php\nwp --skip-plugins --skip-themes eval-file /tmp/nyra.php\n"
	if refresh { // con i plugin: quelli a pagamento cercano da sé i propri aggiornamenti
		script = wpRefresh + script
	}
	output, err := r.wpRun(dir, script, quickWordPress)
	var info *wpInfo
	if err == nil {
		info, err = parseWordPress(output)
	}
	changeSummary(r.Domain, func(s *wpSummary) {
		if err != nil {
			message, _, _ := strings.Cut(strings.TrimPrefix(err.Error(), errLaravel.Error()+":\n"), "\n")
			s.Error = &message
			return
		}
		s.Error, s.Title, s.Version = nil, info.Title, info.Version
		s.Core = info.Core.Minor != nil || info.Core.Major != nil
		s.Plugins, s.Themes = len(outdated(info.Plugins)), len(outdated(info.Themes))
		if refresh {
			s.CheckedAt = isoTime(time.Now())
		}
	})
	return info, err
}

// wpSummary è ciò che serve all'elenco di tutti i WordPress, senza interrogarli.
type wpSummary struct {
	Title     string  `json:"title"`
	Version   string  `json:"version"`
	Core      bool    `json:"core"`
	Plugins   int     `json:"plugins"`
	Themes    int     `json:"themes"`
	CheckedAt *string `json:"checkedAt"`
	Error     *string `json:"error"`
	// AutoError è l'ultimo aggiornamento automatico non riuscito, AutoKey quali
	// aggiornamenti erano: gli stessi non si ritentano ogni notte
	AutoError *string `json:"autoError"`
	AutoKey   string  `json:"autoKey,omitempty"`
}

func summaryFile(domain string) string { return filepath.Join(siteDir(domain), "wordpress.json") }

func readSummary(domain string) wpSummary {
	var out wpSummary
	if content, err := os.ReadFile(summaryFile(domain)); err == nil {
		_ = json.Unmarshal(content, &out)
	}
	return out
}

func changeSummary(domain string, change func(*wpSummary)) {
	mu.Lock()
	defer mu.Unlock()
	if !exists(siteFile(domain)) {
		return
	}
	summary := readSummary(domain)
	change(&summary)
	if content, err := json.Marshal(summary); err == nil {
		_ = system.WriteAtomic(summaryFile(domain), content, 0o600)
	}
}

func ListWordPress(*protocol.Request) (any, error) {
	type item struct {
		Domain string `json:"domain"`
		wpSummary
		JobID   *string `json:"jobId"`
		Managed bool    `json:"managed"`
		Enabled bool    `json:"enabled"`
	}
	out := []item{}
	for _, r := range records() {
		if r.wordpressProblem() != "" {
			continue
		}
		dir, found := r.wordpressDir()
		if !found {
			continue
		}
		summary := readSummary(r.Domain)
		summary.Version, summary.AutoKey = r.wordpressVersion(dir), ""
		out = append(out, item{r.Domain, summary, wpJobs.running(r.Domain), r.wp().Auto.Managed, isEnabled(r.Domain)})
	}
	return map[string]any{"sites": out}, nil
}

func ReadWordPress(request *protocol.Request) (any, error) {
	payload := request.Operation.Payload
	r := readRecord(payload.String("domain"))
	if r == nil {
		return nil, errNotFound
	}
	type result struct {
		Problem   *string     `json:"problem"`
		Path      *string     `json:"path"`
		Version   string      `json:"version"`
		JobID     *string     `json:"jobId"`
		Error     *string     `json:"error"`
		Info      *wpInfo     `json:"info"`
		Measures  []wpMeasure `json:"measures"`
		Points    []wpPoint   `json:"points"`
		Protect   *string     `json:"protectUser"`
		Cron      bool        `json:"cron"`
		Auto      wpAuto      `json:"auto"`
		AutoError *string     `json:"autoError"`
		CheckedAt *string     `json:"checkedAt"`
		// Unlinked: il suo database non è tra quelli del sito, quindi niente punti di ripristino
		Unlinked bool `json:"unlinked"`
	}
	out := result{Measures: []wpMeasure{}, Points: []wpPoint{}, Auto: r.wp().Auto}
	if problem := r.wordpressProblem(); problem != "" {
		out.Problem = &problem
		return out, nil
	}
	out.JobID = wpJobs.running(r.Domain)
	dir, found := r.wordpressDir()
	if !found {
		return out, nil
	}
	out.Path, out.Version, out.Points, out.Cron = &dir, r.wordpressVersion(dir), readPoints(r.Domain), r.wp().CronID != ""
	if user := r.wp().ProtectUser; user != "" {
		out.Protect = &user
	}
	if out.JobID == nil { // durante un'operazione potrebbe mancare metà dei file
		info, err := r.inspect(dir, payload.Bool("refresh", false))
		if err != nil {
			message := err.Error()
			out.Error = &message
		} else {
			_, err := r.wpDatabase(info)
			out.Info, out.Unlinked, out.Measures = info, err != nil, r.measures(info)
			if request.Identity.Role != "admin" {
				info.Admins = []wpAdmin{}
			}
		}
	}
	summary := readSummary(r.Domain)
	out.CheckedAt, out.AutoError = summary.CheckedAt, summary.AutoError
	return out, nil
}

// wpDatabase è il database del sito tra quelli collegati. Il nome in wp-config.php
// lo scrive il sito: senza questo controllo l'agent, che è root, potrebbe salvare o
// sovrascrivere il database di un altro.
func (r *record) wpDatabase(info *wpInfo) (database, error) {
	host, port, socket := info.Database.Host, 3306, ""
	if name, rest, found := strings.Cut(host, ":"); found {
		host = name
		if number, err := strconv.Atoi(rest); err == nil {
			port = number
		} else {
			socket = rest
		}
	}
	local := host == "" || host == "localhost" || net.ParseIP(host).IsLoopback()
	for _, link := range r.Databases {
		app, series, _ := strings.Cut(link.InstanceID, "@")
		if link.Name != info.Database.Name || app != "mariadb" && app != "mysql" || !local {
			continue
		}
		i, err := stack.Installed(app, series)
		if err != nil {
			return database{}, err
		}
		if i != nil && (socket == i.Socket() || socket == "" && port == i.Port) {
			return link, nil
		}
	}
	return database{}, fmt.Errorf("il database %q di WordPress non è collegato a questo sito: collegalo dalla scheda Database", info.Database.Name)
}

// -------------------------------------------------- controllo periodico

// WatchWordPress cerca gli aggiornamenti una volta al giorno, un sito per volta, e di
// notte installa quelli affidati a Nyra.
func WatchWordPress() {
	time.Sleep(5 * time.Minute)
	for {
		for _, r := range records() {
			checkWordPress(r, time.Now())
		}
		time.Sleep(time.Hour)
	}
}

func checkWordPress(r *record, now time.Time) {
	defer recoverWordPress(r.Domain)
	dir, found := "", false
	if r.wordpressProblem() == "" && isEnabled(r.Domain) {
		dir, found = r.wordpressDir()
	}
	if !found || wpJobs.running(r.Domain) != nil || deploys.busy(r.Domain) {
		return
	}
	auto, night := r.wp().Auto, now.Hour() >= 2 && now.Hour() < 6
	age := 24 * time.Hour
	if auto.Managed && night {
		age = 6 * time.Hour // una volta per notte, con un elenco fresco
	}
	if last := readSummary(r.Domain).CheckedAt; last != nil {
		if at, err := time.Parse(time.RFC3339, *last); err == nil && now.Sub(at) < age {
			return
		}
	}
	info, err := r.inspect(dir, true)
	if err != nil {
		changeSummary(r.Domain, func(s *wpSummary) { s.CheckedAt = isoTime(now) }) // si riprova domani
		return
	}
	if !auto.Managed || !night {
		return
	}
	wanted := auto.choose(info)
	key := wanted.key(info)
	if wanted.empty() || readSummary(r.Domain).AutoKey == key {
		return
	}
	_, _ = wpJobs.of(r.Domain).Start(laravelMeta{Domain: r.Domain, Task: "update", unit: gitUnitName()}, []jobs.Step{{
		Label: "aggiornamento automatico", Run: func(logLine func(string)) error {
			return r.updateWordPress(dir, wanted, logLine)
		},
	}}, func(err error) {
		changeSummary(r.Domain, func(s *wpSummary) {
			s.AutoError, s.AutoKey = nil, ""
			if err != nil {
				message := err.Error()
				s.AutoError, s.AutoKey = &message, key
			}
		})
	})
}

// choose sono gli aggiornamenti che la scelta dell'utente ammette.
func (a wpAuto) choose(info *wpInfo) wpUpdates {
	out := wpUpdates{Core: "none", Plugins: []string{}, Themes: []string{}, Point: true, Check: true}
	if a.Core != "none" && info.Core.Minor != nil {
		out.Core = "minor"
	}
	if a.Core == "all" && info.Core.Major != nil {
		out.Core = "all"
	}
	if a.Plugins {
		out.Plugins = outdated(info.Plugins)
	}
	if a.Themes {
		out.Themes = outdated(info.Themes)
	}
	return out
}

func (u wpUpdates) empty() bool { return u.Core == "none" && len(u.Plugins)+len(u.Themes) == 0 }

// key distingue un gruppo di aggiornamenti da quello dopo.
func (u wpUpdates) key(info *wpInfo) string {
	parts := []string{u.Core}
	for _, version := range []*string{info.Core.Minor, info.Core.Major} {
		if version != nil && u.Core != "none" {
			parts = append(parts, *version)
		}
	}
	for _, item := range slices.Concat(info.Plugins, info.Themes) {
		if item.Update != nil && (slices.Contains(u.Plugins, item.Slug) || slices.Contains(u.Themes, item.Slug)) {
			parts = append(parts, item.Slug+"="+*item.Update)
		}
	}
	return strings.Join(parts, " ")
}
