package stack

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"nyra/agent/internal/system"
)

// lsphp è il PHP compilato da LiteSpeed, con cui OpenLiteSpeed parla tramite il
// suo protocollo (LSAPI). Non è un servizio: ogni sito ne avvia uno suo, con il
// suo utente (vedi il modulo sites).
var lsphp = &recipe{
	ID: "lsphp", Name: "LSPHP", Category: "php",
	Description: "Il PHP di LiteSpeed Technologies, usato dai siti con OpenLiteSpeed al posto di PHP-FPM. " +
		"Nyra lo scarica da sé quando un sito ne ha bisogno.",
	packages: func(series string) *regexp.Regexp {
		return regexp.MustCompile("^" + lsphpName(series) + "(-(common|opcache|mysql|pgsql|sqlite3|curl|intl|ldap|redis|igbinary))?$")
	},
	extensions:  func(series string) string { return lsphpName(series) + "-" },
	system:      []string{"tzdata"},
	rotatesLogs: true, // gli errori li scrive OpenLiteSpeed nel log del sito
	binaries: []string{litespeedHome + "/lsphp*/bin/lsphp", litespeedHome + "/lsphp*/bin/php",
		litespeedHome + "/lsphp*/lib/php/20*/*.so"},
	versions: lsphpVersions,
	arrange: func(root string, p paths) error {
		base := "/" + litespeedHome + "/" + lsphpName(p.series)
		return enableExtensions(root, p, base+"/lib/php/20*",
			base+"/share/"+lsphpName(p.series)+"-*/*/*.ini", base+"/etc/php/"+p.series+"/mods-available/*.ini")
	},
	editable: []string{"php.ini"},
	config: func(p paths) (map[string]string, error) {
		base, err := os.ReadFile(filepath.Join(lsphpBase(p), "lib/php", p.series, "php.ini-production"))
		if err != nil {
			return nil, err
		}
		return map[string]string{"php.ini": string(base) + phpIniDefaults}, nil
	},
	// PHP parte anche con un php.ini sbagliato: ignora il resto e avvisa
	test: func(p paths) command { return checkINI(p, p.config("php.ini")) },
}

func checkINI(p paths, file string) command {
	return command{"env", "PHP_INI_SCAN_DIR=" + phpScanDir(p), "/bin/sh", "-c",
		`out=$("$0" -c "$1" -v 2>&1) || { echo "$out"; exit 1; }; case $out in *"syntax error"*) echo "$out"; exit 1;; esac`,
		phpProgram(p), file}
}

// CheckINI verifica un php.ini con questo PHP.
func (i Instance) CheckINI(file string) error {
	args := checkINI(pathsOf(i), file)
	stdout, stderr, err := system.Exec(nil, args[0], args[1:]...)
	if output := strings.TrimSpace(stdout + stderr); err != nil && output != "" {
		return errors.New(output)
	}
	return err
}

// lsphpName: la serie 8.5 si chiama lsphp85.
func lsphpName(series string) string { return "lsphp" + strings.ReplaceAll(series, ".", "") }

func lsphpBase(p paths) string {
	return filepath.Join(p.current(), litespeedHome, lsphpName(p.series))
}

// PHPProgram è il PHP per la riga di comando dell'istanza, LSPHPServer quello
// che risponde a OpenLiteSpeed.
func (i Instance) PHPProgram() string { return phpProgram(pathsOf(i)) }

func phpProgram(p paths) string {
	switch p.app {
	case "lsphp":
		return lsphpBase(p) + "/bin/php"
	case "frankenphp":
		return filepath.Join(p.current(), "usr/bin/php-zts")
	}
	return filepath.Join(p.current(), "usr/bin/php"+p.series)
}

func (i Instance) LSPHPServer() string { return lsphpBase(pathsOf(i)) + "/bin/lsphp" }

var lsphpPackage = regexp.MustCompile(`^lsphp\d+$`)

// lsphpVersions: di ogni serie si propone solo l'ultima versione.
func lsphpVersions(_, codename string) ([]Version, error) {
	from := source{url: "https://rpms.litespeedtech.com/debian", component: "main", key: litespeedKey}
	list, err := index(from, codename)
	if err != nil {
		return nil, err
	}
	latest := map[string]Version{}
	for _, item := range list {
		if !lsphpPackage.MatchString(item.name) {
			continue
		}
		for _, version := range releases(list, from, item.name) {
			if known, ok := latest[version.Series]; !ok || compare(version.Version, known.Version) > 0 {
				latest[version.Series] = version
			}
		}
	}
	out := []Version{}
	for _, version := range latest {
		version.extensions = publishedExtensions(list, lsphpName(version.Series)+"-")
		out = append(out, version)
	}
	return out, phpSupport(out)
}
