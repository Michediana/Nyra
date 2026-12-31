package stack

import (
	_ "embed"
	"fmt"
	"os"
	"regexp"
	"strings"
	"sync"
)

// MariaDB Signing Key, 177F 4010 FE56 CA33 3630 0305 F165 6F24 C74C D1D8, da
// https://mariadb.org/mariadb_release_signing_key.pgp
//
//go:embed keys/mariadb.asc
var mariadbKey []byte

const (
	mariadbArchive = "https://archive.mariadb.org/"
	mariadbAPI     = "https://downloads.mariadb.org/rest-api/mariadb/"
)

var mariadb = &recipe{
	ID: "mariadb", Name: "MariaDB", Category: "database",
	Description: "Database relazionale compatibile con MySQL, dai pacchetti ufficiali di mariadb.org.",
	port:        3306,
	// fino alla 10.10 il nome dei pacchetti comprende la serie
	packages: always(`^mariadb-(server|client)(-core)?(-\d+\.\d+)?$`),
	// i moduli Perl servono solo a script che non usiamo; libmariadb porterebbe
	// con sé la configurazione di sistema in /etc/mysql
	skip:     regexp.MustCompile(`-perl$|^libmariadb`),
	binaries: []string{"usr/sbin/mariadbd", "usr/bin/mariadb", "usr/bin/mariadb-upgrade"},
	versions: mariadbVersions,
	editable: []string{"my.cnf"},
	config: func(p paths) (map[string]string, error) {
		base := p.current() + "/usr"
		return map[string]string{"my.cnf": fmt.Sprintf(`# Creato da Nyra. Puoi modificarlo: gli aggiornamenti non lo sovrascrivono.
# La porta è impostata dal servizio.
[client]
socket = %[1]s

[mariadbd]
basedir = %[2]s
plugin-dir = %[2]s/lib/mysql/plugin
datadir = %[3]s
socket = %[1]s
log-error = %[4]s/error.log
bind-address = 127.0.0.1
`, p.socket(), base, p.data(), p.logs())}, nil
	},
	initialized: func(p paths) bool {
		_, err := os.Stat(p.data() + "/mysql")
		return err == nil
	},
	// root entra solo dal socket e solo come root di sistema: nessuna password.
	// Lo script gira con l'utente dell'app: come root renderebbe setuid un file
	initialize: func(p paths) command {
		return command{"runuser", "-u", p.user(), "--", p.current() + "/usr/bin/mariadb-install-db", "--defaults-file=" + p.config("my.cnf"),
			"--basedir=" + p.current() + "/usr", "--datadir=" + p.data(), "--skip-test-db"}
	},
	unit: func(p paths) string { return sqlUnit(p, "MariaDB", "mariadbd") },
	migrate: func(p paths) command {
		return command{p.current() + "/usr/bin/mariadb-upgrade", "--defaults-file=" + p.config("my.cnf"), "--user=root"}
	},
}

var (
	mariadbFolder = regexp.MustCompile(`href="mariadb-(\d+\.\d+)\.\d+/"`)
	mariadbStable = regexp.MustCompile(`^\d+\.\d+\.\d+$`)
)

// La 10.6 è la prima serie con tutti i nomi "mariadb-*" usati qui sopra.
const mariadbOldest = "10.6"

// mariadbSource è il repository di una versione; exists va cercato per sapere se c'è.
func mariadbSource(distro, codename, version string) (from source, exists string) {
	base := mariadbArchive + "mariadb-" + version
	if distro == "rhel" {
		from = source{url: base + "/yum/rhel/" + codename + "/" + rpmArch(), key: mariadbKey, rpm: true}
		return from, from.url + "/repodata/repomd.xml"
	}
	from = source{url: base + "/repo/" + distro, component: "main", key: mariadbKey}
	return from, from.url + "/dists/" + codename + "/InRelease"
}

// mariadbVersions legge serie e versioni dall'API ufficiale, poi tiene quelle
// che nell'archivio hanno un repository per questa distribuzione.
func mariadbVersions(distro, codename string) ([]Version, error) {
	// l'API elenca solo le serie supportate: le altre si ricavano dall'archivio
	index, err := fetch(mariadbArchive)
	if err != nil {
		return nil, err
	}
	var supported struct {
		Series []struct {
			ID      string  `json:"release_id"`
			Support string  `json:"release_support_type"`
			EOL     *string `json:"release_eol_date"`
		} `json:"major_releases"`
	}
	if err := fetchJSON(mariadbAPI, &supported); err != nil {
		return nil, err
	}
	series := map[string]Version{}
	for _, match := range mariadbFolder.FindAllStringSubmatch(string(index), -1) {
		if compare(match[1], mariadbOldest) >= 0 {
			series[match[1]] = Version{Series: match[1], Support: "eol"}
		}
	}
	for _, s := range supported.Series {
		info := Version{Series: s.ID, Support: "rolling", SupportEndsAt: s.EOL}
		if s.Support == "Long Term Support" {
			info.Support = "lts"
		}
		if compare(s.ID, mariadbOldest) >= 0 {
			series[s.ID] = info
		}
	}

	var (
		mu      sync.Mutex
		found   []Version
		failure error
		group   sync.WaitGroup
	)
	fail := func(err error) {
		mu.Lock()
		defer mu.Unlock()
		if failure == nil {
			failure = err
		}
	}
	for id, info := range series {
		group.Go(func() {
			var detail struct {
				Releases map[string]struct {
					Name string `json:"release_name"`
					Date string `json:"date_of_release"`
				} `json:"releases"`
			}
			if err := fetchJSON(mariadbAPI+id+"/", &detail); err != nil {
				fail(err)
				return
			}
			for version, release := range detail.Releases {
				if !mariadbStable.MatchString(version) {
					continue
				}
				group.Go(func() {
					from, proof := mariadbSource(distro, codename, version)
					published, err := exists(proof)
					if err != nil {
						fail(err)
						return
					}
					if !published {
						return
					}
					item := info
					item.Version = version
					item.source = from
					// "MariaDB Server 11.4.1 RC": le stabili finiscono con il numero
					item.Prerelease = !strings.HasSuffix(strings.TrimSpace(release.Name), version)
					if release.Date != "" {
						item.ReleasedAt = &release.Date
					}
					mu.Lock()
					defer mu.Unlock()
					found = append(found, item)
				})
			}
		})
	}
	group.Wait()
	if failure != nil {
		return nil, failure
	}
	if found == nil {
		found = []Version{}
	}
	return found, nil
}
