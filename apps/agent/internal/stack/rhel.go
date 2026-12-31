package stack

import (
	"embed"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"nyra/agent/internal/packages"
	"nyra/agent/internal/system"
)

// Le differenze delle app su RHEL, AlmaLinux e Rocky Linux: da dove vengono i
// pacchetti, come si chiamano e dove tengono i file. Dopo l'estrazione i file si
// ritrovano dove li mettono i pacchetti di Debian: configurazioni, servizi e
// siti non sanno su quale sistema sono.

// Le chiavi dei soli repository rpm; gli altri produttori usano la stessa dei .deb:
//
//	remi-9          B1ABF71E14C9D74897E198A8B19527F1478F8947  https://rpms.remirepo.net/enterprise/9/RPM-GPG-KEY-remi
//	remi-10         CF1DF0057CE85DFF5B2F2A37C2FD3B2C2A0948E4  https://rpms.remirepo.net/enterprise/10/RPM-GPG-KEY-remi
//	epel-9          FF8AD1344597106ECE813B918A3872BF3228467C  https://dl.fedoraproject.org/pub/epel/RPM-GPG-KEY-EPEL-9
//	epel-10         7D8D15CBFC4E62688591FB2633D98517E37ED158  https://dl.fedoraproject.org/pub/epel/RPM-GPG-KEY-EPEL-10
//	redis-rpm       5DAA5A7FCE7450B903D32E3729433865E9392AB4  https://packages.redis.io/keys/rpm
//	postgresql-rpm  D4BF08AE67A0B4C7A1DBCCD240BCA2B408B40D20  https://download.postgresql.org/pub/repos/yum/keys/PGDG-RPM-GPG-KEY-RHEL
//	litespeed-rpm   42259994257E19EB6A91CA853F6F627083084D0E  https://rpms.litespeedtech.com/centos/RPM-GPG-KEY-litespeed (solo la 9)
//	frankenphp-rpm  91531BFD00422E93810EC964EE324C271A78797B  https://key.henderkes.com/static-php.asc
var (
	//go:embed keys/remi-*.asc
	remiKeys embed.FS
	//go:embed keys/epel-*.asc
	epelKeys embed.FS
	//go:embed keys/redis-rpm.asc
	redisRPMKey []byte
	//go:embed keys/postgresql-rpm.asc
	postgresqlRPMKey []byte
	//go:embed keys/litespeed-rpm.asc
	litespeedRPMKey []byte
	//go:embed keys/frankenphp-rpm.asc
	frankenphpRPMKey []byte
)

func init() {
	if packages.RHEL() {
		adaptToRHEL()
	}
}

func adaptToRHEL() {
	nobodyGroup = "nobody"
	adaptApache()

	mariadb.packages = always(`^MariaDB-(server|client|common)$`)
	mariadb.skip = regexp.MustCompile(`^lib(mariadb|perl)`)
	mariadb.arrange = librariesOf("mysql")

	mysql.packages = always(`^mysql-community-(server|client|common)$`)
	mysql.skip = regexp.MustCompile(`^libmysqlclient|^libperl`)
	mysql.versions = mysqlRPMVersions
	mysql.arrange = librariesOf("mysql")

	postgresql.packages = func(series string) *regexp.Regexp {
		return regexp.MustCompile("^postgresql" + series + "(-server|-libs|-contrib)?$")
	}
	postgresql.skip = regexp.MustCompile(`^lib(pq|LLVM)`)
	postgresql.arrange = before(postgresql.arrange, layoutPostgresql)

	redis.packages = always("^redis$")

	node.system = []string{"libatomic"}

	openlitespeed.skip, openlitespeed.system = nil, []string{"libcrypt.so.1()(64bit)"} // il pacchetto non lo dichiara

	php.Description = "PHP-FPM con le estensioni più usate, dai pacchetti di Remi Collet, che mantiene PHP in Fedora."
	php.packages = func(series string) *regexp.Regexp {
		return regexp.MustCompile("^" + remiName(series) + "-php-(common|cli|fpm|opcache|process|mysqlnd|pgsql|pdo|gd|intl|mbstring|xml|" +
			"pecl-zip|bcmath|soap|gmp|ldap|sodium|pecl-redis6|pecl-igbinary)$")
	}
	php.extensions = func(series string) string { return remiName(series) + "-php-" }
	php.versions = phpRPMVersions
	php.epel, php.support = true, remiSource
	php.arrange = before(php.arrange, layoutPHP)

	lsphp.packages = func(series string) *regexp.Regexp {
		return regexp.MustCompile("^" + lsphpName(series) + "(-(common|opcache|process|mysqlnd|pgsql|pdo|gd|intl|mbstring|xml|" +
			"zip|bcmath|soap|gmp|ldap|sodium|pecl-redis|pecl-igbinary))?$")
	}
	lsphp.epel, lsphp.support = true, remiSource
	lsphp.arrange = before(lsphp.arrange, layoutLSPHP)

	frankenphp.packages = always("^(frankenphp|php-zts-(cli|embed|bcmath|bz2|curl|fileinfo|gd|gmp|igbinary|intl|ldap|mysqli|" +
		"pdo_mysql|pdo_pgsql|pdo_sqlite|pgsql|redis|soap|sqlite3|xsl|zip))$")
	frankenphp.versions = frankenphpRPMVersions
	frankenphp.arrange = before(frankenphp.arrange, func(root string, _ paths) error {
		if err := os.MkdirAll(root+"/usr/lib", 0o755); err != nil {
			return err
		}
		// i programmi le cercano già in usr/lib: da lì un collegamento porta a lib64
		target := root + "/usr/lib/php-zts"
		if info, err := os.Lstat(target); err == nil && info.Mode()&os.ModeSymlink != 0 {
			if err := os.Remove(target); err != nil {
				return err
			}
		}
		return os.Rename(root+"/usr/lib64/php-zts", target)
	})
}

// before esegue first e poi next, che può essere nil.
func before(next, first func(root string, p paths) error) func(root string, p paths) error {
	return func(root string, p paths) error {
		if err := first(root, p); err != nil {
			return err
		}
		return next(root, p)
	}
}

// link crea in root un collegamento relativo, e le cartelle che servono.
func link(root, name, target string) error {
	path := filepath.Join(root, name)
	relative, err := filepath.Rel(filepath.Dir(path), filepath.Join(root, target))
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.Symlink(relative, path)
}

// librariesOf: le librerie a 64 bit stanno in /usr/lib64.
func librariesOf(name string) func(root string, _ paths) error {
	return func(root string, _ paths) error { return link(root, "usr/lib/"+name, "usr/lib64/"+name) }
}

func layoutPostgresql(root string, p paths) error {
	if err := link(root, "usr/lib/postgresql/"+p.series, "usr/pgsql-"+p.series); err != nil {
		return err
	}
	// arrangePostgresql la cerca in una cartella di usr/lib
	found, err := filepath.Glob(root + "/usr/pgsql-*/lib/libpq.so.5*")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(root+"/usr/lib/libpq", 0o755); err != nil {
		return err
	}
	for _, file := range found {
		if err := os.Rename(file, filepath.Join(root, "usr/lib/libpq", filepath.Base(file))); err != nil {
			return err
		}
	}
	return nil
}

// ---------------------------------------------------------------------- PHP

// remiName: la serie 8.5 si chiama php85.
func remiName(series string) string { return "php" + strings.ReplaceAll(series, ".", "") }

func remiSource() source {
	_, release := packages.Distro()
	key, _ := remiKeys.ReadFile("keys/remi-" + release + ".asc")
	return source{url: "https://rpms.remirepo.net/enterprise/" + release + "/safe/" + rpmArch(), key: key, rpm: true}
}

func layoutPHP(root string, p paths) error {
	name := remiName(p.series)
	programs := "opt/remi/" + name + "/root/usr/"
	if err := os.RemoveAll(root + "/usr"); err != nil { // comandi per il sistema, con percorsi assoluti
		return err
	}
	for from, to := range map[string]string{
		"usr/sbin/php-fpm" + p.series: programs + "sbin/php-fpm",
		"usr/bin/php" + p.series:      programs + "bin/php",
		"usr/lib/php/20-modules":      programs + "lib64/php/modules",
	} {
		if err := link(root, from, to); err != nil {
			return err
		}
	}
	return moveSettings(filepath.Join(root, "etc/opt/remi", name), filepath.Join(root, "usr/lib/php", p.series), filepath.Join(root, "etc/php", p.series))
}

func layoutLSPHP(root string, p paths) error {
	base := filepath.Join(litespeedHome, lsphpName(p.series))
	if err := link(root, base+"/lib/php/20-modules", base+"/lib64/php/modules"); err != nil {
		return err
	}
	base = filepath.Join(root, base)
	return moveSettings(base+"/etc", filepath.Join(base, "lib/php", p.series), filepath.Join(base, "etc/php", p.series))
}

// phpModulePath: ionCube e poche altre indicano il file con il percorso completo.
var phpModulePath = regexp.MustCompile(`(?m)^(\s*(?:zend_)?extension\s*=\s*)"?/\S*/([^/\s"]+\.so)"?`)

// moveSettings porta php.ini e php.d di from dove li tiene Debian: il primo in
// ini, i file delle estensioni in extensions/mods-available.
func moveSettings(from, ini, extensions string) error {
	files, err := filepath.Glob(from + "/php.d/*.ini")
	if err != nil {
		return err
	}
	for _, file := range files {
		content, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		if err := os.WriteFile(file, phpModulePath.ReplaceAll(content, []byte("${1}${2}")), 0o644); err != nil {
			return err
		}
	}
	if err := gatherSettings(from+"/php.ini", from+"/php.d"); err != nil {
		return err
	}
	for _, dir := range []string{ini, extensions} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	if err := os.Rename(from+"/php.ini", ini+"/php.ini-production"); err != nil {
		return err
	}
	return os.Rename(from+"/php.d", extensions+"/mods-available")
}

var remiServer = regexp.MustCompile(`^php(\d)(\d+)-php-fpm$`)

// phpRPMVersions: di ogni serie si propone solo l'ultima versione.
func phpRPMVersions(_, _ string) ([]Version, error) {
	from := remiSource()
	list, err := index(from, "")
	if err != nil {
		return nil, err
	}
	latest := map[string]Version{}
	for _, version := range releases(slices.DeleteFunc(slices.Clone(list), func(p published) bool { return !remiServer.MatchString(p.name) }), from, "") {
		if known, ok := latest[version.Series]; !ok || compare(version.Version, known.Version) > 0 {
			latest[version.Series] = version
		}
	}
	out := []Version{}
	for _, version := range latest {
		version.extensions = publishedExtensions(list, php.extensions(version.Series))
		out = append(out, version)
	}
	return out, phpSupport(out)
}

// frankenphpBuild: un solo repository ha i pacchetti di tutte le serie, che si
// distinguono dalla versione: "1.14.3_85", "1.13.2_85.12", oppure "8.5.14" per PHP.
var frankenphpBuild = regexp.MustCompile(`_(\d)(\d)(?:[.+].*)?$`)

// frankenphpTrial: i pacchetti fatti per una versione di prova di PHP, "8.6.0~rc7" o
// "3.4.0_86~rc7". Le estensioni sono altro: igbinary si pubblica solo come "3.2.17~rc1_84".
var frankenphpTrial = regexp.MustCompile(`^8\.\d+\.\d+~|_\d\d~`)

func frankenphpRPMSeries(p rpmPackage) string {
	if match := frankenphpBuild.FindStringSubmatch(p.version); match != nil {
		return match[1] + "." + match[2]
	}
	if match := upstream.FindStringSubmatch(p.full()); match != nil && slices.Contains(frankenphpSeries, seriesOf(match[1])) {
		return seriesOf(match[1])
	}
	return "" // le librerie comuni
}

// frankenphpKeep: di una serie contano i suoi pacchetti e quelli comuni.
func frankenphpKeep(series string) func(p rpmPackage) bool {
	return func(p rpmPackage) bool {
		if frankenphpTrial.MatchString(p.version) || strings.HasSuffix(p.name, "-debuginfo") {
			return false
		}
		own := frankenphpRPMSeries(p)
		return own == series || own == ""
	}
}

func frankenphpRPMVersions(_, release string) ([]Version, error) {
	from := source{url: "https://rpm.henderkes.com/" + rpmArch() + "/el" + release, key: frankenphpRPMKey, rpm: true}
	all, err := rpmIndex(from)
	if err != nil {
		return nil, err
	}
	out := []Version{}
	for _, series := range frankenphpSeries {
		from.keep = frankenphpKeep(series)
		list := []published{}
		set := newRPMSet(slices.DeleteFunc(slices.Clone(all), func(p rpmPackage) bool { return !from.keep(p) }), "")
		for name, item := range set {
			list = append(list, published{name, item.full()})
		}
		php, server := set["php-zts-cli"], set["frankenphp"]
		number, _, _ := strings.Cut(server.version, "_")
		if php.name == "" || number == "" || seriesOf(php.version) != series || frankenphpRPMSeries(server) != series {
			continue
		}
		from.pin = server.full()
		out = append(out, Version{Version: php.version + "-" + number, Series: series, Support: "stable", source: from,
			extensions: publishedExtensions(list, "php-zts-")})
	}
	return out, phpSupport(out)
}

// -------------------------------------------------------------------- MySQL

const mysqlRPMRepository = "https://repo.mysql.com/yum/"

// mysqlKeySince: da quando i pacchetti sono firmati con la chiave che Nyra conosce.
const mysqlKeySince = 1701388800 // 1 dicembre 2023

// mysqlRPMVersions: qui il repository conserva tutte le versioni di una serie. I
// nomi delle serie si ricavano da quello di apt, che le dichiara.
func mysqlRPMVersions(_, release string) ([]Version, error) {
	declared, err := fetch(mysqlRepository + "debian/dists/trixie/Release")
	if err != nil {
		return nil, err
	}
	channels := map[string]string{"mysql-8.0": "eol", "mysql-8.4": "lts"}
	for _, component := range strings.Fields(string(declared)) {
		match := mysqlComponent.FindStringSubmatch(component)
		switch {
		case match == nil:
		case match[1] != "":
			channels[strings.TrimSuffix(component, "-lts")] = "lts"
		case component == "mysql-innovation":
			channels[component] = "rolling"
		}
	}
	latest := "" // la serie corrente è solo l'ultima di innovation
	out := []Version{}
	for channel, support := range channels {
		from := source{url: mysqlRPMRepository + channel + "-community/el/" + release + "/" + rpmArch(), key: mysqlKey, rpm: true}
		list, err := rpmIndex(from)
		if err != nil {
			return nil, err
		}
		for _, item := range list {
			if item.name != "mysql-community-server" || item.built < mysqlKeySince || strings.Contains(item.version, "~") {
				continue
			}
			from.pin = item.full()
			out = append(out, Version{Version: item.version, Series: seriesOf(item.version), Support: support, source: from})
			if support == "rolling" && (latest == "" || compare(seriesOf(item.version), latest) > 0) {
				latest = seriesOf(item.version)
			}
		}
	}
	for i := range out {
		if out[i].Support == "rolling" && out[i].Series != latest {
			out[i].Support = "eol"
		}
	}
	// una serie può stare in due canali: vale quello che la mantiene
	slices.SortStableFunc(out, func(a, b Version) int {
		if order := compare(b.Version, a.Version); order != 0 {
			return order
		}
		return strings.Compare(b.Support, a.Support) // rolling, lts, eol
	})
	return slices.CompactFunc(out, func(a, b Version) bool { return a.Version == b.Version }), nil
}

// ---------------------------------------------------------------- PostgreSQL

const postgresqlRPMRepository = "https://download.postgresql.org/pub/repos/yum/"

// postgresqlRPM legge i repository, uno per serie.
func postgresqlRPM(release string, series []string) (sources []source, lists [][]published, err error) {
	sources, lists = make([]source, len(series)), make([][]published, len(series))
	failures := make([]error, len(series))
	var group sync.WaitGroup
	for i, major := range series {
		sources[i] = source{url: fmt.Sprintf("%s%s/redhat/rhel-%s-%s", postgresqlRPMRepository, major, release, rpmArch()), key: postgresqlRPMKey, rpm: true}
		group.Go(func() {
			if number, _ := strconv.Atoi(major); number >= 13 { // le altre non sono mai state pubblicate per la 9
				lists[i], failures[i] = index(sources[i], "")
			}
		})
	}
	group.Wait()
	for _, failure := range failures {
		if failure != nil {
			return nil, nil, failure
		}
	}
	return sources, lists, nil
}

// ------------------------------------------------------------------- Apache

// ApachePerSite: su RHEL manca il modulo che esegue ogni richiesta con l'utente
// del suo sito, quindi ogni sito ha un Apache suo (vedi il modulo sites).
func ApachePerSite() bool { return apache.unit == nil }

// adaptApache usa il pacchetto di sistema: qui è l'unico modo di avere le
// correzioni di sicurezza, che Red Hat aggiunge senza cambiare versione.
func adaptApache() {
	apache.Description = "Dietro nginx, per i siti che usano i file .htaccess: ognuno ha il suo, con il proprio utente. Dai pacchetti del sistema."
	apache.extra, apache.port, apache.rootLogs = nil, 0, false
	apache.unit, apache.prepare = nil, nil
	apache.system = []string{"httpd", "mailcap"} // mailcap ha /etc/mime.types; httpd.service resta spento
	apache.binaries = []string{"usr/sbin/apache2"}
	apache.versions = func(string, string) ([]Version, error) {
		stdout, stderr, err := system.Exec(nil, "dnf", "-q", "repoquery", "--latest-limit=1", "--queryformat=%{version}\n", "httpd-core")
		found := strings.Fields(stdout)
		if err != nil || len(found) == 0 {
			return nil, fmt.Errorf("i repository del sistema non indicano la versione di Apache: %s", strings.TrimSpace(stderr))
		}
		return []Version{{Version: found[0], Series: seriesOf(found[0]), Support: "stable", source: source{system: true}}}, nil
	}
	apache.arrange = func(root string, _ paths) error {
		for from, to := range map[string]string{
			"usr/sbin/apache2":        "/usr/sbin/httpd",
			"usr/lib/apache2/modules": "/usr/lib64/httpd/modules",
		} {
			path := filepath.Join(root, from)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				return err
			}
			if err := os.Symlink(to, path); err != nil {
				return err
			}
		}
		return nil
	}
	apache.config = func(p paths) (map[string]string, error) {
		return map[string]string{"httpd.conf": fmt.Sprintf(`# Creato da Nyra. Puoi modificarlo: gli aggiornamenti non lo sovrascrivono.
# Vale per tutti i siti: ognuno ha il suo Apache, che legge questo file.
ServerRoot %s/usr/lib/apache2
ServerName localhost
ErrorLog syslog:daemon
TypesConfig /etc/mime.types

%s
StartServers 1
MinSpareServers 1
MaxSpareServers 5
MaxRequestWorkers 50
%s`, p.current(), apacheLoad("log_config unixd version systemd mpm_prefork "+apacheModules), apacheCommon)}, nil
	}
	apache.test = func(p paths) command {
		return command{p.current() + "/usr/sbin/apache2", "-f", p.config("httpd.conf"), "-C", "Listen 127.0.0.1:1", "-C", "ErrorLog syslog:daemon", "-t"}
	}
}

// ApacheServer è il programma che esegue i siti.
func (i Instance) ApacheServer() string { return pathsOf(i).current() + "/usr/sbin/apache2" }
