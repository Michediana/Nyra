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
	unit: func(p paths) string {
		return fmt.Sprintf(`# Creato da Nyra: viene riscritto a ogni installazione.
[Unit]
Description=MariaDB %[1]s (Nyra)
After=network.target

[Service]
Type=notify
User=%[2]s
Group=%[2]s
ExecStart=%[3]s/usr/sbin/mariadbd --defaults-file=%[4]s --port=%[5]d
RuntimeDirectory=%[6]s
RuntimeDirectoryMode=0755
Restart=on-failure
RestartSec=5
TimeoutStartSec=900
TimeoutStopSec=900
LimitNOFILE=32768
NoNewPrivileges=true
PrivateTmp=true
ProtectHome=true
ProtectSystem=strict
ReadWritePaths=%[7]s %[8]s

[Install]
WantedBy=multi-user.target
`, p.series, p.user(), p.current(), p.config("my.cnf"), p.port, p.runtimeName(), p.data(), p.logs())
	},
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

func mariadbRepository(distro, version string) string {
	return mariadbArchive + "mariadb-" + version + "/repo/" + distro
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
					published, err := exists(mariadbRepository(distro, version) + "/dists/" + codename + "/InRelease")
					if err != nil {
						fail(err)
						return
					}
					if !published {
						return
					}
					item := info
					item.Version = version
					item.source = source{url: mariadbRepository(distro, version), component: "main", key: mariadbKey}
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
