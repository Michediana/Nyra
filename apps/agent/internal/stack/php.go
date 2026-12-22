package stack

import (
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"nyra/agent/internal/system"
)

// Pacchetti di Ondřej Surý, che mantiene PHP e Apache in Debian: li pubblica
// per Debian su packages.sury.org e per Ubuntu su Launchpad. Chiavi:
// 15058500A0235D97F5D10063B188E2B695BD4743, da https://packages.sury.org/php/apt.gpg
// B8DC7E53946656EFBCE4C1DD71DAEAAB4AD4CAB6, dalla pagina della PPA ondrej/php
var (
	//go:embed keys/sury-debian.asc
	suryDebianKey []byte
	//go:embed keys/sury-ubuntu.asc
	suryUbuntuKey []byte
)

func sury(project, distro string) source {
	if distro == "ubuntu" {
		return source{url: "https://ppa.launchpadcontent.net/ondrej/" + project + "/ubuntu", component: "main", key: suryUbuntuKey}
	}
	return source{url: "https://packages.sury.org/" + project, component: "main", key: suryDebianKey}
}

const phpPackages = "common|cli|fpm|opcache|readline|json|mysql|pgsql|sqlite3|curl|gd|intl|mbstring|xml|zip|" +
	"bcmath|soap|bz2|gmp|ldap|redis|igbinary|apcu"

var php = &recipe{
	ID: "php", Name: "PHP", Category: "php",
	Description: "PHP-FPM con le estensioni più usate, dai pacchetti di Ondřej Surý, manutentore Debian di PHP.",
	account:     WebUser,
	packages: func(series string) *regexp.Regexp {
		return regexp.MustCompile("^php" + regexp.QuoteMeta(series) + "-(" + phpPackages + ")$")
	},
	system:   []string{"tzdata"}, // questi pacchetti leggono i fusi orari di sistema
	binaries: []string{"usr/sbin/php-fpm*", "usr/bin/php*", "usr/lib/php/20*/*.so"},
	versions: phpVersions,
	arrange:  phpExtensions,
	config: func(p paths) (map[string]string, error) {
		base, err := os.ReadFile(p.current() + "/usr/lib/php/" + p.series + "/php.ini-production")
		if err != nil {
			return nil, err
		}
		return map[string]string{
			"php.ini": string(base) + fmt.Sprintf(`
; --- Aggiunto da Nyra. Puoi modificare questo file: gli aggiornamenti non lo
; sovrascrivono. Valgono le righe più in basso.
upload_max_filesize = 128M
post_max_size = 128M
error_log = %s/php.log
session.save_path = %s/sessions
session.gc_probability = 1
`, p.logs(), p.data()),
			"php-fpm.conf": fmt.Sprintf(`; Creato da Nyra. Puoi modificarlo: gli aggiornamenti non lo sovrascrivono.
[global]
error_log = %s/error.log

[www]
listen = %s
listen.mode = 0660
; i processi nascono quando servono: a riposo non occupano memoria
pm = ondemand
pm.max_children = 20
pm.process_idle_timeout = 30s
pm.max_requests = 500
`, p.logs(), p.socket()),
		}, nil
	},
	prepare: func(p paths) error {
		if err := os.MkdirAll(system.WWWRoot(), 0o755); err != nil {
			return err
		}
		sessions := p.data() + "/sessions"
		if err := os.Mkdir(sessions, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
		return own(sessions, p.user())
	},
	unit: func(p paths) string {
		return webUnit(p, "PHP "+p.series, "notify", command{p.current() + "/usr/sbin/php-fpm" + p.series, "--nodaemonize",
			"-c", p.config("php.ini"), "--fpm-config", p.config("php-fpm.conf")},
			p.logs()+" "+p.data()+" "+system.WWWRoot(),
			fmt.Sprintf("User=%[1]s\nGroup=%[1]s\nEnvironment=PHP_INI_SCAN_DIR=%[2]s\nExecReload=/bin/sh -c 'kill -USR2 $MAINPID'\n",
				p.user(), p.current()+"/"+phpConfD))
	},
}

const phpConfD = "nyra/conf.d"

var phpPriority = regexp.MustCompile(`(?m)^; priority=(\d+)`)

// phpExtensions fa ciò che nel sistema fa phpenmod: attiva ogni estensione
// estratta, nell'ordine indicato dal suo pacchetto.
func phpExtensions(root string, p paths) error {
	folders, err := filepath.Glob(root + "/usr/lib/php/20*")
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
	first := "extension_dir = " + p.current() + "/usr/lib/php/" + filepath.Base(folders[0]) + "\n"
	if err := os.WriteFile(dir+"/00-nyra.ini", []byte(first), 0o644); err != nil {
		return err
	}
	files, err := filepath.Glob(root + "/usr/share/php" + p.series + "-*/*/*.ini")
	if err != nil {
		return err
	}
	// le estensioni mantenute a parte (redis, apcu) hanno il file già qui
	others, err := filepath.Glob(root + "/etc/php/" + p.series + "/mods-available/*.ini")
	if err != nil {
		return err
	}
	for _, file := range append(files, others...) {
		content, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		priority := "20"
		if match := phpPriority.FindSubmatch(content); match != nil {
			priority = string(match[1])
		}
		if err := os.WriteFile(dir+"/"+priority+"-"+filepath.Base(file), content, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// phpVersions: di ogni serie il repository pubblica solo l'ultima versione.
func phpVersions(distro, codename string) ([]Version, error) {
	from := sury("php", distro)
	list, err := index(from, codename)
	if err != nil {
		return nil, err
	}
	var branches []struct {
		Branch string `json:"branch"`
		State  string `json:"state"`
		End    string `json:"security_support_end"`
	}
	if err := fetchJSON("https://www.php.net/releases/branches.php", &branches); err != nil {
		return nil, err
	}
	out := []Version{}
	for _, item := range list {
		series, ok := strings.CutSuffix(strings.TrimPrefix(item.name, "php"), "-fpm")
		if !ok || !strings.Contains(series, ".") {
			continue
		}
		for _, version := range releases([]published{item}, from, item.name) {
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
			out = append(out, version)
		}
	}
	return out, nil
}
