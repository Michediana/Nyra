package stack

import (
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"nyra/agent/internal/system"
)

// Pacchetti di Ondřej Surý, che mantiene PHP e Apache in Debian: li pubblica su
// packages.sury.org e, solo per alcune versioni di Ubuntu, su Launchpad. Chiavi:
// 15058500A0235D97F5D10063B188E2B695BD4743, da https://packages.sury.org/php/apt.gpg
// B8DC7E53946656EFBCE4C1DD71DAEAAB4AD4CAB6, dalla pagina della PPA ondrej/php
var (
	//go:embed keys/sury-debian.asc
	suryDebianKey []byte
	//go:embed keys/sury-ubuntu.asc
	suryUbuntuKey []byte
)

func surySources(project, distro string) []source {
	own := source{url: "https://packages.sury.org/" + project, component: "main", key: suryDebianKey}
	if distro != "ubuntu" {
		return []source{own}
	}
	return []source{{url: "https://ppa.launchpadcontent.net/ondrej/" + project + "/ubuntu", component: "main", key: suryUbuntuKey}, own}
}

// firstPublished legge il primo repository che serve questa distribuzione: per
// Ubuntu 26.04 su Launchpad la cartella di PHP esiste ma è vuota.
func firstPublished(sources []source, codename string) (from source, list []published, err error) {
	for _, from = range sources {
		if list, err = index(from, codename); err != nil || len(list) > 0 {
			break
		}
	}
	return from, list, err
}

// phpPackages ci sono sempre; le altre estensioni si aggiungono (extensions.go).
const phpPackages = "common|cli|fpm|opcache|readline|json|mysql|pgsql|sqlite3|curl|gd|intl|mbstring|xml|zip|" +
	"bcmath|soap|bz2|gmp|ldap|redis|igbinary"

var php = &recipe{
	ID: "php", Name: "PHP", Category: "php",
	Description: "PHP-FPM con le estensioni più usate, dai pacchetti di Ondřej Surý, manutentore Debian di PHP.",
	account:     WebUser,
	packages: func(series string) *regexp.Regexp {
		return regexp.MustCompile("^php" + regexp.QuoteMeta(series) + "-(" + phpPackages + ")$")
	},
	extensions: func(series string) string { return "php" + series + "-" },
	rootLogs:   true,
	system:     []string{"tzdata"}, // questi pacchetti leggono i fusi orari di sistema
	binaries:   []string{"usr/sbin/php-fpm*", "usr/bin/php*", "usr/lib/php/20*/*.so"},
	versions:   phpVersions,
	arrange:    phpExtensions,
	editable:   []string{"php.ini", "php-fpm.conf"},
	config: func(p paths) (map[string]string, error) {
		base, err := os.ReadFile(p.current() + "/usr/lib/php/" + p.series + "/php.ini-production")
		if err != nil {
			return nil, err
		}
		return map[string]string{
			"php.ini": string(base) + phpIniDefaults,
			"php-fpm.conf": fmt.Sprintf(`; Creato da Nyra. Puoi modificarlo: gli aggiornamenti non lo sovrascrivono.
; Ogni sito ha un pool con il suo utente in sites.conf, riscritto dal pannello.
[global]
error_log = %s/error.log
; un reload lascia finire le richieste in corso
process_control_timeout = 10s

; PHP non parte senza almeno un pool: questo non lo usa nessuno
[nyra-empty]
user = nobody
group = %s
listen = %s
listen.mode = 0600
pm = ondemand
pm.max_children = 1

include = %s
`, p.logs(), nobodyGroup, p.socket(), p.config("sites.conf")),
		}, nil
	},
	prepare: func(p paths) error {
		if err := os.MkdirAll(system.WWWRoot(), 0o755); err != nil {
			return err
		}
		if err := os.MkdirAll(system.SiteData(), 0o711); err != nil {
			return err
		}
		return system.WriteAtomic(p.config("sites.conf"), nil, 0o644)
	},
	unit: func(p paths) string {
		return webUnit(p, "PHP "+p.series, "notify", append(phpCommand(p), "--nodaemonize"),
			p.logs()+" "+system.SiteData()+" "+system.WWWRoot(),
			"Environment=PHP_INI_SCAN_DIR="+phpScanDir(p)+"\nExecReload=/bin/sh -c 'kill -USR2 $MAINPID'\nProtectProc=invisible\n"+privileges+"\n")
	},
	test: func(p paths) command {
		return append(command{"env", "PHP_INI_SCAN_DIR=" + phpScanDir(p)}, append(phpCommand(p), "-t")...)
	},
}

const phpConfD = "nyra/conf.d"

const phpIniDefaults = `
; --- Aggiunto da Nyra. Puoi modificare questo file: gli aggiornamenti non lo
; sovrascrivono. Valgono le righe più in basso.
upload_max_filesize = 128M
post_max_size = 128M
session.gc_probability = 1
`

func phpScanDir(p paths) string { return p.current() + "/" + phpConfD }

func phpCommand(p paths) command {
	return command{p.current() + "/usr/sbin/php-fpm" + p.series, "-c", p.config("php.ini"), "--fpm-config", p.config("php-fpm.conf")}
}

// nobodyGroup è il gruppo dell'utente nobody.
var nobodyGroup = "nogroup"

// numbered: il nome del file dice già l'ordine.
var numbered = regexp.MustCompile(`^\d\d-`)

var phpPriority = regexp.MustCompile(`(?m)^; priority=(\d+)`)

func phpExtensions(root string, p paths) error {
	// le estensioni mantenute a parte (redis, apcu) hanno il file in mods-available
	return enableExtensions(root, p, "/usr/lib/php/20*",
		"/usr/share/php"+p.series+"-*/*/*.ini", "/etc/php/"+p.series+"/mods-available/*.ini")
}

// enableExtensions fa ciò che nel sistema fa phpenmod: attiva ogni estensione
// estratta, nell'ordine indicato dal suo pacchetto.
func enableExtensions(root string, p paths, modules string, settings ...string) error {
	folders, err := filepath.Glob(root + modules)
	if err != nil {
		return err
	}
	if len(folders) != 1 {
		return fmt.Errorf("attesa una sola cartella di estensioni, trovate %d", len(folders))
	}
	dir := filepath.Join(root, phpConfD)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	// la memoria di opcache è unica: validate_permission impedisce a un sito di
	// usare la copia di uno script che non potrebbe leggere
	first := "extension_dir = " + p.current() + filepath.ToSlash(strings.TrimPrefix(folders[0], root)) + "\nopcache.validate_permission = 1\n"
	if err := os.WriteFile(dir+"/00-nyra.ini", []byte(first), 0o644); err != nil {
		return err
	}
	files := []string{}
	for _, pattern := range settings {
		found, err := filepath.Glob(root + pattern)
		if err != nil {
			return err
		}
		files = append(files, found...)
	}
	for _, file := range files {
		content, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		priority := "20"
		if match := phpPriority.FindSubmatch(content); match != nil {
			priority = string(match[1])
		}
		name := priority + "-" + filepath.Base(file)
		if numbered.MatchString(filepath.Base(file)) { // "01-ioncube.ini" va prima di tutte
			name = filepath.Base(file)
		}
		if err := os.WriteFile(dir+"/"+name, content, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// phpVersions: di ogni serie il repository pubblica solo l'ultima versione.
func phpVersions(distro, codename string) ([]Version, error) {
	from, list, err := firstPublished(surySources("php", distro), codename)
	if err != nil {
		return nil, err
	}
	out := []Version{}
	for _, item := range list {
		series, ok := strings.CutSuffix(strings.TrimPrefix(item.name, "php"), "-fpm")
		if !ok || !strings.Contains(series, ".") {
			continue
		}
		for _, version := range releases([]published{item}, from, item.name) {
			version.extensions = publishedExtensions(list, "php"+series+"-")
			out = append(out, version)
		}
	}
	return out, phpSupport(out)
}

// phpSupport aggiunge fino a quando php.net corregge ogni serie.
func phpSupport(versions []Version) error {
	var branches []struct {
		Branch string `json:"branch"`
		State  string `json:"state"`
		End    string `json:"security_support_end"`
	}
	if err := fetchJSON("https://www.php.net/releases/branches.php", &branches); err != nil {
		return err
	}
	for i := range versions {
		version := &versions[i]
		version.Support = "eol"
		for _, branch := range branches {
			if branch.Branch != version.Series {
				continue
			}
			if branch.State != "eol" {
				version.Support = "stable"
			}
			if end, _, ok := strings.Cut(branch.End, "T"); ok {
				version.SupportEndsAt = &end
			}
		}
	}
	return nil
}
