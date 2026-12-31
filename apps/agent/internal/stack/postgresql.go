package stack

import (
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// PostgreSQL Debian Repository, B97B 0AFC AA1A 47F0 44F2 44A0 7FCC 7D46 ACCC
// 4CF8, da https://www.postgresql.org/media/keys/ACCC4CF8.asc
//
//go:embed keys/postgresql.asc
var postgresqlKey []byte

const (
	// il repository ha solo le ultime versioni di ogni serie, l'archivio tutte
	postgresqlRepository = "https://apt.postgresql.org/pub/repos/apt"
	postgresqlArchive    = "https://apt-archive.postgresql.org/pub/repos/apt"
	postgresqlSupport    = "https://www.postgresql.org/versions.json"

	// postgresqlLibraries contiene libpq: quella del sistema può essere più
	// vecchia dei programmi, che allora non partono
	postgresqlLibraries = "usr/lib/nyra"
)

var postgresql = &recipe{
	ID: "postgresql", Name: "PostgreSQL", Category: "database", major: true,
	Description: "Database relazionale avanzato, dai pacchetti ufficiali di postgresql.org.",
	port:        5432,
	packages: func(series string) *regexp.Regexp {
		return regexp.MustCompile("^(postgresql-" + series + "|postgresql-client-" + series + "|libpq5)$")
	},
	// LLVM serve solo a compilare al volo le query lunghe e occupa oltre 100 MB
	skip:      regexp.MustCompile(`^lib(pq5|llvm)`),
	system:    []string{"tzdata"},
	libraries: postgresqlLibraries,
	binaries: []string{"usr/lib/postgresql/*/bin/postgres", "usr/lib/postgresql/*/bin/initdb", "usr/lib/postgresql/*/bin/psql",
		"usr/lib/postgresql/*/bin/pg_dump", "usr/lib/postgresql/*/bin/pg_restore"},
	versions: postgresqlVersions,
	arrange:  arrangePostgresql,
	editable: []string{"postgresql.conf", "pg_hba.conf"},
	config: func(p paths) (map[string]string, error) {
		zone := "Etc/UTC"
		if target, err := os.Readlink("/etc/localtime"); err == nil {
			if _, name, ok := strings.Cut(target, "zoneinfo/"); ok && !strings.Contains(name, "'") {
				zone = name
			}
		}
		return map[string]string{
			"postgresql.conf": fmt.Sprintf(`# Creato da Nyra. Puoi modificarlo: gli aggiornamenti non lo sovrascrivono.
# La porta è impostata dal servizio.
data_directory = '%[1]s'
hba_file = '%[2]s'
ident_file = '%[3]s'
unix_socket_directories = '%[4]s'
listen_addresses = '127.0.0.1'
password_encryption = 'scram-sha-256'

# Memoria condivisa: viene occupata man mano che serve.
shared_buffers = 128MB
max_connections = 100

logging_collector = on
log_directory = '%[5]s'
log_filename = 'error.log'
log_rotation_age = 0
log_rotation_size = 0
log_line_prefix = '%%m [%%p] %%q%%u@%%d '
log_timezone = '%[6]s'

timezone = '%[6]s'
lc_messages = 'C'
`, p.data(), p.config("pg_hba.conf"), p.config("pg_ident.conf"), p.runtime(), p.logs(), zone),
			"pg_hba.conf": `# Creato da Nyra. Puoi modificarlo: gli aggiornamenti non lo sovrascrivono.
# Chi può entrare: vale la prima riga che corrisponde.

# Il pannello: solo root di sistema, dal socket. Senza questa riga Nyra non
# gestisce più i database e non ne fa i backup.
local  all  postgres                peer map=nyra

# I siti, con la loro password.
local  all  all                     scram-sha-256
host   all  all       127.0.0.1/32  scram-sha-256
host   all  all       ::1/128       scram-sha-256
`,
			"pg_ident.conf": "# Creato da Nyra: root di sistema entra come postgres.\nnyra  root  postgres\n",
		}, nil
	},
	// initdb scrive i propri file di configurazione, che qui non si usano: finché
	// ci sono l'inizializzazione non è finita
	initialized: func(p paths) bool {
		_, err := os.Stat(p.data() + "/PG_VERSION")
		_, interrupted := os.Stat(p.data() + "/postgresql.conf")
		return err == nil && interrupted != nil
	},
	// C.UTF-8 c'è ovunque e non cambia: con le altre lingue un aggiornamento del
	// sistema può cambiare l'ordine delle parole e rovinare gli indici. In un
	// PostgreSQL appena creato chiunque può entrare nei database di servizio.
	initialize: func(p paths) command {
		return command{"runuser", "-u", p.user(), "--", "env", "LD_LIBRARY_PATH=" + p.current() + "/" + postgresqlLibraries, "sh", "-ec", `
"$0/initdb" --pgdata="$1" --username=postgres --encoding=UTF8 --locale=C.UTF-8 --data-checksums \
	--auth-local=peer --auth-host=reject >/dev/null
printf 'REVOKE ALL ON DATABASE postgres FROM PUBLIC;\nREVOKE ALL ON DATABASE template1 FROM PUBLIC;\n' |
	"$0/postgres" --single -D "$1" postgres >/dev/null
rm "$1/postgresql.conf" "$1/pg_hba.conf" "$1/pg_ident.conf"`,
			p.postgresqlPrograms(), p.data()}
	},
	unit: func(p paths) string {
		return fmt.Sprintf(`# Creato da Nyra: viene riscritto a ogni installazione.
[Unit]
Description=PostgreSQL %[1]s (Nyra)
After=network.target

[Service]
Type=notify
User=%[2]s
Group=%[2]s
Environment=LD_LIBRARY_PATH=%[3]s
# -D serve ai file che la configurazione non indica, come pg_hosts.conf dalla 19
ExecStart=%[4]s/postgres -D %[8]s --config-file=%[5]s -p %[6]d
ExecReload=/bin/kill -HUP $MAINPID
KillMode=mixed
KillSignal=SIGINT
RuntimeDirectory=%[7]s
RuntimeDirectoryMode=0755
Restart=on-failure
RestartSec=5
TimeoutStartSec=900
TimeoutStopSec=900
LimitNOFILE=32768
CapabilityBoundingSet=
NoNewPrivileges=true
PrivateTmp=true
ProtectHome=true
ProtectSystem=strict
ReadWritePaths=%[8]s %[9]s

[Install]
WantedBy=multi-user.target
`, p.series, p.user(), p.current()+"/"+postgresqlLibraries, p.postgresqlPrograms(), p.config("postgresql.conf"), p.port,
			p.runtimeName(), p.data(), p.logs())
	},
}

func (p paths) postgresqlPrograms() string {
	return p.current() + "/usr/lib/postgresql/" + p.series + "/bin"
}

// arrangePostgresql mette libpq in una cartella a sé e in usr/bin i comandi che
// la usano, da lanciare senza sapere altro.
func arrangePostgresql(root string, p paths) error {
	found, err := filepath.Glob(filepath.Join(root, "usr/lib/*/libpq.so.5*"))
	if err != nil {
		return err
	}
	if len(found) == 0 {
		return fmt.Errorf("i pacchetti non contengono libpq")
	}
	libraries, bin := filepath.Join(root, postgresqlLibraries), filepath.Join(root, "usr/bin")
	for _, dir := range []string{libraries, bin} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	for _, file := range found {
		if err := os.Rename(file, filepath.Join(libraries, filepath.Base(file))); err != nil {
			return err
		}
	}
	for _, name := range []string{"psql", "pg_dump", "pg_restore"} {
		script := fmt.Sprintf("#!/bin/sh\nLD_LIBRARY_PATH=%s exec %s/%s \"$@\"\n", p.current()+"/"+postgresqlLibraries, p.postgresqlPrograms(), name)
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
			return err
		}
	}
	// senza LLVM: se il modulo manca PostgreSQL ne fa a meno, se c'è e non si
	// carica le query falliscono
	unused, err := filepath.Glob(filepath.Join(root, "usr/lib/postgresql/*/lib/llvmjit*"))
	if err != nil {
		return err
	}
	bitcode, err := filepath.Glob(filepath.Join(root, "usr/lib/postgresql/*/lib/bitcode"))
	if err != nil {
		return err
	}
	for _, path := range append(unused, bitcode...) {
		if err := os.RemoveAll(path); err != nil {
			return err
		}
	}
	return nil
}

// PostgresAccess è la stringa di connessione dal socket. Come postgres entra
// solo root, senza password.
func (i Instance) PostgresAccess(user, database string) string {
	quote := func(text string) string {
		return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(text) + "'"
	}
	return fmt.Sprintf("host=%s port=%d user=%s dbname=%s", quote(filepath.ToSlash(filepath.Dir(i.Socket()))), i.Port, quote(user), quote(database))
}

var (
	postgresqlServer = regexp.MustCompile(`^postgresql(?:-(\d+)|(\d+)-server)$`)
	// "18.7-1.pgdg24.04+5": due soli numeri. Le versioni di prova hanno "~beta1"
	postgresqlRelease = regexp.MustCompile(`^(\d{1,4}\.\d{1,4})-`)
)

func postgresqlVersions(distro, codename string) ([]Version, error) {
	var series []struct {
		Major     string `json:"major"`
		End       string `json:"eolDate"`
		Supported bool   `json:"supported"`
	}
	if err := fetchJSON(postgresqlSupport, &series); err != nil {
		return nil, err
	}
	support, majors := map[string]Version{}, []string{}
	for _, item := range series {
		info := Version{Support: "eol", SupportEndsAt: &item.End}
		if item.Supported {
			info.Support = "stable"
		}
		support[item.Major] = info
		majors = append(majors, item.Major)
	}
	found := map[string]Version{}
	sources := []source{
		{url: postgresqlRepository, suite: codename + "-pgdg", component: "main", key: postgresqlKey},
		{url: postgresqlArchive, suite: codename + "-pgdg-archive", component: "main", key: postgresqlKey},
	}
	var lists [][]published
	if distro == "rhel" {
		var err error
		if sources, lists, err = postgresqlRPM(codename, majors); err != nil {
			return nil, err
		}
	} else {
		for _, from := range sources {
			list, err := index(from, from.suite)
			if err != nil {
				return nil, err
			}
			lists = append(lists, list)
		}
	}
	for i, from := range sources {
		for _, item := range lists[i] {
			server, release := postgresqlServer.FindStringSubmatch(item.name), postgresqlRelease.FindStringSubmatch(item.version)
			if server == nil || release == nil || !strings.HasPrefix(item.version, server[1]+server[2]+".") {
				continue
			}
			major := server[1] + server[2]
			known, exists := found[release[1]]
			// dello stesso repository vale l'ultima revisione, tra i due il primo
			if exists && (known.source.url != from.url || item.version < known.source.pin) {
				continue
			}
			info, ok := support[major]
			if !ok { // appena uscita
				info.Support = "stable"
			}
			info.Version, info.Series, info.source = release[1], major, from
			info.source.pin = item.version
			found[release[1]] = info
		}
	}
	out := []Version{}
	for _, version := range found {
		out = append(out, version)
	}
	return out, nil
}
