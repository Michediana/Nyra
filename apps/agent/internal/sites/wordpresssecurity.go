package sites

import (
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"nyra/agent/internal/protocol"
	"nyra/agent/internal/stack"
	"nyra/agent/internal/system"
)

// Le misure di sicurezza del WP Toolkit di Plesk. Quelle che bloccano indirizzi le
// applica nginx, davanti a qualunque web server: il sito non può toglierle con un
// .htaccess. Le altre cambiano WordPress.

type wpMeasure struct {
	ID      string `json:"id"`
	Active  bool   `json:"active"`
	Basic   bool   `json:"basic"`   // consigliata per tutti i siti
	Revert  bool   `json:"revert"`  // si può togliere
	Problem string `json:"problem"` // perché qui non si può applicare
}

// wpBasic le applica Nyra a ogni WordPress che installa, oltre a file-edit.
var wpBasic = []string{"wp-config", "uploads-php", "cache-php", "includes-php", "sensitive"}

var wpNginxMeasures = append(slices.Clone(wpBasic), "xmlrpc", "authors", "hotlink")

// wpBlocked sono gli indirizzi che ogni misura chiude, dopo la cartella di WordPress.
var wpBlocked = map[string]string{
	"wp-config":    `wp-config[^/]*$`,
	"uploads-php":  `wp-content/uploads/.*\.(?:php\d?|phtml|phar)(?:/|$)`,
	"cache-php":    `wp-content/(?:[^/]+/)*cache/.*\.(?:php\d?|phtml|phar)(?:/|$)`,
	"includes-php": `wp-includes/(?!js/tinymce/wp-tinymce\.php$|ms-files\.php$).*\.(?:php\d?|phtml|phar)(?:/|$)`,
	"sensitive":    `(?:readme\.html|license\.txt|licenza\.html|(?:.*/)?[^/]+\.(?:log|sql|sh|bak|old|orig|swp|inc|ini|dist|exe|cgi))$`,
	"xmlrpc":       `xmlrpc\.php$`,
}

// wordpressConf sono le regole di nginx, prima di tutte le altre del sito.
func (r *record) wordpressConf() string {
	if r.WordPress == nil || r.Kind != "php" {
		return ""
	}
	var conf strings.Builder
	if r.WordPress.ProtectUser != "" {
		fmt.Fprintf(&conf, "    auth_basic \"Area riservata\";\n    auth_basic_user_file %s;\n", passwordFile(r.Domain))
	}
	prefix := "/"
	if r.WordPress.WebPath != "" {
		prefix = "/" + r.WordPress.WebPath + "/"
	}
	prefix = regexp.QuoteMeta(prefix)
	for _, id := range wpNginxMeasures {
		if !slices.Contains(r.WordPress.Measures, id) {
			continue
		}
		switch id {
		case "authors": // solo in home: nell'amministrazione "author" filtra gli articoli
			fmt.Fprintf(&conf, "    if ($request_uri ~* %s) {\n        return 403;\n    }\n",
				nginxQuote("^"+prefix+`(?:index\.php)?\?(?:.*&)?author(?:=|%3d)\{?\d`))
		case "hotlink":
			fmt.Fprintf(&conf, `    valid_referers none blocked server_names;
    set $nyra_hotlink "$invalid_referer";
    if ($uri ~* "\\.(?:jpe?g|png|gif|webp|avif|svg)$") {
        set $nyra_hotlink "${nyra_hotlink}i";
    }
    if ($nyra_hotlink = "1i") {
        return 403;
    }
`)
		default:
			fmt.Fprintf(&conf, "    location ~* %s {\n        deny all;\n    }\n", nginxQuote("^"+prefix+wpBlocked[id]))
		}
	}
	return conf.String()
}

// withoutPassword: Let's Encrypt deve poter leggere le verifiche.
func (r *record) withoutPassword() string {
	if r.WordPress == nil || r.WordPress.ProtectUser == "" {
		return ""
	}
	return "        auth_basic off;\n"
}

func (r *record) measures(info *wpInfo) []wpMeasure {
	out := []wpMeasure{}
	applied := r.wp().Measures
	for _, id := range wpNginxMeasures {
		out = append(out, wpMeasure{ID: id, Active: slices.Contains(applied, id), Basic: slices.Contains(wpBasic, id), Revert: true})
	}
	for _, id := range []string{"permissions", "keys", "file-edit", "admin-name", "concat", "pingbacks", "db-prefix"} {
		item := wpMeasure{ID: id, Active: info.Safe[id], Basic: slices.Index([]string{"permissions", "keys", "file-edit", "admin-name"}, id) >= 0,
			Revert: id == "file-edit" || id == "concat" || id == "pingbacks"}
		if id == "db-prefix" && info.Multisite {
			item.Problem = "Non disponibile per una rete di siti."
		}
		out = append(out, item)
	}
	return out
}

// changeWordPress cambia le impostazioni di Nyra per questo WordPress e nginx.
func changeWordPress(domain string, change func(*record, *wpSettings) error, logLine func(string)) error {
	mu.Lock()
	defer mu.Unlock()
	out, err := changeNginx(databaseRequest(protocol.Object{"domain": domain}), "varrà quando lo riaccendi", func(r *record) error {
		settings := r.wp()
		if dir, found := r.wordpressDir(); found {
			settings.WebPath = r.webPath(dir)
		}
		settings.Measures = slices.Clone(settings.Measures)
		if err := change(r, &settings); err != nil {
			return err
		}
		r.WordPress = &settings
		return nil
	})
	if saved, ok := out.(mutateResult); ok && saved.Warning != nil {
		logLine(*saved.Warning)
	}
	return err
}

// permissionsScript: i collegamenti non si seguono.
const permissionsScript = `me=$(id -un)
find . -type d -user "$me" -exec chmod u+rwx,go+rx,go-w {} +
find . -type f -user "$me" -exec chmod u+rw,go+r,go-w {} +
others=$(find . ! -user "$me" | wc -l)
if [ "$others" != 0 ]; then echo "attenzione: $others file non sono dell'utente del sito e restano come sono"; fi
for config in wp-config.php ../wp-config.php; do
    if [ -f "$config" ] && [ ! -L "$config" ]; then chmod 600 "$config"; break; fi
done
`

// adminScript cambia il nome dell'utente, che resta lo stesso con i suoi contenuti.
const adminScript = `wp --skip-plugins --skip-themes eval '
global $wpdb;
foreach (array("admin", "administrator") as $old) {
	$user = get_user_by("login", $old);
	if (!$user) { continue; }
	do { $new = "admin-" . strtolower(wp_generate_password(6, false)); } while (username_exists($new));
	if ($wpdb->update($wpdb->users, array("user_login" => $new, "user_nicename" => $new), array("ID" => $user->ID)) === false) { WP_CLI::error($wpdb->last_error); }
	if ($user->display_name === $old) { $wpdb->update($wpdb->users, array("display_name" => $new), array("ID" => $user->ID)); }
	clean_user_cache($user);
	if (is_multisite()) { update_site_option("site_admins", array_map(function ($name) use ($old, $new) { return $name === $old ? $new : $name; }, (array) get_site_option("site_admins"))); }
	WP_CLI::log("L" . chr(39) . "utente $old ora si chiama $new: da adesso si entra con questo nome.");
}'
`

// prefixScript rinomina tutte le tabelle con un comando solo, che riesce o fallisce
// per intero.
const prefixScript = `new=$(wp --skip-plugins --skip-themes eval '
global $wpdb, $table_prefix;
$new = "wp" . strtolower(wp_generate_password(5, false)) . "_";
$names = $wpdb->get_col($wpdb->prepare("SELECT table_name FROM information_schema.tables WHERE table_schema = DATABASE() AND table_type = \"BASE TABLE\" AND table_name LIKE %s", $wpdb->esc_like($table_prefix) . "%"));
if (!$names) { WP_CLI::error("nessuna tabella"); }
$pairs = array();
foreach ($names as $name) { $pairs[] = "$name" === "" ? "" : chr(96) . $name . chr(96) . " TO " . chr(96) . $new . substr($name, strlen($table_prefix)) . chr(96); }
$old = $table_prefix;
if ($wpdb->query("RENAME TABLE " . implode(", ", $pairs)) === false) { WP_CLI::error($wpdb->last_error); }
$wpdb->query($wpdb->prepare("UPDATE {$new}options SET option_name = %s WHERE option_name = %s", $new . "user_roles", $old . "user_roles"));
$wpdb->query($wpdb->prepare("UPDATE {$new}usermeta SET meta_key = CONCAT(%s, SUBSTRING(meta_key, %d)) WHERE meta_key LIKE %s", $new, strlen($old) + 1, $wpdb->esc_like($old) . "%"));
echo $new;' | tail -n1)
case "$new" in wp?????_) ;; *) echo "prefisso inatteso: $new"; exit 1 ;; esac
wp config set table_prefix "$new" --type=variable
echo "il nuovo prefisso è $new"
`

var wpApply = map[string]string{
	"permissions": permissionsScript,
	"keys":        "wp config shuffle-salts\necho 'tutti gli utenti dovranno entrare di nuovo'\n",
	"file-edit":   "wp config set DISALLOW_FILE_EDIT true --raw\n",
	"concat":      "wp config set CONCATENATE_SCRIPTS false --raw\n",
	"pingbacks": `wp option update default_ping_status closed
wp option update default_pingback_flag 0
wp eval 'global $wpdb; $wpdb->query("UPDATE $wpdb->posts SET ping_status = \"closed\" WHERE post_status <> \"trash\"");'
`,
	"admin-name": adminScript,
	"db-prefix":  prefixScript,
}

var wpRevert = map[string]string{
	"file-edit": "wp config delete DISALLOW_FILE_EDIT\n",
	"concat":    "wp config delete CONCATENATE_SCRIPTS\n",
	"pingbacks": "wp option update default_ping_status open\nwp option update default_pingback_flag 1\n",
}

// SecureWordPress applica e toglie misure di sicurezza.
func SecureWordPress(request *protocol.Request) (any, error) {
	payload := request.Operation.Payload
	r, dir, err := wordpressSite(payload.String("domain"))
	if err != nil {
		return nil, err
	}
	apply, revert := payload.Strings("apply"), payload.Strings("revert")
	if len(apply)+len(revert) == 0 {
		return nil, errors.New("scegli almeno una misura")
	}
	for _, id := range revert {
		if wpRevert[id] == "" && !slices.Contains(wpNginxMeasures, id) {
			return nil, fmt.Errorf("la misura %q non si può togliere", id)
		}
	}
	return startWordPress(r, dir, "security", "misure di sicurezza", func(j *wpJob) error {
		// queste non si possono togliere
		if slices.Contains(apply, "db-prefix") || slices.Contains(apply, "admin-name") {
			info, err := r.inspect(dir, false)
			if err != nil {
				return err
			}
			if info.Multisite && slices.Contains(apply, "db-prefix") {
				return errors.New("in una rete di siti il prefisso non si può cambiare")
			}
			if _, err := j.newPoint("prima delle misure di sicurezza"); err != nil {
				return err
			}
		}
		j.title("Regole di nginx")
		if err := changeWordPress(r.Domain, func(_ *record, s *wpSettings) error {
			s.Measures = slices.DeleteFunc(s.Measures, func(id string) bool { return slices.Contains(revert, id) })
			for _, id := range apply {
				if slices.Contains(wpNginxMeasures, id) && !slices.Contains(s.Measures, id) {
					s.Measures = append(s.Measures, id)
				}
			}
			return nil
		}, j.log); err != nil {
			return err
		}
		// permissions per ultima: le altre riscrivono wp-config.php
		for _, id := range []string{"keys", "file-edit", "concat", "pingbacks", "admin-name", "db-prefix", "permissions"} {
			script := ""
			if slices.Contains(apply, id) {
				script = wpApply[id]
			} else if slices.Contains(revert, id) {
				script = wpRevert[id]
			}
			if script == "" {
				continue
			}
			j.title(id)
			if err := j.run(script); err != nil {
				return err
			}
		}
		return j.finish()
	})
}

// ------------------------------------------------------------ password sul sito

func passwordFile(domain string) string { return filepath.Join(siteDir(domain), "htpasswd") }

func hashPassword(password string) string {
	salt := make([]byte, 8)
	rand.Read(salt)
	sum := sha1.Sum(append([]byte(password), salt...)) // il più forte che nginx capisce ovunque
	return "{SSHA}" + base64.StdEncoding.EncodeToString(append(sum[:], salt...))
}

// ProtectWordPress chiede una password a chi apre il sito. Il file lo leggono solo root
// e i web server.
func ProtectWordPress(request *protocol.Request) (any, error) {
	payload := request.Operation.Payload
	r, _, err := wordpressSite(payload.String("domain"))
	if err != nil {
		return nil, err
	}
	name, password := payload.OptionalString("username"), payload.OptionalString("password")
	if name != nil {
		if password == nil {
			return nil, errors.New("indica una password")
		}
		_, web, err := ids(stack.WebUser)
		if err != nil {
			return nil, err
		}
		file := passwordFile(r.Domain)
		if err := system.WriteAtomic(file, []byte(*name+":"+hashPassword(*password)+"\n"), 0o600); err != nil {
			return nil, err
		}
		if err := errors.Join(os.Chown(file, 0, web), os.Chmod(file, 0o640)); err != nil {
			return nil, err
		}
	}
	warning := ""
	err = changeWordPress(r.Domain, func(_ *record, s *wpSettings) error {
		s.ProtectUser = ""
		if name != nil {
			s.ProtectUser = *name
		}
		return nil
	}, func(line string) { warning = line })
	if err == nil && name == nil {
		err = remove(passwordFile(r.Domain))
	}
	if err != nil {
		return nil, err
	}
	return result(warning), nil
}

// ---------------------------------------------------------------- impostazioni

// maintenanceOn: con l'ora di adesso scritta nel file WordPress lo ignorerebbe dopo dieci
// minuti, così invece la calcola a ogni visita.
const maintenanceOn = `printf '<?php $upgrading = time(); // manutenzione accesa da Nyra\n' >.maintenance
`

func MaintenanceWordPress(request *protocol.Request) (any, error) {
	payload := request.Operation.Payload
	r, dir, err := wordpressSite(payload.String("domain"))
	if err != nil {
		return nil, err
	}
	script := "rm -f .maintenance\n"
	if payload.Bool("enabled", false) {
		script = maintenanceOn
	}
	if _, err = r.quickAs("WordPress", dir, script, quickLaravel); err != nil {
		return nil, err
	}
	sync := func() {
		mu.Lock()
		defer mu.Unlock()
		if now := readRecord(r.Domain); now != nil && now.cacheActive() {
			if _, err := now.clearCache(); err != nil {
				log.Printf("cache of %s: %v", r.Domain, err)
			}
		}
	}
	sync()
	return nil, nil
}

func truth(value bool) string {
	if value {
		return "true"
	}
	return "false"
}

func (r *record) debugFile() string { return filepath.Join(siteData(r.User), "wordpress-debug.log") }

// debugScript: il log va fuori dal web, perché può contenere dati dei visitatori.
func (r *record) debugScript(debug protocol.Object) string {
	on := func(name string) bool { return debug.Bool(name, false) }
	script := ""
	for _, item := range [][2]string{{"WP_DEBUG", truth(on("enabled"))}, {"WP_DEBUG_DISPLAY", truth(on("display"))},
		{"SCRIPT_DEBUG", truth(on("scripts"))}, {"SAVEQUERIES", truth(on("queries"))}} {
		script += "wp config set " + item[0] + " " + item[1] + " --raw >/dev/null\n"
	}
	if on("log") {
		return script + "wp config set WP_DEBUG_LOG " + quote(r.debugFile()) + " >/dev/null\n"
	}
	return script + "wp config set WP_DEBUG_LOG false --raw >/dev/null\n"
}

func SettingsWordPress(request *protocol.Request) (any, error) {
	payload := request.Operation.Payload
	r, dir, err := wordpressSite(payload.String("domain"))
	if err != nil {
		return nil, err
	}
	if wpJobs.running(r.Domain) != nil {
		return nil, errors.New("è in corso un'operazione su questo sito: attendi che finisca")
	}
	script := ""
	if debug, ok := payload.Object("debug"); ok {
		script += r.debugScript(debug)
	}
	if payload["indexing"] != nil {
		value := "0"
		if payload.Bool("indexing", true) {
			value = "1"
		}
		script += "wp --skip-plugins --skip-themes option update blog_public " + value + " >/dev/null\n"
	}
	auto, changesAuto := payload.Object("auto")
	if changesAuto {
		if auto.Bool("managed", false) {
			script += "wp config set AUTOMATIC_UPDATER_DISABLED true --raw >/dev/null\n"
		} else if r.wp().Auto.Managed {
			script += "wp config delete AUTOMATIC_UPDATER_DISABLED >/dev/null || true\n"
		}
	}
	cron, changesCron := payload.Bool("cron", false), payload["cron"] != nil
	if changesCron {
		if cron {
			script += "wp config set DISABLE_WP_CRON true --raw >/dev/null\n"
		} else {
			script += "wp config delete DISABLE_WP_CRON >/dev/null 2>&1 || true\n"
		}
	}
	if script != "" {
		if _, err := r.wpRun(dir, script, quickWordPress); err != nil {
			return nil, err
		}
	}
	warning := ""
	if changesCron {
		if err := r.wordpressCron(dir, cron); err != nil {
			return nil, err
		}
	}
	if changesAuto {
		err = changeWordPress(r.Domain, func(_ *record, s *wpSettings) error {
			s.Auto = wpAuto{auto.Bool("managed", false), auto.String("core"), auto.Bool("plugins", false), auto.Bool("themes", false)}
			return nil
		}, func(line string) { warning = line })
	}
	return result(warning), err
}

// wordpressCron sostituisce wp-cron, che parte con le visite, con un'attività del sito:
// si vede e si regola nella scheda Cron.
func (r *record) wordpressCron(dir string, enabled bool) error {
	id := r.wp().CronID
	if enabled == (id != "") {
		return nil
	}
	next := ""
	if enabled {
		next = strings.ToLower(rand.Text()[:8])
	}
	if _, err := changeCron(r.Domain, func(list []cronJob) ([]cronJob, error) {
		if !enabled {
			return slices.DeleteFunc(list, func(job cronJob) bool { return job.ID == id }), nil
		}
		if len(list) >= maxCronJobs {
			return nil, fmt.Errorf("un sito può avere al massimo %d attività", maxCronJobs)
		}
		folder := filepath.Join(r.Root, filepath.FromSlash(dir))
		return append(list, cronJob{next, "WordPress (wp-cron)", "*/5 * * * *", "cd " + quote(folder) + " && wp cron event run --due-now --quiet", true}), nil
	}); err != nil {
		return err
	}
	return changeWordPress(r.Domain, func(_ *record, s *wpSettings) error {
		s.CronID = next
		return nil
	}, func(string) {})
}

func LogsWordPress(request *protocol.Request) (any, error) {
	payload := request.Operation.Payload
	r, _, err := wordpressSite(payload.String("domain"))
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(siteData(r.User))
	if err != nil {
		return nil, err
	}
	defer root.Close()
	file, err := root.OpenFile("wordpress-debug.log", openNoWait, 0)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]string{"logs": ""}, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	if info, err := file.Stat(); err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("non è un file di log")
	}
	text, err := system.LastLines(file, payloadLines(payload))
	return map[string]string{"logs": text}, err
}

// -------------------------------------------------------------------- accesso

const loginLife = time.Minute

// loginPage fa entrare una volta sola: si elimina prima di fare qualsiasi altra cosa. Il
// nome è casuale e lo conosce solo chi lo ha chiesto.
func loginPage(user int, expires time.Time) string {
	return fmt.Sprintf(`<?php
// Creato da Nyra per entrare una volta sola, scade dopo un minuto.
if (!@unlink(__FILE__) || time() > %d) { http_response_code(404); exit; }
require __DIR__ . '/wp-load.php';
$user = get_user_by('id', %d);
if (!$user || !user_can($user, 'manage_options')) { http_response_code(403); exit; }
nocache_headers();
header('Referrer-Policy: no-referrer');
wp_set_current_user($user->ID);
wp_set_auth_cookie($user->ID, false);
wp_safe_redirect(admin_url());
exit;
`, expires.Unix(), user)
}

func LoginWordPress(request *protocol.Request) (any, error) {
	payload := request.Operation.Payload
	r, dir, err := wordpressSite(payload.String("domain"))
	if err != nil {
		return nil, err
	}
	if !isEnabled(r.Domain) {
		return nil, errors.New("il sito è sospeso")
	}
	info, err := r.inspect(dir, false)
	if err != nil {
		return nil, err
	}
	if info.Maintenance {
		return nil, errors.New("con la manutenzione accesa WordPress non fa entrare nessuno: spegnila prima")
	}
	id := 0
	if wanted := payload.OptionalInt("user"); wanted != nil {
		id = *wanted
	}
	index := slices.IndexFunc(info.Admins, func(a wpAdmin) bool { return id == 0 || a.ID == id })
	if index < 0 {
		return nil, errors.New("amministratore non trovato")
	}
	address, err := url.Parse(info.URL)
	if err != nil || address.Host != r.Domain && !slices.Contains(r.Aliases, address.Host) {
		return nil, fmt.Errorf("WordPress usa l'indirizzo %s, che non è di questo sito: cambialo prima", info.URL)
	}
	name := "nyra-login-" + strings.ToLower(rand.Text()) + ".php"
	if _, err := r.quickAs("WordPress", dir, "umask 077\nprintf %s "+quote(loginPage(info.Admins[index].ID, time.Now().Add(loginLife)))+" >"+name+"\n", quickLaravel); err != nil {
		return nil, err
	}
	time.AfterFunc(loginLife+5*time.Second, func() { // se nessuno lo ha usato
		if root, err := os.OpenRoot(r.Root); err == nil {
			defer root.Close()
			_ = root.Remove(path.Join(dir, name))
		}
	})
	return map[string]string{"url": strings.TrimRight(info.URL, "/") + "/" + name}, nil
}

func PasswordWordPress(request *protocol.Request) (any, error) {
	payload := request.Operation.Payload
	r, dir, err := wordpressSite(payload.String("domain"))
	if err != nil {
		return nil, err
	}
	// dallo stdin: tra gli argomenti la vedrebbe ogni utente del server
	script := fmt.Sprintf("printf '%%s\\n' %s | wp --skip-plugins --skip-themes user update %d --skip-email --prompt=user_pass >/dev/null 2>&1",
		quote(payload.String("password")), *payload.OptionalInt("user"))
	if _, err := r.wpRun(dir, script, quickWordPress); err != nil {
		return nil, errors.New("la password non è stata cambiata: l'utente esiste ancora?")
	}
	return nil, nil
}
