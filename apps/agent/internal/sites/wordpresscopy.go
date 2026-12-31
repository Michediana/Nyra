package sites

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"nyra/agent/internal/protocol"
	"nyra/agent/internal/system"
)

// Clonare un WordPress in un sito nuovo, o copiarne file e database in uno che c'è già:
// una copia di prova e poi il passaggio in produzione.

const copyDump = "nyra-copy.sql"

// replaceScript cambia l'indirizzo in tutto il database, anche nei dati serializzati e
// nei JSON, dove le barre sono precedute da "\".
func replaceScript(from, to string) string {
	old, fresh := strings.TrimRight(from, "/"), strings.TrimRight(to, "/")
	_, oldHost, _ := strings.Cut(old, "://")
	_, newHost, _ := strings.Cut(fresh, "://")
	script := ""
	replace := func(a, b string) {
		script += "wp --skip-plugins --skip-themes search-replace " + quote(a) + " " + quote(b) +
			" --all-tables-with-prefix --skip-columns=guid --report-changed-only\n"
	}
	pairs := [][2]string{{"https://" + oldHost, fresh}, {"http://" + oldHost, fresh}, {"//" + oldHost, "//" + newHost}}
	if oldHost == newHost { // cambia solo http o https
		pairs = [][2]string{{old, fresh}}
	}
	for _, pair := range pairs {
		if pair[0] == pair[1] {
			continue
		}
		replace(pair[0], pair[1])
		replace(strings.ReplaceAll(pair[0], "/", `\/`), strings.ReplaceAll(pair[1], "/", `\/`))
	}
	return script + `wp --skip-plugins --skip-themes cache flush || true
wp --skip-plugins --skip-themes transient delete --all >/dev/null || true
`
}

// MoveWordPress cambia l'indirizzo, ad esempio dopo aver acceso HTTPS.
func MoveWordPress(request *protocol.Request) (any, error) {
	payload := request.Operation.Payload
	r, dir, err := wordpressSite(payload.String("domain"))
	if err != nil {
		return nil, err
	}
	target := strings.TrimRight(payload.String("url"), "/")
	address, err := url.Parse(target)
	if err != nil || address.Host != r.Domain && !slices.Contains(r.Aliases, address.Host) {
		return nil, errors.New("l'indirizzo deve usare uno dei domini di questo sito")
	}
	if address.Scheme == "https" && !r.certificateReady() {
		return nil, errors.New("il sito non ha un certificato: prima attivalo dalla scheda SSL")
	}
	return startWordPress(r, dir, "move", "cambio l'indirizzo in "+target, func(j *wpJob) error {
		info, err := r.inspect(dir, false)
		if err != nil {
			return err
		}
		if info.Multisite {
			return errors.New("in una rete di siti l'indirizzo va cambiato a mano")
		}
		if strings.TrimRight(info.Home, "/") == target {
			return errors.New("WordPress usa già questo indirizzo")
		}
		if _, err := j.newPoint("prima di cambiare indirizzo"); err != nil {
			return err
		}
		j.title("Cambio l'indirizzo in tutto il database")
		if err := j.run(replaceScript(info.Home, target)); err != nil {
			return err
		}
		emptyAfterChange(r.Domain, j.log)
		return j.finish()
	})
}

// moveDump porta la copia del database dalla home di un sito a quella di un altro. I due
// utenti non possono leggersi a vicenda, quindi lo fa l'agent senza seguire collegamenti.
func moveDump(from, to *record) (err error) {
	source, err := os.OpenRoot(siteData(from.User))
	if err != nil {
		return err
	}
	defer source.Close()
	target, err := os.OpenRoot(siteData(to.User))
	if err != nil {
		return err
	}
	defer target.Close()
	in, err := source.OpenFile(copyDump, openNoWait, 0)
	if err != nil {
		return err
	}
	defer in.Close()
	if info, err := in.Stat(); err != nil || !info.Mode().IsRegular() {
		return errors.New("la copia del database non è un file")
	}
	uid, gid, err := ids(to.User)
	if err != nil {
		return err
	}
	_ = target.Remove(copyDump)
	out, err := target.OpenFile(copyDump, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Chown(uid, gid), out.Close(), source.Remove(copyDump))
}

// newClone crea un sito spento con le stesse impostazioni.
func newClone(from *record, domain string) (*record, error) {
	mu.Lock()
	defer mu.Unlock()
	if exists(siteFile(domain)) {
		return nil, errors.New("esiste già un sito con questo dominio")
	}
	r := &record{Domain: domain, Kind: "php", PHPVersion: from.PHPVersion, Engine: from.Engine, PublicDir: from.PublicDir,
		Rewrite: from.Rewrite, PHP: from.PHP, Root: filepath.Join(system.WWWRoot(), domain),
		CreatedAt: time.Now().UTC().Format("2006-01-02T15:04:05.000Z")}
	r.applyDefaults()
	if _, err := os.Lstat(r.Root); err == nil {
		return nil, fmt.Errorf("la cartella %s esiste già", r.Root)
	}
	nginx := currentFrontend()
	if err := r.checkRequirements(nginx); err != nil {
		return nil, err
	}
	if err := errors.Join(r.prepareRoot(), r.checkPublicDir()); err != nil {
		return nil, err
	}
	if err := r.isolate(nginx); err != nil {
		return nil, err
	}
	return r, r.save()
}

func dropClone(r *record) error {
	mu.Lock()
	defer mu.Unlock()
	return errors.Join(discardRoot(r.Root), removeSiteDir(r.Domain), os.RemoveAll(siteData(r.User)))
}

func enableClone(domain string) error {
	mu.Lock()
	defer mu.Unlock()
	dir := enabledDir()
	if dir == "" {
		return errors.New(nginxMissing)
	}
	link := enabledLink(dir, domain)
	if err := replaceLink(link, domain); err != nil {
		return err
	}
	if _, err := testAndReload(); err != nil {
		return rollback(err, remove(link))
	}
	return nil
}

// copyFiles sostituisce i file di to con quelli di from.
func copyFiles(from, to string, logLine func(string), prepare func(*os.Root) error) error {
	reader, writer := io.Pipe()
	go func() { writer.CloseWithError(Archive(from, writer)) }()
	err := restoreFiles(to, reader, logLine, prepare)
	reader.CloseWithError(errors.New("copia interrotta"))
	return err
}

// configFile: WordPress lo cerca anche nella cartella sopra la sua.
func configFile(root *os.Root, dir string) string {
	if name := path.Join(dir, "wp-config.php"); isRegular(root, name) || dir == "" {
		return name
	}
	return path.Join(path.Dir(dir), "wp-config.php")
}

// CopyWordPress clona in un sito nuovo o copia in uno esistente.
func CopyWordPress(request *protocol.Request) (any, error) {
	payload := request.Operation.Payload
	from, dir, err := wordpressSite(payload.String("domain"))
	if err != nil {
		return nil, err
	}
	target := payload.String("target")
	if target == from.Domain {
		return nil, errors.New("scegli un sito diverso")
	}
	if payload.Bool("create", false) {
		if exists(siteFile(target)) {
			return nil, errors.New("esiste già un sito con questo dominio")
		}
		for _, r := range records() {
			if slices.Contains(r.Aliases, target) {
				return nil, fmt.Errorf("%s è già un dominio di %s", target, r.Domain)
			}
		}
		return startWordPress(from, dir, "clone", "clono in "+target, func(j *wpJob) error { return j.clone(target) })
	}
	files, database := payload.Bool("files", true), payload.Bool("database", true)
	if !files && !database {
		return nil, errors.New("scegli cosa copiare")
	}
	to, targetDir, err := wordpressSite(target)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", target, err)
	}
	if targetDir != dir {
		return nil, errors.New("nei due siti WordPress sta in cartelle diverse: la copia non è possibile")
	}
	if wpJobs.running(target) != nil || deploys.busy(target) {
		return nil, fmt.Errorf("è in corso un'operazione su %s: attendi che finisca", target)
	}
	return startWordPress(from, dir, "copy", "copio in "+target, func(j *wpJob) error { return j.copyTo(to, files, database) })
}

const exportScript = `umask 077
rm -f "$HOME/` + copyDump + `"
wp --skip-plugins --skip-themes db export "$HOME/` + copyDump + `" --single-transaction --quick --add-drop-table --tables="$(wp --skip-plugins --skip-themes db tables --all-tables-with-prefix --format=csv)" >/dev/null
`

func (j *wpJob) exportTo(to *record) error {
	j.title("Copio il database")
	if err := j.run(exportScript); err != nil {
		return err
	}
	return moveDump(j.r, to)
}

func (j *wpJob) on(r *record) *wpJob { return &wpJob{r, j.dir, j.unit, j.log} }

func (j *wpJob) clone(domain string) (err error) {
	info, err := j.r.inspect(j.dir, false)
	if err != nil {
		return err
	}
	if info.Multisite {
		return errors.New("una rete di siti non si può clonare")
	}
	link, err := j.r.wpDatabase(info)
	if err != nil {
		return err
	}
	i, err := sqlInstance(link.InstanceID)
	if err != nil {
		return err
	}
	j.title("Creo il sito " + domain)
	to, err := newClone(j.r, domain)
	if err != nil {
		if to != nil {
			err = errors.Join(err, dropClone(to))
		}
		return err
	}
	name, password, created, done := newDatabaseName(domain), rand.Text(), false, false
	defer func() {
		if done {
			return
		}
		j.log("tolgo la copia incompleta")
		if created {
			err = errors.Join(err, dropDatabase(*i, name))
		}
		err = errors.Join(err, dropClone(to))
	}()
	if err := newDatabase(i.ID, name, password); err != nil {
		return err
	}
	created = true
	if err := j.exportTo(to); err != nil {
		return err
	}
	j.title("Copio i file")
	if err := copyFiles(j.r.Domain, domain, j.log, nil); err != nil {
		return err
	}
	j.title("Preparo la copia")
	// il sito è ancora spento: nessuno può usarlo con il database dell'originale
	cron := ""
	if j.r.wp().CronID != "" {
		cron = "wp config delete DISABLE_WP_CRON >/dev/null || true\n"
	}
	copied := j.on(to)
	if err := copied.run(fmt.Sprintf(`rm -f .maintenance wp-content/object-cache.php
wp config set DB_NAME %[1]s >/dev/null
wp config set DB_USER %[1]s >/dev/null
wp config set DB_HOST 127.0.0.1:%[2]d >/dev/null
wp config set DB_PASSWORD NYRA_NEW_PASSWORD >/dev/null
# non tra gli argomenti, dove la vedrebbe ogni utente del server
printf %%s %[3]s | php -r '$file = $argv[1]; $text = str_replace("NYRA_NEW_PASSWORD", stream_get_contents(STDIN), file_get_contents($file), $count); exit($count === 1 && file_put_contents($file, $text) ? 0 : 1);' "$(wp config path)"
for name in WP_HOME WP_SITEURL WP_CACHE_KEY_SALT WP_DEBUG_LOG; do wp config delete "$name" >/dev/null 2>&1 || true; done
%[4]swp config shuffle-salts >/dev/null
wp --skip-plugins --skip-themes db import "$HOME/%[5]s" >/dev/null
rm -f "$HOME/%[5]s"
wp --skip-plugins --skip-themes option update blog_public 0 >/dev/null
`, name, i.Port, quote(password), cron, copyDump)); err != nil {
		return err
	}
	if err := copied.run(replaceScript(info.Home, "http://"+domain+suffix(info.Home))); err != nil {
		return err
	}
	if err := changeDatabases(domain, func([]database) []database { return []database{{i.ID, name}} }); err != nil {
		return err
	}
	j.title("Accendo il sito")
	measures := slices.Clone(j.r.wp().Measures)
	if err := changeWordPress(domain, func(_ *record, s *wpSettings) error {
		s.Measures = measures
		return nil
	}, func(string) {}); err != nil {
		return err
	}
	if err := enableClone(domain); err != nil {
		return err
	}
	done = true
	if _, err := to.inspect(j.dir, true); err != nil {
		return fmt.Errorf("copia creata, ma WordPress non risponde: %w", err)
	}
	j.log("http://" + domain + " è pronto. I motori di ricerca non lo indicizzano.")
	return nil
}

// suffix è la parte dell'indirizzo dopo il dominio.
func suffix(address string) string {
	if parsed, err := url.Parse(address); err == nil {
		return strings.TrimRight(parsed.Path, "/")
	}
	return ""
}

func (j *wpJob) copyTo(to *record, files, database bool) error {
	info, err := j.r.inspect(j.dir, false)
	if err != nil {
		return err
	}
	target, err := to.inspect(j.dir, false)
	if err != nil {
		return fmt.Errorf("%s: %w", to.Domain, err)
	}
	if info.Multisite || target.Multisite {
		return errors.New("una rete di siti non si può copiare")
	}
	copied := j.on(to)
	point, err := copied.newPoint("prima di una copia da " + j.r.Domain)
	if err != nil {
		return err
	}
	if err := j.copyInto(copied, info, target, files, database); err != nil {
		j.log("\n" + err.Error())
		if undo := copied.restore(*point); undo != nil {
			return fmt.Errorf("%w; e il ripristino non è riuscito: %w", err, undo)
		}
		return fmt.Errorf("%w: %s è tornato com'era prima", err, to.Domain)
	}
	emptyAfterChange(to.Domain, j.log)
	return copied.finish()
}

func (j *wpJob) copyInto(to *wpJob, info, target *wpInfo, files, database bool) error {
	if database {
		if err := j.exportTo(to.r); err != nil {
			return err
		}
	}
	if files {
		j.title("Copio i file")
		if err := copyFiles(j.r.Domain, to.r.Domain, j.log, func(fresh *os.Root) error { return keepConfig(to.r, fresh, j.dir) }); err != nil {
			return err
		}
	}
	if !database {
		return nil
	}
	j.title("Importo il database")
	indexing := "0"
	if target.Indexing {
		indexing = "1"
	}
	if err := to.run(fmt.Sprintf(`wp --skip-plugins --skip-themes db clean --yes >/dev/null
wp config set table_prefix %s --type=variable >/dev/null
wp --skip-plugins --skip-themes db import "$HOME/%[2]s" >/dev/null
rm -f "$HOME/%[2]s"
wp --skip-plugins --skip-themes option update blog_public %[3]s >/dev/null
`, quote(info.Database.Prefix), copyDump, indexing)); err != nil {
		return err
	}
	return to.run(replaceScript(info.Home, target.Home))
}

// keepConfig lascia al sito di arrivo il suo wp-config.php, con il suo database.
func keepConfig(to *record, fresh *os.Root, dir string) error {
	current, err := os.OpenRoot(to.Root)
	if err != nil {
		return err
	}
	defer current.Close()
	name := configFile(current, dir)
	content, err := readSmall(current, name)
	if err != nil {
		return fmt.Errorf("wp-config.php di %s non si legge: %w", to.Domain, err)
	}
	uid, gid, err := ids(to.User)
	if err != nil {
		return err
	}
	for _, copied := range []string{name, configFile(fresh, dir), path.Join(dir, ".maintenance")} {
		if err := fresh.Remove(copied); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	file, err := fresh.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = file.Write(content)
	return errors.Join(err, file.Chown(uid, gid), file.Close())
}
