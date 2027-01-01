package sites

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"nyra/agent/internal/databases"
	"nyra/agent/internal/jobs"
	"nyra/agent/internal/protocol"
	"nyra/agent/internal/stack"
	"nyra/agent/internal/system"
)

// Le operazioni lunghe su un WordPress: una alla volta per sito, con il log nel
// pannello.

var wpJobs = siteJobs{runners: map[string]*jobs.Runner[laravelMeta]{}}

func recoverWordPress(domain string) {
	if p := recover(); p != nil {
		log.Printf("panic in WordPress of %s: %v\n%s", domain, p, debug.Stack())
	}
}

// wpJob dà a un'operazione il modo di eseguire script con il log.
type wpJob struct {
	r    *record
	dir  string
	unit string
	log  func(string)
}

func (j *wpJob) title(text string) { j.log("\n==> " + text) }

// run esegue uno script con l'utente del sito. Lo script non finisce nel log: può
// contenere password.
func (j *wpJob) run(script string) error {
	if err := j.r.prepareTools(); err != nil {
		return err
	}
	unit := j.r.laravelUnit(j.dir)
	unit.name, unit.description, unit.timeout = j.unit, "WordPress di "+j.r.Domain+" (Nyra)", scriptTimeout
	unit.script = "exec 2>&1\nset -eu\n" + script
	output := &lineWriter{line: func(line string) {
		if !libraryNotice.MatchString(line) {
			j.log(line)
		}
	}}
	cmd := unit.command()
	cmd.Stdout, cmd.Stderr = output, output
	err := cmd.Run()
	output.flush()
	if err != nil {
		return errors.New("non riuscito o interrotto: il motivo è nel log")
	}
	return nil
}

// startWordPress avvia un'operazione. unit è uno solo, così si può interrompere.
func startWordPress(r *record, dir, task, command string, run func(j *wpJob) error) (any, error) {
	if deploys.busy(r.Domain) {
		return nil, errors.New("è in corso un deploy di questo sito: attendi che finisca")
	}
	meta := laravelMeta{Domain: r.Domain, Task: task, Command: command, unit: gitUnitName()}
	return start(wpJobs.of(r.Domain).Start(meta, []jobs.Step{
		{Label: "preparo WP-CLI", Run: stack.EnsureWPCLI},
		{Label: command, Run: func(logLine func(string)) error {
			return run(&wpJob{r, dir, meta.unit, logLine})
		}},
	}, nil))
}

func WordPressJob(request *protocol.Request) (any, error) {
	status, meta, err := wpJobs.get(request.Operation.Payload.String("jobId"))
	if err != nil {
		return nil, err
	}
	if meta.Task == "run" && request.Identity.Role != "admin" {
		return nil, errors.New("serve il ruolo admin") // potrebbe mostrare password
	}
	return struct {
		jobs.Status
		laravelMeta
	}{status, meta}, nil
}

// CancelWordPress interrompe solo i comandi scritti a mano: un aggiornamento lasciato a
// metà romperebbe il sito.
func CancelWordPress(request *protocol.Request) (any, error) {
	status, meta, err := wpJobs.get(request.Operation.Payload.String("jobId"))
	if err != nil {
		return nil, err
	}
	if status.State != "running" || meta.Task != "run" {
		return nil, errors.New("questa operazione non si può interrompere")
	}
	return nil, systemctl("stop", meta.unit)
}

// RunWordPress esegue un comando di WP-CLI. Può eseguire qualsiasi codice: come il
// terminale, è per gli admin.
func RunWordPress(request *protocol.Request) (any, error) {
	payload := request.Operation.Payload
	r, dir, err := wordpressSite(payload.String("domain"))
	if err != nil {
		return nil, err
	}
	command := strings.TrimSpace(payload.String("command"))
	if command == "" {
		return nil, errors.New("scrivi un comando")
	}
	return startWordPress(r, dir, "run", "wp "+command, func(j *wpJob) error { return j.run("wp " + command) })
}

// ----------------------------------------------------------- punti di ripristino

// BackupStore è il modulo dei backup, che importa questo.
type BackupStore struct {
	Save    func(instanceID, database string, logLine func(string)) (id string, err error)
	Check   func(id string) error
	Restore func(id string, logLine func(string)) error
	Delete  func(id string) error
}

var Backups BackupStore

const maxPoints = 5

type wpPoint struct {
	ID        string `json:"id"`
	CreatedAt string `json:"createdAt"`
	Reason    string `json:"reason"`
	Version   string `json:"version"`
	Files     string `json:"files"`
	Database  string `json:"database"`
}

func pointsFile(domain string) string {
	return filepath.Join(siteDir(domain), "wordpress-points.json")
}

func readPoints(domain string) []wpPoint {
	out := []wpPoint{}
	if content, err := os.ReadFile(pointsFile(domain)); err == nil {
		_ = json.Unmarshal(content, &out)
	}
	return out
}

func savePoints(domain string, list []wpPoint) error {
	content, err := json.Marshal(list)
	if err != nil {
		return err
	}
	return system.WriteAtomic(pointsFile(domain), content, 0o600)
}

// newPoint salva file e database. Si tengono gli ultimi.
func (j *wpJob) newPoint(reason string) (*wpPoint, error) {
	j.title("Creo un punto di ripristino")
	info, err := j.r.inspect(j.dir, false)
	if err != nil {
		return nil, fmt.Errorf("punto di ripristino non creato: %w", err)
	}
	link, err := j.r.wpDatabase(info)
	if err != nil {
		return nil, err
	}
	point := wpPoint{ID: strings.ToLower(rand.Text()), CreatedAt: *isoTime(time.Now()), Reason: reason, Version: info.Version}
	if point.Database, err = Backups.Save(link.InstanceID, link.Name, j.log); err != nil {
		return nil, fmt.Errorf("database non salvato: %w", err)
	}
	if point.Files, err = Backups.Save("files@"+j.r.Domain, "", j.log); err != nil {
		return nil, errors.Join(fmt.Errorf("file non salvati: %w", err), Backups.Delete(point.Database))
	}
	list := append([]wpPoint{point}, readPoints(j.r.Domain)...)
	for len(list) > maxPoints {
		last := list[len(list)-1]
		if err := errors.Join(Backups.Delete(last.Files), Backups.Delete(last.Database)); err != nil {
			j.log("attenzione: " + err.Error())
		}
		list = list[:len(list)-1]
	}
	return &point, savePoints(j.r.Domain, list)
}

func (j *wpJob) restore(point wpPoint) error {
	// tutte e due le parti ci devono essere, o il sito resterebbe a metà
	if err := errors.Join(Backups.Check(point.Database), Backups.Check(point.Files)); err != nil {
		return err
	}
	j.title("Ripristino il database")
	if err := Backups.Restore(point.Database, j.log); err != nil {
		return err
	}
	j.title("Ripristino i file")
	if err := Backups.Restore(point.Files, j.log); err != nil {
		return err
	}
	emptyAfterChange(j.r.Domain, j.log)
	return nil
}

func PointWordPress(request *protocol.Request) (any, error) {
	payload := request.Operation.Payload
	r, dir, err := wordpressSite(payload.String("domain"))
	action, id := payload.String("action"), payload.OptionalString("id")
	if err != nil && action != "create" { // anche se i file sono rovinati
		if r = readRecord(payload.String("domain")); r != nil && r.wordpressProblem() == "" {
			dir, err = r.PublicDir, nil
		}
	}
	if err != nil {
		return nil, err
	}
	if action == "create" {
		return startWordPress(r, dir, "point", "punto di ripristino", func(j *wpJob) error {
			_, err := j.newPoint("creato a mano")
			return err
		})
	}
	if request.Identity.Role != "admin" { // come per gli altri backup
		return nil, errors.New("serve il ruolo admin")
	}
	list := readPoints(r.Domain)
	index := slices.IndexFunc(list, func(p wpPoint) bool { return id != nil && p.ID == *id })
	if index < 0 {
		return nil, errors.New("punto di ripristino non trovato")
	}
	point := list[index]
	if action == "delete" {
		if wpJobs.running(r.Domain) != nil {
			return nil, errors.New("è in corso un'operazione su questo sito: attendi che finisca")
		}
		if err := errors.Join(Backups.Delete(point.Files), Backups.Delete(point.Database)); err != nil {
			return nil, err
		}
		return nil, savePoints(r.Domain, slices.Delete(list, index, index+1))
	}
	return startWordPress(r, dir, "restore", "ripristino", func(j *wpJob) error {
		// prima ciò che c'è ora, se è leggibile: tornare indietro deve essere reversibile
		if _, err := j.newPoint("prima di un ripristino"); err != nil {
			j.log("attenzione, lo stato attuale non è stato salvato: " + err.Error())
		}
		if err := j.restore(point); err != nil {
			return err
		}
		return j.finish()
	})
}

// finish rilegge il sito alla fine di un'operazione.
func (j *wpJob) finish() error {
	if dir, found := j.r.wordpressDir(); found { // un ripristino può averla cambiata
		j.dir = dir
	}
	if _, err := j.r.inspect(j.dir, false); err != nil {
		return fmt.Errorf("finito, ma WordPress non risponde: %w", err)
	}
	return nil
}

// -------------------------------------------------------------- aggiornamenti

type wpUpdates struct {
	Core    string // none, minor o all
	Plugins []string
	Themes  []string
	Point   bool // punto di ripristino prima
	Check   bool // controlla le pagine e, se si rompono, torna indietro
}

func UpdateWordPress(request *protocol.Request) (any, error) {
	payload := request.Operation.Payload
	r, dir, err := wordpressSite(payload.String("domain"))
	if err != nil {
		return nil, err
	}
	wanted := wpUpdates{chosen(payload, "core", "none"), payload.Strings("plugins"), payload.Strings("themes"), payload.Bool("point", true), payload.Bool("check", true)}
	if wanted.empty() {
		return nil, errors.New("scegli cosa aggiornare")
	}
	return startWordPress(r, dir, "update", "aggiornamento", func(j *wpJob) error {
		return r.updateWith(j, wanted)
	})
}

func (r *record) updateWordPress(dir string, wanted wpUpdates, logLine func(string)) error {
	return r.updateWith(&wpJob{r, dir, gitUnitName(), logLine}, wanted)
}

func quoteAll(list []string) string {
	out := ""
	for _, item := range list {
		out += " " + quote(item)
	}
	return out
}

func (r *record) updateWith(j *wpJob, wanted wpUpdates) error {
	info, err := r.inspect(j.dir, false)
	if err != nil {
		return err
	}
	var point *wpPoint
	if wanted.Point {
		if point, err = j.newPoint("prima di un aggiornamento"); err != nil {
			return err
		}
	}
	before := map[string]wpPage{}
	if wanted.Check {
		j.title("Guardo le pagine prima dell'aggiornamento")
		before = r.visit(info.Pages, j.log)
	}

	failure := error(nil)
	step := func(title, script string) {
		if failure == nil {
			j.title(title)
			failure = j.run(script)
		}
	}
	if len(wanted.Plugins) > 0 {
		step("Aggiorno i plugin", "wp plugin update"+quoteAll(wanted.Plugins))
	}
	if len(wanted.Themes) > 0 {
		step("Aggiorno i temi", "wp theme update"+quoteAll(wanted.Themes))
	}
	if wanted.Core != "none" {
		minor := ""
		if wanted.Core == "minor" {
			minor = " --minor"
		}
		step("Aggiorno WordPress", "wp core update"+minor+"\nwp core update-db")
	}
	if failure == nil {
		step("Aggiorno le traduzioni", "wp language core update || true\nwp language plugin update --all || true\nwp language theme update --all || true")
	}
	if info.Maintenance { // l'aggiornamento la toglie
		failure = errors.Join(failure, j.run(maintenanceOn))
	}
	emptyAfterChange(r.Domain, j.log)

	if failure == nil && len(before) > 0 {
		j.title("Controllo le pagine dopo l'aggiornamento")
		time.Sleep(3 * time.Second) // OPcache
		if broken := compareWordPress(before, r.visit(info.Pages, j.log)); broken != "" {
			failure = errors.New("dopo l'aggiornamento " + broken)
		}
	}
	if failure != nil {
		if point == nil {
			return failure
		}
		j.log("\n" + failure.Error())
		if err := j.restore(*point); err != nil {
			return fmt.Errorf("%w; e il ripristino non è riuscito: %w", failure, err)
		}
		if info.Maintenance {
			_ = j.run(maintenanceOn)
		}
		_, _ = r.inspect(j.dir, false)
		return fmt.Errorf("%w: il sito è tornato com'era prima", failure)
	}
	if _, err := r.inspect(j.dir, true); err != nil {
		return fmt.Errorf("aggiornato, ma WordPress non risponde: %w", err)
	}
	return nil
}

type wpPage struct {
	status int
	size   int
	broken bool // PHP o WordPress dicono che c'è un errore
}

var (
	wpFatal     = regexp.MustCompile(`(?i)<b>(?:Fatal|Parse) error</b>:|PHP (?:Fatal|Parse) error:|wp-die-message|id="error-page"`)
	wpCheckPage = "nyra-check"
)

// visit chiede le pagine all'nginx di questo server, qualunque cosa dica il DNS.
func (r *record) visit(pages []string, logLine func(string)) map[string]wpPage {
	out := map[string]wpPage{}
	if !isEnabled(r.Domain) || r.wp().ProtectUser != "" {
		logLine("il sito è sospeso o protetto da password: le pagine non si possono controllare")
		return out
	}
	if currentFrontend().pending { // sulla porta 80 può rispondere un altro pannello
		logLine("nginx non è ancora installato: le pagine non si possono controllare")
		return out
	}
	names := append([]string{r.Domain}, r.Aliases...)
	client := &http.Client{Timeout: 30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{DisableKeepAlives: true,
			// si va sempre a questo server: il certificato può essere autofirmato
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
			DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
				port := "80"
				if strings.HasSuffix(address, ":443") {
					port = "443"
				}
				return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, network, "127.0.0.1:"+port)
			}}}
	for _, page := range pages {
		address, err := url.Parse(page)
		if err != nil || !slices.Contains(names, address.Host) || address.Scheme != "http" && address.Scheme != "https" {
			continue
		}
		query := address.Query()
		query.Set(wpCheckPage, strings.ToLower(rand.Text()[:8])) // non dalla cache
		address.RawQuery = query.Encode()
		request, err := http.NewRequest(http.MethodGet, address.String(), nil)
		if err != nil {
			continue
		}
		request.Header.Set("User-Agent", "Mozilla/5.0 (compatible; Nyra)")
		result := wpPage{}
		if response, err := client.Do(request); err == nil {
			body, _ := io.ReadAll(io.LimitReader(response.Body, 4<<20))
			response.Body.Close()
			result = wpPage{response.StatusCode, len(body), wpFatal.Match(body)}
		}
		out[page] = result
		logLine(fmt.Sprintf("%s  %d, %d byte", page, result.status, result.size))
	}
	return out
}

// compareWordPress dice cosa si è rotto, "" se niente. Conta solo ciò che prima andava.
func compareWordPress(before, after map[string]wpPage) string {
	for _, page := range slices.Sorted(mapKeys(before)) {
		was, is := before[page], after[page]
		if was.status == 0 || was.status >= 400 || was.broken {
			continue
		}
		switch {
		case is.status == 0:
			return page + " non risponde più"
		case is.status >= 400:
			return fmt.Sprintf("%s risponde con un errore %d", page, is.status)
		case is.broken:
			return page + " mostra un errore di PHP"
		case was.status == 200 && is.status == 200 && was.size > 2000 && is.size < was.size/5:
			return page + " è quasi vuota"
		}
	}
	return ""
}

func mapKeys(pages map[string]wpPage) func(func(string) bool) {
	return func(yield func(string) bool) {
		for page := range pages {
			if !yield(page) {
				return
			}
		}
	}
}

// --------------------------------------------------------------- plugin e temi

func SearchWordPress(request *protocol.Request) (any, error) {
	payload := request.Operation.Payload
	r, dir, err := wordpressSite(payload.String("domain"))
	if err != nil {
		return nil, err
	}
	fields := "name,slug,version,rating,active_installs"
	if payload.String("kind") == "theme" {
		fields = "name,slug,version,rating"
	}
	output, err := r.wpRun(dir, "wp --skip-plugins --skip-themes "+payload.String("kind")+" search "+quote(payload.String("query"))+
		" --per-page=20 --format=json --fields="+fields, quickWordPress)
	if err != nil {
		return nil, err
	}
	type found struct {
		Name     string `json:"name"`
		Slug     string `json:"slug"`
		Version  string `json:"version"`
		Rating   any    `json:"rating"`
		Installs any    `json:"active_installs"`
	}
	list := []found{}
	if start := strings.Index(output, "["); start < 0 || json.NewDecoder(strings.NewReader(output[start:])).Decode(&list) != nil {
		return nil, errors.New("WordPress.org non ha risposto come previsto")
	}
	return map[string]any{"results": list}, nil
}

// ExtensionWordPress installa, accende, spegne o elimina plugin e temi.
func ExtensionWordPress(request *protocol.Request) (any, error) {
	payload := request.Operation.Payload
	r, dir, err := wordpressSite(payload.String("domain"))
	if err != nil {
		return nil, err
	}
	kind, action, slugs := payload.String("kind"), payload.String("action"), payload.Strings("slugs")
	if kind == "theme" && (action == "deactivate" || action == "activate" && len(slugs) != 1) {
		return nil, errors.New("un sito ha sempre un solo tema attivo: attiva quello che vuoi usare")
	}
	command := "wp " + kind + " " + action + quoteAll(slugs)
	switch {
	case action == "install" && payload.Bool("activate", false) && (kind == "plugin" || len(slugs) == 1):
		command += " --activate"
	case action == "delete" && kind == "plugin": // con la pulizia prevista dal plugin
		command = "wp plugin uninstall --deactivate" + quoteAll(slugs)
	case action == "deactivate": // anche se è lui a rompere il sito
		command = "wp --skip-plugins --skip-themes plugin deactivate" + quoteAll(slugs)
	}
	return startWordPress(r, dir, "extension", command, func(j *wpJob) error {
		if err := j.run(command); err != nil {
			return err
		}
		emptyAfterChange(r.Domain, j.log)
		return j.finish()
	})
}

// VerifyWordPress confronta i file con quelli originali e, se richiesto, rimette quelli
// di WordPress.
func VerifyWordPress(request *protocol.Request) (any, error) {
	payload := request.Operation.Payload
	r, dir, err := wordpressSite(payload.String("domain"))
	if err != nil {
		return nil, err
	}
	if payload.Bool("repair", false) {
		if request.Identity.Role != "admin" {
			return nil, errors.New("serve il ruolo admin")
		}
		return startWordPress(r, dir, "repair", "rimetto i file originali di WordPress", func(j *wpJob) error {
			if err := j.run(`version=$(wp --skip-plugins --skip-themes core version)
locale=$(wp --skip-plugins --skip-themes eval 'echo get_locale();' || echo en_US)
wp core download --force --skip-content --version="$version" --locale="$locale" || wp core download --force --skip-content --version="$version"`); err != nil {
				return err
			}
			emptyAfterChange(r.Domain, j.log)
			return j.finish()
		})
	}
	return startWordPress(r, dir, "verify", "controllo i file", func(j *wpJob) error {
		return j.run(`status=0
echo "WordPress:"
wp --skip-plugins --skip-themes core verify-checksums || status=1
echo
echo "Plugin (quelli che non vengono da WordPress.org non si possono controllare):"
wp --skip-plugins --skip-themes plugin verify-checksums --all || true
exit $status`)
	})
}

// --------------------------------------------------------------- installazione

func installScript(url, title, admin, email, locale string, i stack.Instance, database, password, adminPassword string) string {
	// la prefazione casuale evita gli attacchi che danno per scontato "wp_"
	prefix := "wp" + strings.ToLower(rand.Text()[:5]) + "_"
	return fmt.Sprintf(`rm -rf "$HOME/wordpress-new"
mkdir "$HOME/wordpress-new"
cd "$HOME/wordpress-new"
wp core download --locale=%[1]s
printf '%%s\n' %[2]s | wp config create --dbname=%[3]s --dbuser=%[3]s --dbhost=127.0.0.1:%[4]d --dbprefix=%[5]s --locale=%[1]s --prompt=dbpass >/dev/null
chmod 600 wp-config.php
printf '%%s\n' %[6]s | wp core install --url=%[7]s --title=%[8]s --admin_user=%[9]s --admin_email=%[10]s --skip-email --prompt=admin_password >/dev/null
wp rewrite structure '/%%postname%%/' >/dev/null
wp option update timezone_string "$(cat /etc/timezone 2>/dev/null || echo UTC)" >/dev/null || true
echo "WordPress $(wp core version) è pronto"
`, quote(locale), quote(password), quote(database), i.Port, prefix, quote(adminPassword), quote(url), quote(title), quote(admin), quote(email))
}

// InstallWordPress crea database e utente, prepara WordPress fuori dal web e lo mette
// online solo quando è pronto: chi arriva a metà potrebbe configurarlo al posto nostro.
func InstallWordPress(request *protocol.Request) (any, error) {
	payload := request.Operation.Payload
	r := readRecord(payload.String("domain"))
	if r == nil {
		return nil, errNotFound
	}
	if problem := r.wordpressProblem(); problem != "" {
		return nil, errors.New(problem)
	}
	if _, found := r.wordpressDir(); found {
		return nil, errors.New("in questo sito c'è già WordPress")
	}
	if err := r.emptyDocRoot(); err != nil {
		return nil, err
	}
	i, err := sqlInstance(payload.String("instanceId"))
	if err != nil {
		return nil, err
	}
	name, password := newDatabaseName(r.Domain), rand.Text()
	scheme := "http://"
	if r.certificateReady() {
		scheme = "https://"
	}
	script := installScript(scheme+r.Domain, payload.String("title"), payload.String("username"), payload.String("email"),
		chosen(payload, "locale", "it_IT"), *i, name, password, payload.String("password"))
	return startWordPress(r, r.PublicDir, "install", "installo WordPress", func(j *wpJob) (err error) {
		j.title("Creo il database " + name)
		if err := newDatabase(i.ID, name, password); err != nil {
			return err
		}
		done := false
		defer func() {
			if !done {
				err = errors.Join(err, dropDatabase(*i, name))
			}
		}()
		j.title("Preparo WordPress")
		if err := j.run(script); err != nil {
			return err
		}
		j.title("Lo metto online")
		// la configurazione per prima, o per un attimo il sito chiederebbe di configurarlo
		if err := j.run(`target=$PWD
rm -f index.html
cd "$HOME/wordpress-new"
mv wp-config.php "$target/"
find . -mindepth 1 -maxdepth 1 -exec mv -t "$target" {} +
cd "$target"
rm -rf "$HOME/wordpress-new"`); err != nil {
			return err
		}
		done = true
		if err := changeDatabases(r.Domain, func(list []database) []database { return append(list, database{i.ID, name}) }); err != nil {
			return err
		}
		j.title("Applico le misure di sicurezza di base")
		if err := changeWordPress(r.Domain, func(r *record, s *wpSettings) error {
			r.Rewrite, s.Measures = "wordpress", slices.Clone(wpBasic)
			return nil
		}, j.log); err != nil {
			j.log("attenzione: " + err.Error())
		}
		if err := j.run("wp config set DISALLOW_FILE_EDIT true --raw"); err != nil {
			return err
		}
		_, err = r.inspect(j.dir, true)
		return err
	})
}

// emptyDocRoot: nella cartella pubblica ci può essere solo la pagina segnaposto.
func (r *record) emptyDocRoot() error {
	root, err := os.OpenRoot(r.Root)
	if err != nil {
		return err
	}
	defer root.Close()
	folder, err := root.Open(path.Join(".", r.PublicDir))
	if err != nil {
		return err
	}
	defer folder.Close()
	names, err := folder.Readdirnames(10)
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	for _, name := range names {
		if name == "index.html" {
			content, err := readSmall(root, path.Join(r.PublicDir, name))
			if err == nil && strings.Contains(string(content), "Questa pagina è stata creata da Nyra") {
				continue
			}
		}
		return fmt.Errorf("la cartella del sito non è vuota (c'è %q): WordPress si installa solo in un sito nuovo", name)
	}
	return nil
}

func sqlInstance(id string) (*stack.Instance, error) {
	app, series, _ := strings.Cut(id, "@")
	if app != "mariadb" && app != "mysql" {
		return nil, errors.New("WordPress richiede MariaDB o MySQL")
	}
	i, err := stack.Installed(app, series)
	if err == nil && i == nil {
		err = fmt.Errorf("%s non è installato", id)
	}
	return i, err
}

var notInName = regexp.MustCompile(`[^a-z0-9]+`)

// newDatabaseName vale anche per l'utente, che in MySQL ha al massimo 32 caratteri.
func newDatabaseName(domain string) string {
	readable := strings.Trim(notInName.ReplaceAllString(domain, "_"), "_")
	return "wp_" + strings.TrimRight(readable[:min(20, len(readable))], "_") + "_" + strings.ToLower(rand.Text()[:5])
}

func databaseRequest(payload protocol.Object) *protocol.Request {
	return &protocol.Request{Operation: protocol.Operation{Payload: payload}}
}

// newDatabase crea un database con un utente che ha lo stesso nome.
func newDatabase(instanceID, name, password string) error {
	_, err := databases.CreateDatabase(databaseRequest(protocol.Object{"instanceId": instanceID, "name": name, "username": name, "password": password}))
	return err
}

func dropDatabase(i stack.Instance, name string) error {
	_, err := databases.DeleteUser(databaseRequest(protocol.Object{"instanceId": i.ID, "username": name}))
	return errors.Join(databases.Drop(i, name), err)
}

// chosen è un campo che la richiesta può non avere.
func chosen(payload protocol.Object, key, missing string) string {
	if value := payload.OptionalString(key); value != nil {
		return *value
	}
	return missing
}
