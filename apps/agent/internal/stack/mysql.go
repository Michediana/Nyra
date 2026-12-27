package stack

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"sync"
)

// MySQL Release Engineering, BCA4 3417 C3B4 85DD 128E C6D4 B7B3 B788 A8D3 785C,
// da https://repo.mysql.com/RPM-GPG-KEY-mysql-2025. Firma le versioni pubblicate
// da dicembre 2023; quelle prima hanno chiavi scadute e non vengono proposte.
//
//go:embed keys/mysql.asc
var mysqlKey []byte

var mysqlKeyID = []byte{0xB7, 0xB3, 0xB7, 0x88, 0xA8, 0xD3, 0x78, 0x5C}

// Il repository apt ha solo l'ultima versione di ogni serie. Le altre sono
// nell'archivio, come pacchetti singoli con la firma accanto.
const (
	mysqlRepository = "https://repo.mysql.com/apt/"
	mysqlFiles      = "https://cdn.mysql.com/"
	mysqlArchive    = "https://downloads.mysql.com/archives/community/"
	mysqlOldest     = "8.0"
)

var mysql = &recipe{
	ID: "mysql", Name: "MySQL", Category: "database",
	Description: "Database relazionale di Oracle, dai pacchetti ufficiali di mysql.com.",
	port:        3306,
	binaries:    []string{"usr/sbin/mysqld", "usr/bin/mysql"},
	versions:    mysqlVersions,
	editable:    []string{"my.cnf"},
	config: func(p paths) (map[string]string, error) {
		base := p.current() + "/usr"
		return map[string]string{"my.cnf": fmt.Sprintf(`# Creato da Nyra. Puoi modificarlo: gli aggiornamenti non lo sovrascrivono.
# La porta è impostata dal servizio.
[client]
socket = %[1]s

[mysqld]
basedir = %[2]s
plugin-dir = %[2]s/lib/mysql/plugin
lc-messages-dir = %[2]s/share/mysql-%[3]s
datadir = %[4]s
socket = %[1]s
log-error = %[5]s/error.log
bind-address = 127.0.0.1
mysqlx = OFF
secure-file-priv = NULL

# Statistiche interne per la diagnostica: accese occupano circa 250 MB in più.
performance-schema = OFF
# Registro delle modifiche per repliche e ripristini: acceso occupa disco per 30
# giorni. Per attivarlo togli questa riga.
skip-log-bin
`, p.socket(), base, p.series, p.data(), p.logs())}, nil
	},
	initialized: func(p paths) bool {
		_, err := os.Stat(p.data() + "/mysql")
		return err == nil
	},
	// root entra solo dal socket e solo come root di sistema: nessuna password.
	// Se il comando SQL non riesce, MySQL annulla l'inizializzazione
	initialize: func(p paths) command {
		return command{"runuser", "-u", p.user(), "--", "sh", "-c",
			`echo "INSTALL PLUGIN auth_socket SONAME 'auth_socket.so'; ALTER USER root@localhost IDENTIFIED WITH auth_socket;" |` +
				` exec "$0" --defaults-file="$1" --initialize-insecure --init-file=/dev/stdin`,
			p.current() + "/usr/sbin/mysqld", p.config("my.cnf")}
	},
	// i dati li aggiorna mysqld da sé, al primo avvio della versione nuova
	unit: func(p paths) string { return sqlUnit(p, "MySQL", "mysqld") },
}

var (
	// "mysql-8.4-lts", "mysql-innovation", "mysql-8.0": le LTS e la serie corrente
	// sono dichiarate nel nome, ciò che resta non è più supportato
	mysqlComponent = regexp.MustCompile(`^mysql-(?:\d+\.\d+|innovation)(-lts)?$`)
	// le versioni di prova hanno un'etichetta diversa dal valore: "8.0.4 rc"
	mysqlArchived = regexp.MustCompile(`<option value="(\d+(?:\.\d+){2,3})"[^>]*>([^<]*)</option>`)
)

func mysqlVersions(distro, codename string) ([]Version, error) {
	repository := mysqlRepository + distro
	release, err := fetch(repository + "/dists/" + codename + "/Release")
	if errors.Is(err, errNotFound) {
		return []Version{}, nil
	}
	if err != nil {
		return nil, err
	}
	support, versions, revision := map[string]string{}, map[string]bool{}, ""
	for _, component := range strings.Fields(string(release)) {
		match := mysqlComponent.FindStringSubmatch(component)
		if match == nil {
			continue
		}
		list, err := index(source{url: repository, component: component}, codename)
		if err != nil {
			return nil, err
		}
		for _, item := range list {
			// "8.4.13.1-1ubuntu24.04"
			version, suffix, ok := strings.Cut(item.version, "-")
			if item.name != "mysql-community-server-core" || !ok {
				continue
			}
			versions[version], revision = true, suffix
			switch {
			case match[1] != "":
				support[seriesOf(version)] = "lts"
			case component == "mysql-innovation":
				support[seriesOf(version)] = "rolling"
			}
		}
	}
	if revision == "" { // per esempio su ARM, per cui non ci sono pacchetti
		return []Version{}, nil
	}
	page, err := fetch(mysqlArchive)
	if err != nil {
		return nil, err
	}
	archived := mysqlArchived.FindAllStringSubmatch(string(page), -1)
	if archived == nil {
		return nil, errors.New("elenco delle versioni non riconosciuto: " + mysqlArchive)
	}
	for _, match := range archived {
		if match[1] == match[2] && compare(match[1], mysqlOldest) >= 0 {
			versions[match[1]] = true
		}
	}

	var (
		mu      sync.Mutex
		found   = []Version{}
		failure error
		group   sync.WaitGroup
	)
	for version := range versions {
		group.Go(func() {
			from, err := mysqlSource(version, revision)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				failure = err
			} else if from != nil {
				item := Version{Version: version, Series: seriesOf(version), Support: "eol", source: *from}
				if known := support[item.Series]; known != "" {
					item.Support = known
				}
				found = append(found, item)
			}
		})
	}
	group.Wait()
	if failure != nil {
		return nil, failure
	}
	return found, nil
}

// mysqlSource cerca i pacchetti di una versione: le più recenti possono non
// essere ancora nell'archivio. nil se per questo sistema non ci sono.
func mysqlSource(version, revision string) (*source, error) {
	for _, folder := range []string{"archives/mysql-", "Downloads/MySQL-"} {
		from := source{key: mysqlKey}
		for _, name := range []string{"server-core", "client-core"} {
			from.files = append(from.files, fmt.Sprintf("%s%s%s/mysql-community-%s_%s-%s_amd64.deb",
				mysqlFiles, folder, seriesOf(version), name, version, revision))
		}
		signature, err := fetch(from.files[0] + ".asc")
		if errors.Is(err, errNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		// qui si sceglie solo cosa proporre: la firma si verifica installando
		if content, err := dearmor(signature); err != nil || !bytes.Contains(content, mysqlKeyID) {
			return nil, err
		}
		return &from, nil
	}
	return nil, nil
}
