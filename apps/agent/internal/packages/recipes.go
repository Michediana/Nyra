package packages

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"nyra/agent/internal/jobs"
)

// distro identifica la distribuzione, da /etc/os-release.
type distro struct {
	id       string // "ubuntu", "debian", …
	codename string // "noble", "bookworm", …
	version  string // "24.04", "9.9"
}

func readDistro() distro {
	content, _ := os.ReadFile("/etc/os-release")
	fields := map[string]string{}
	for _, line := range strings.Split(string(content), "\n") {
		key, value, _ := strings.Cut(line, "=")
		fields[key] = strings.Trim(value, `"'`)
	}
	return distro{fields["ID"], fields["VERSION_CODENAME"], fields["VERSION_ID"]}
}

// repositoryName è il nome della distribuzione negli indirizzi dei repository;
// le derivate vengono trattate come Debian.
func (d distro) repositoryName() string {
	if d.id == "ubuntu" {
		return "ubuntu"
	}
	return "debian"
}

// Distro restituisce distribuzione e versione come compaiono nei repository
// (es. "ubuntu", "noble", oppure "rhel", "9").
func Distro() (name, codename string) {
	d := readDistro()
	if d.rhel() {
		return "rhel", d.release()
	}
	return d.repositoryName(), d.codenameOrDefault()
}

func (d distro) codenameOrDefault() string {
	switch {
	case d.codename != "":
		return d.codename
	case d.id == "ubuntu":
		return "noble"
	}
	return "bookworm"
}

type aptRecipe struct {
	packages      []string
	statusPackage string
	// series distingue le voci che condividono lo stesso pacchetto (es.
	// mariadb-server 10.11 e 11.4)
	series string
	// installVersion vincola la serie all'installazione anche se un altro
	// repository offre lo stesso pacchetto; comprende l'eventuale epoch
	installVersion string
	// repository prepara il repository aggiuntivo; nil se basta quello della
	// distribuzione. dir è una cartella temporanea privata.
	repository func(d distro, dir string) []jobs.Step
	// sourcesList è il file scritto da repository, da ripristinare se fallisce
	sourcesList string
	// notFor elenca le versioni della distribuzione per cui il repository non
	// pubblica pacchetti
	notFor []string
}

func (r aptRecipe) hasRepository(d distro) bool {
	return r.repository != nil && !slices.Contains(r.notFor, d.codename)
}

var aptRecipes = map[string]aptRecipe{
	"nginx":         {packages: []string{"nginx"}, statusPackage: "nginx"},
	"apache":        {packages: []string{"apache2"}, statusPackage: "apache2"},
	"openlitespeed": {packages: []string{"openlitespeed"}, statusPackage: "openlitespeed", repository: litespeedRepository},
	"php8.1":        phpRecipe("8.1"),
	"php8.2":        phpRecipe("8.2"),
	"php8.3":        phpRecipe("8.3"),
	"php8.4":        phpRecipe("8.4"),
	"mysql8.0":      mysqlRecipe("8.0", "mysql-8.0"),
	"mysql8.4":      mysqlRecipe("8.4", "mysql-8.4-lts"),
	"mariadb10.11":  mariadbRecipe("10.11"),
	"mariadb11.4":   mariadbRecipe("11.4"),
	"mariadb11.8":   mariadbRecipe("11.8"),
	"redis":         {packages: []string{"redis-server"}, statusPackage: "redis-server"},
	"mongodb7.0":    mongodbRecipe("7.0", "noble"),
	"mongodb8.0":    mongodbRecipe("8.0"),
}

func command(label, binary string, args ...string) jobs.Step {
	return jobs.Step{Label: label, Binary: binary, Args: args}
}

func download(label, url, target string) jobs.Step {
	return command(label, "curl", "-fsSLo", target, url)
}

const sourcesDir = "/etc/apt/sources.list.d/"

// sourcesList scrive un file in sourcesDir. Ce n'è uno per
// famiglia: scegliere un'altra versione lo sovrascrive.
func sourcesList(name, line string) jobs.Step {
	path := sourcesDir + name
	return jobs.Step{Label: "configuro " + path, Run: func(logLine func(string)) error {
		logLine(line)
		return os.WriteFile(path, []byte(line+"\n"), 0o644)
	}}
}

// signedRepository scarica la chiave, la installa e configura il repository.
func signedRepository(name, dir, keyURL, keyring, list, line string) []jobs.Step {
	key := filepath.Join(dir, "key.asc")
	return []jobs.Step{
		aptGet("install", "-y", "curl", "ca-certificates", "gnupg"),
		download("scarico la chiave del repository "+name, keyURL, key),
		command("installo il keyring "+name, "gpg", "--dearmor", "--yes", "-o", keyring, key),
		sourcesList(list, fmt.Sprintf("deb [signed-by=%s] %s", keyring, line)),
	}
}

// Le versioni PHP arrivano dal PPA di Ondřej Surý su Ubuntu e da
// packages.sury.org su Debian (stesso manutentore).
func phpRecipe(version string) aptRecipe {
	return aptRecipe{
		packages:      []string{"php" + version + "-fpm", "php" + version + "-cli"},
		statusPackage: "php" + version + "-fpm",
		sourcesList:   "nyra-php-sury.list",
		repository: func(d distro, dir string) []jobs.Step {
			if d.id == "ubuntu" {
				return []jobs.Step{
					aptGet("install", "-y", "software-properties-common"),
					command("aggiungo il PPA ondrej/php", "add-apt-repository", "-y", "ppa:ondrej/php"),
				}
			}
			keyring := filepath.Join(dir, "keyring.deb")
			return []jobs.Step{
				aptGet("install", "-y", "curl", "ca-certificates"),
				download("scarico il keyring di packages.sury.org", "https://packages.sury.org/debsuryorg-archive-keyring.deb", keyring),
				command("installo il keyring", "dpkg", "-i", keyring),
				sourcesList("nyra-php-sury.list", "deb [signed-by=/usr/share/keyrings/debsuryorg-archive-keyring.gpg] "+
					"https://packages.sury.org/php/ "+d.codenameOrDefault()+" main"),
			}
		},
	}
}

// OpenLiteSpeed si installa con lo script ufficiale del repository.
func litespeedRepository(_ distro, dir string) []jobs.Step {
	script := filepath.Join(dir, "repository.sh")
	return []jobs.Step{
		aptGet("install", "-y", "curl", "ca-certificates"),
		download("scarico lo script del repository LiteSpeed", "https://repo.litespeed.sh", script),
		command("registro il repository LiteSpeed", "bash", script),
	}
}

func mongodbRecipe(version string, notFor ...string) aptRecipe {
	return aptRecipe{
		packages: []string{"mongodb-org"}, statusPackage: "mongodb-org-server",
		sourcesList: "nyra-mongodb-org.list", notFor: notFor,
		series: version, installVersion: version + ".*",
		repository: func(d distro, dir string) []jobs.Step {
			component := "main"
			if d.id == "ubuntu" {
				component = "multiverse"
			}
			return signedRepository("MongoDB", dir,
				"https://pgp.mongodb.com/server-"+version+".asc",
				"/usr/share/keyrings/mongodb-server-"+version+".gpg", "nyra-mongodb-org.list",
				fmt.Sprintf("https://repo.mongodb.org/apt/%s %s/mongodb-org/%s %s",
					d.repositoryName(), d.codenameOrDefault(), version, component))
		},
	}
}

func mariadbRecipe(version string) aptRecipe {
	return aptRecipe{
		packages: []string{"mariadb-server"}, statusPackage: "mariadb-server", sourcesList: "nyra-mariadb.list",
		series: version, installVersion: "1:" + version + ".*",
		repository: func(d distro, dir string) []jobs.Step {
			return signedRepository("MariaDB", dir,
				"https://mariadb.org/mariadb_release_signing_key.pgp",
				"/usr/share/keyrings/nyra-mariadb.gpg", "nyra-mariadb.list",
				fmt.Sprintf("https://deb.mariadb.org/%s/%s %s main", version, d.repositoryName(), d.codenameOrDefault()))
		},
	}
}

func mysqlRecipe(version, channel string) aptRecipe {
	return aptRecipe{
		packages: []string{"mysql-server"}, statusPackage: "mysql-server", sourcesList: "nyra-mysql.list",
		series: version, installVersion: version + ".*",
		repository: func(d distro, dir string) []jobs.Step {
			// Oracle pubblica la chiave con l'anno nel nome: se apt segnala
			// EXPKEYSIG va aggiornato qui
			return signedRepository("MySQL", dir,
				"https://repo.mysql.com/RPM-GPG-KEY-mysql-2025",
				"/usr/share/keyrings/nyra-mysql.gpg", "nyra-mysql.list",
				fmt.Sprintf("https://repo.mysql.com/apt/%s/ %s %s", d.repositoryName(), d.codenameOrDefault(), channel))
		},
	}
}
