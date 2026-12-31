package stack

import (
	"debug/elf"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// frankenphp è un server (Caddy) con PHP al suo interno. Come LSPHP non è un
// servizio: ogni sito ne avvia uno suo, con il suo utente (vedi il modulo sites).
//
// I pacchetti sono quelli indicati da frankenphp.dev, con un repository e una
// chiave per ogni serie di PHP: una serie nuova va aggiunta qui. Le impronte:
//
//	8.2  CF75EC9DB7B85EB0AA081172B5E74ECF3C9BECDC
//	8.3  1C26297F923249FF55BB232AB69B33CCB6897927
//	8.4  84C55642FCEBE5C81B8ECAF984A79E3970A7B254
//	8.5  71531E1582BE72B3E0479B8BC290E47D98B7D254
//	8.6  19105CAA63F2500814F10B802128416443ADBECC
//
//go:embed keys/frankenphp-*.asc
var frankenphpKeys embed.FS

var frankenphpSeries = []string{"8.2", "8.3", "8.4", "8.5", "8.6"}

// Tutti i programmi cercano le librerie qui.
const frankenphpLibraries = "/usr/lib/php-zts/lib"

var frankenphp = &recipe{
	ID: "frankenphp", Name: "FrankenPHP", Category: "php",
	Description: "Server con PHP al suo interno, che può tenere in memoria le app Laravel e Symfony (modalità worker). " +
		"Nyra lo scarica da sé quando un sito ne ha bisogno.",
	packages: always("^(frankenphp|php-zts-(cli|embed|bcmath|bz2|curl|fileinfo|gd|gmp|igbinary|intl|ldap|mysqli|" +
		"pdo-mysql|pdo-pgsql|pdo-sqlite|pgsql|redis|soap|sqlite3|xsl|zip))$"),
	extensions:  func(string) string { return "php-zts-" },
	follow:      regexp.MustCompile("^php-zts-"),
	skip:        regexp.MustCompile("^libphp-zts-"), // è tra i pacchetti estratti
	system:      []string{"ca-certificates"},
	rotatesLogs: true, // i siti scrivono nel journal
	binaries: []string{"usr/bin/frankenphp", "usr/bin/php-zts", "usr/lib/php-zts/lib/libphp-zts-*.so",
		"usr/lib/php-zts/modules/*.so"},
	versions: frankenphpVersions,
	arrange: func(root string, p paths) error {
		if err := relocate(root); err != nil {
			return err
		}
		if err := gatherSettings(root+"/etc/php-zts/php.ini", root+"/etc/php-zts/conf.d"); err != nil {
			return err
		}
		return enableExtensions(root, p, "/usr/lib/php-zts/modules", "/etc/php-zts/conf.d/*.ini")
	},
	editable: []string{"php.ini"},
	config: func(p paths) (map[string]string, error) {
		base, err := os.ReadFile(p.current() + "/etc/php-zts/php.ini")
		if err != nil {
			return nil, err
		}
		return map[string]string{"php.ini": string(base) + phpIniDefaults}, nil
	},
	test: func(p paths) command { return checkINI(p, p.config("php.ini")) },
}

var settingLost = regexp.MustCompile(`^(session\.save_path|opcache\.blacklist_filename)\s*=`)

var phpExtensionLine = regexp.MustCompile(`^(zend_)?extension\s*=`)

// gatherSettings sposta nel php.ini le impostazioni che i pacchetti tengono nei
// file delle estensioni: letti per ultimi, prevarrebbero sulle scelte dell'utente e
// dei siti. Si perdono quelle che indicano file che non esistono.
func gatherSettings(ini, dir string) error {
	files, err := filepath.Glob(dir + "/*.ini")
	if err != nil {
		return err
	}
	settings, err := os.ReadFile(ini)
	if err != nil {
		return err
	}
	for _, file := range files {
		content, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		var kept, moved strings.Builder
		for _, line := range strings.Split(string(content), "\n") {
			line = strings.TrimSpace(line)
			switch {
			case strings.HasPrefix(line, "; priority=") || phpExtensionLine.MatchString(line):
				kept.WriteString(line + "\n")
			case line != "" && line[0] != ';' && line[0] != '[' && !settingLost.MatchString(line):
				moved.WriteString(line + "\n")
			}
		}
		if moved.Len() > 0 {
			name := strings.TrimSuffix(filepath.Base(file), ".ini")
			settings = append(settings, "\n["+name+"]\n"+moved.String()...)
		}
		if err := os.WriteFile(file, []byte(kept.String()), 0o644); err != nil {
			return err
		}
	}
	return os.WriteFile(ini, settings, 0o644)
}

// relocate rende relativo il percorso delle librerie scritto nei programmi, che
// altrimenti funzionerebbero solo installati in /usr. Con una variabile come
// LD_LIBRARY_PATH le userebbero anche i programmi di sistema avviati da PHP.
func relocate(root string) error {
	// il percorso nuovo non può essere più lungo di quello che sostituisce
	if err := os.Symlink("lib/php-zts/lib", root+"/usr/php"); err != nil {
		return err
	}
	return filepath.WalkDir(root+"/usr", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return err
		}
		runpath, err := relativeRunpath(strings.TrimPrefix(path, root))
		if err != nil {
			return err
		}
		if err := setRunpath(path, frankenphpLibraries, runpath); err != nil {
			return fmt.Errorf("%s: %w", entry.Name(), err)
		}
		return nil
	})
}

// relativeRunpath è il percorso delle librerie visto dal programma path; $ORIGIN è
// la sua cartella.
func relativeRunpath(path string) (string, error) {
	target := frankenphpLibraries
	if strings.HasPrefix(path, "/usr/bin/") {
		target = "/usr/php"
	}
	relative, err := filepath.Rel(filepath.Dir(path), target)
	return "$ORIGIN/" + filepath.ToSlash(relative), err
}

// setRunpath sostituisce il percorso delle librerie di un programma, se è old.
func setRunpath(path, old, replacement string) error {
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer file.Close()
	magic := make([]byte, len(elf.ELFMAG))
	if _, err := file.ReadAt(magic, 0); err != nil || string(magic) != elf.ELFMAG {
		return nil
	}
	binary, err := elf.NewFile(file)
	if err != nil {
		return err
	}
	offsets, err := binary.DynValue(elf.DT_RUNPATH)
	if err != nil || len(offsets) == 0 {
		return err
	}
	names := binary.Section(".dynstr")
	if names == nil {
		return errors.New("manca l'elenco dei nomi")
	}
	position, current := int64(names.Offset+offsets[0]), make([]byte, len(old)+1)
	if _, err := file.ReadAt(current, position); err != nil {
		return err
	}
	if string(current) != old+"\x00" {
		return nil
	}
	if len(replacement) > len(old) {
		return fmt.Errorf("%s è troppo lungo", replacement)
	}
	_, err = file.WriteAt(append([]byte(replacement), make([]byte, len(old)-len(replacement))...), position)
	return errors.Join(err, file.Close())
}

// frankenphpPackage: "1.14.3+php85-2" è la seconda revisione della 1.14.3.
var frankenphpPackage = regexp.MustCompile(`^(\d{1,4}\.\d{1,4}\.\d{1,4})\+php\d+-(\d+)$`)

// frankenphpVersions: di ogni serie si propone solo l'ultima versione. Il numero
// contiene sia PHP sia FrankenPHP ("8.5.14-1.14.3"), perché gli aggiornamenti di
// sicurezza arrivano da entrambi.
func frankenphpVersions(_, _ string) ([]Version, error) {
	out := []Version{}
	for _, series := range frankenphpSeries {
		code := strings.ReplaceAll(series, ".", "")
		key, err := frankenphpKeys.ReadFile("keys/frankenphp-" + code + ".asc")
		if err != nil {
			return nil, err
		}
		from := source{url: "https://pkg.henderkes.com/api/packages/" + code + "/debian",
			suite: "php-zts", component: "main", key: key}
		list, err := index(from, from.suite)
		if err != nil {
			return nil, err
		}
		if version := latestFrankenPHP(list, from); version != nil {
			version.extensions = publishedExtensions(list, "php-zts-")
			out = append(out, *version)
		}
	}
	return out, phpSupport(out)
}

// latestFrankenPHP è nil finché manca una versione definitiva di PHP o del server.
func latestFrankenPHP(list []published, from source) *Version {
	var php, server string
	revision := -1
	for _, version := range releases(list, from, "php-zts-cli") {
		if php == "" || compare(version.Version, php) > 0 {
			php = version.Version
		}
	}
	for _, item := range list {
		match := frankenphpPackage.FindStringSubmatch(item.version)
		if item.name != "frankenphp" || match == nil {
			continue
		}
		number, _ := strconv.Atoi(match[2])
		if order := compare(match[1], server); server == "" || order > 0 || order == 0 && number > revision {
			server, revision, from.pin = match[1], number, item.version
		}
	}
	if php == "" || server == "" {
		return nil
	}
	return &Version{Version: php + "-" + server, Series: seriesOf(php), Support: "stable", source: from}
}

// FrankenPHPServer è il programma che risponde ai siti.
func (i Instance) FrankenPHPServer() string { return i.Program("usr/bin/frankenphp") }
