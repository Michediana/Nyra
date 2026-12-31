package stack

import (
	"crypto/rand"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"runtime"
	"strings"
	"time"
)

// Le chiavi di MongoDB, una per generazione, da https://pgp.mongodb.com:
//
//	6  39BD 841E 4BE5 FB19 5A65  400E 6A26 B1AE 64C3 C388  server-6.0.asc
//	7  E588 3020 1F7D D82C D808  AA84 160D 26BB 1785 BA38  server-7.0.asc
//	8  4B07 52C1 BCA2 38C0 B4EE  14DC 41DE 058A 4E7D CA05  server-8.0.asc
//	9  B3B4 2B6C 39E5 CDDE C0A2  7E3C F366 D55B 602E 502D  server-9.asc
var (
	//go:embed keys/mongodb-6.asc
	mongodbKey6 []byte
	//go:embed keys/mongodb-7.asc
	mongodbKey7 []byte
	//go:embed keys/mongodb-8.asc
	mongodbKey8 []byte
	//go:embed keys/mongodb-9.asc
	mongodbKey9 []byte

	// una generazione che non è qui non viene proposta: va aggiunta la chiave
	mongodbKeys = map[string][]byte{"6": mongodbKey6, "7": mongodbKey7, "8": mongodbKey8, "9": mongodbKey9}
)

const (
	mongodbRepository = "https://repo.mongodb.org/"
	// l'elenco delle cartelle, da cui la pagina del repository ricava le serie
	mongodbFolders = "https://s3.amazonaws.com/repo.mongodb.org?delimiter=/&prefix="
	mongodbPolicy  = "https://www.mongodb.com/legal/support-policy/lifecycles"

	mongodbPassword = "admin-password"
)

var mongodb = &recipe{
	ID: "mongodb", Name: "MongoDB", Category: "database",
	Description: "Database a documenti, dai pacchetti ufficiali di mongodb.org. " +
		"Ogni versione ha un utente admin con una sua password.",
	port:     27017,
	packages: always(`^(mongodb-org-server|mongodb-mongosh|mongodb-database-tools)$`),
	binaries: []string{"usr/bin/mongod", "usr/bin/mongosh", "usr/bin/mongodump", "usr/bin/mongorestore"},
	versions: mongodbVersions,
	// degli strumenti servono solo quelli per i backup: ognuno pesa decine di MB
	arrange: func(root string, _ paths) error {
		for _, name := range []string{"bsondump", "mongoexport", "mongofiles", "mongoimport", "mongostat", "mongotop"} {
			if err := os.RemoveAll(root + "/usr/bin/" + name); err != nil {
				return err
			}
		}
		return nil
	},
	secret:   mongodbPassword,
	editable: []string{"mongod.conf"},
	config: func(p paths) (map[string]string, error) {
		return map[string]string{
			mongodbPassword: rand.Text() + "\n",
			"mongod.conf": fmt.Sprintf(`# Creato da Nyra. Puoi modificarlo: gli aggiornamenti non lo sovrascrivono.
# La porta è impostata dal servizio.
storage:
  dbPath: %s
  wiredTiger:
    engineConfig:
      # Il minimo consentito. Senza questa riga la cache può arrivare a metà della
      # RAM: alzala se il database è grande.
      cacheSizeGB: 0.25
systemLog:
  destination: file
  path: %s/error.log
  logAppend: true
net:
  bindIp: 127.0.0.1
  unixDomainSocket:
    enabled: false
processManagement:
  timeZoneInfo: /usr/share/zoneinfo

# Senza autenticazione ogni sito di questo server leggerebbe i dati degli altri.
security:
  authorization: enabled
setParameter:
  enableLocalhostAuthBypass: false
`, p.data(), p.logs())}, nil
	},
	initialized: func(p paths) bool {
		_, err := os.Stat(p.data() + "/WiredTiger")
		_, interrupted := os.Stat(p.data() + "/setup.pid")
		return err == nil && interrupted != nil
	},
	// L'utente admin si può creare solo con l'autenticazione spenta: intanto
	// MongoDB risponde soltanto su un socket nella cartella dei dati, che è chiusa
	// agli altri utenti.
	initialize: func(p paths) command {
		return command{"runuser", "-u", p.user(), "--", "env", "HOME=" + p.data(), "sh", "-ec", `
"$0/mongod" --dbpath "$1" --bind_ip "$1/setup.sock" --nounixsocket --logpath "$2/error.log" --logappend \
	--wiredTigerCacheSizeGB 0.25 --pidfilepath "$1/setup.pid" --fork
pid=$(cat "$1/setup.pid")
stop() { kill "$pid"; while kill -0 "$pid" 2>/dev/null; do sleep 0.1; done; }
trap stop EXIT
PASSWORD_FILE="$3" "$0/mongosh" --quiet "mongodb://$(echo "$1/setup.sock" | sed 's|/|%2F|g')/admin" --eval '
	const pwd = require("fs").readFileSync(process.env.PASSWORD_FILE, "utf8").trim();
	db.createUser({ user: "admin", pwd, roles: ["root"] }).ok'
trap - EXIT
stop
rm -rf "$1/setup.pid" "$1/.mongodb"`,
			p.current() + "/usr/bin", p.data(), p.logs(), p.config(mongodbPassword)}
	},
	// con --fork il comando termina quando il server è pronto a rispondere
	unit: func(p paths) string {
		return fmt.Sprintf(`# Creato da Nyra: viene riscritto a ogni installazione.
[Unit]
Description=MongoDB %[1]s (Nyra)
After=network.target

[Service]
Type=forking
PIDFile=%[6]s/mongod.pid
User=%[2]s
Group=%[2]s
# richiesto dalla gestione della memoria di MongoDB 8 e successive
Environment=GLIBC_TUNABLES=glibc.pthread.rseq=0
ExecStart=%[3]s/usr/bin/mongod --config %[4]s --port %[5]d --fork --pidfilepath %[6]s/mongod.pid
RuntimeDirectory=%[7]s
RuntimeDirectoryMode=0755
Restart=on-failure
RestartSec=5
TimeoutStartSec=900
TimeoutStopSec=900
LimitNOFILE=64000
LimitNPROC=64000
LimitMEMLOCK=infinity
TasksMax=infinity
CapabilityBoundingSet=
NoNewPrivileges=true
PrivateTmp=true
PrivateDevices=true
ProtectHome=true
ProtectSystem=strict
ReadWritePaths=%[8]s %[9]s

[Install]
WantedBy=multi-user.target
`, p.series, p.user(), p.current(), p.config("mongod.conf"), p.port, p.runtime(), p.runtimeName(), p.data(), p.logs())
	},
}

// MongoPasswordFile contiene la password dell'utente admin.
func (i Instance) MongoPasswordFile() string { return i.Config(mongodbPassword) }

// MongoLogin è l'inizio di uno script di mongosh che entra come admin. La
// password la legge mongosh: tra gli argomenti la vedrebbero tutti.
func (i Instance) MongoLogin() (string, error) {
	file, err := json.Marshal(i.MongoPasswordFile())
	return fmt.Sprintf(`db = connect("mongodb://127.0.0.1:%d/admin", "admin", require("fs").readFileSync(%s, "utf8").trim()); `, i.Port, file), err
}

var (
	mongodbFolder  = regexp.MustCompile(`/mongodb-org/(\d+)(\.\d+)/</Prefix>`)
	mongodbVersion = regexp.MustCompile(`^\d+\.\d+\.\d+$`)
	// le tabelle della pagina: "column1":"MongoDB 8.0","column2":"October
	// 2024","column3":"October 31, 2029", con le virgolette precedute da \
	mongodbSupport = regexp.MustCompile(`MongoDB (\d+\.\d+)\W+column2\W+[A-Z][a-z]+ \d{4}\W+column3\W+([A-Z][a-z]+ \d{1,2}, \d{4})`)
)

// mongodbCPU: senza queste istruzioni MongoDB si chiude appena parte.
var mongodbCPU = map[string]struct {
	flag    *regexp.Regexp
	message string
}{
	"amd64": {regexp.MustCompile(`(?m)^flags\s*:.*\bavx\b`), "le istruzioni AVX"},
	"arm64": {regexp.MustCompile(`(?m)^Features\s*:.*\batomics\b`), "l'architettura ARMv8.2-A"},
}

func mongodbVersions(distro, codename string) ([]Version, error) {
	if needed, ok := mongodbCPU[runtime.GOARCH]; ok {
		if info, err := os.ReadFile("/proc/cpuinfo"); err == nil && !needed.flag.Match(info) {
			return nil, errors.New("la CPU di questo server non ha " + needed.message + ", richieste da MongoDB")
		}
	}
	folder := "apt/" + distro + "/dists/" + codename + "/mongodb-org/"
	if distro == "rhel" {
		folder = "yum/redhat/" + codename + "/mongodb-org/"
	}
	folders, err := fetch(mongodbFolders + folder)
	if err != nil {
		return nil, err
	}
	series := mongodbFolder.FindAllStringSubmatch(string(folders), -1)
	if series == nil {
		return []Version{}, nil
	}
	policy, err := fetch(mongodbPolicy)
	if err != nil {
		return nil, err
	}
	// Atlas aggiorna da sé prima della scadenza: di ogni serie vale la data più lontana
	ends := map[string]string{}
	for _, match := range mongodbSupport.FindAllStringSubmatch(string(policy), -1) {
		if end, err := time.Parse("January 2, 2006", match[2]); err == nil {
			ends[match[1]] = max(ends[match[1]], end.Format(time.DateOnly))
		}
	}
	if len(ends) == 0 {
		return nil, errors.New("date di fine supporto non riconosciute: " + mongodbPolicy)
	}
	component := "main"
	if distro == "ubuntu" {
		component = "multiverse"
	}
	out := []Version{}
	for _, match := range series {
		key, known := mongodbKeys[match[1]]
		if !known {
			continue
		}
		id := match[1] + match[2]
		from := source{url: mongodbRepository + "apt/" + distro, suite: codename + "/mongodb-org/" + id, component: component, key: key}
		if distro == "rhel" {
			from = source{url: mongodbRepository + folder + id + "/" + rpmArch(), key: key, rpm: true}
		}
		list, err := index(from, from.suite)
		if err != nil {
			return nil, err
		}
		info := Version{Series: id, Support: "stable"}
		if end := ends[id]; end != "" {
			info.SupportEndsAt = &end
			if end < time.Now().Format(time.DateOnly) {
				info.Support = "eol"
			}
		}
		for _, item := range list {
			version, _, _ := strings.Cut(item.version, "-")                     // il numero dopo il trattino c'è solo negli rpm
			if from.rpm && !strings.HasSuffix(item.version, "-1.el"+codename) { // le versioni di prova hanno "-0.1.rc0"
				continue
			}
			if item.name == "mongodb-org-server" && mongodbVersion.MatchString(version) && strings.HasPrefix(version, id+".") {
				info.Version, info.source = version, from
				info.source.pin = item.version
				out = append(out, info)
			}
		}
	}
	return out, nil
}
