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

// Chiave di LiteSpeed Technologies, 3E892522DB44E1B063D366C5011AA62DEDA1F085,
// da https://rpms.litespeedtech.com/debian/lst_repo.gpg
//
//go:embed keys/litespeed.asc
var litespeedKey []byte

const litespeedHome = "usr/local/lsws"

var openlitespeed = &recipe{
	ID: "openlitespeed", Name: "OpenLiteSpeed", Category: "webserver", Single: true,
	Description: "Dietro nginx, legge le regole di riscrittura dei file .htaccess. Dai pacchetti ufficiali di LiteSpeed Technologies.",
	account:     WebUser,
	port:        8088,
	rotatesLogs: true,
	packages:    always(`^openlitespeed$`),
	// il pacchetto chiede "libexpat", che in Debian e Ubuntu si chiama libexpat1
	skip:     regexp.MustCompile(`^libexpat$`),
	system:   []string{"libexpat1"},
	binaries: []string{litespeedHome + "/bin/openlitespeed"},
	versions: func(_, codename string) ([]Version, error) {
		from := source{url: "https://rpms.litespeedtech.com/debian", component: "main", key: litespeedKey}
		list, err := index(from, codename)
		return releases(list, from, "openlitespeed"), err
	},
	// il programma cerca tutto accanto a sé: le cartelle che cambiano
	// diventano collegamenti a quelle dell'istanza
	arrange: func(root string, p paths) error {
		base := filepath.Join(root, litespeedHome)
		if err := os.Rename(base+"/conf", base+"/conf.dist"); err != nil {
			return err
		}
		targets := map[string]string{"conf": p.etc(), "logs": p.logs()}
		for _, name := range litespeedFolders {
			targets[name] = filepath.Join(p.data(), name)
		}
		for name, target := range targets {
			if err := os.RemoveAll(filepath.Join(base, name)); err != nil {
				return err
			}
			if err := os.Symlink(target, filepath.Join(base, name)); err != nil {
				return err
			}
		}
		return nil
	},
	editable: []string{"httpd_config.conf"},
	config: func(p paths) (map[string]string, error) {
		return map[string]string{"httpd_config.conf": fmt.Sprintf(`# Creato da Nyra. Puoi modificarlo: gli aggiornamenti non lo sovrascrivono.
# I siti e la porta sono in sites.conf.
serverName nyra
user %[1]s
group %[1]s
mime %[2]s/conf.dist/mime.properties
swappingDir %[3]s/swap
inMemBufSize 60M
gracefulRestartTimeout 300
showVersionNumber 0
disableWebAdmin 1
# le richieste arrivano solo da nginx, che indica visitatore e protocollo
useIpInProxyHeader 1

errorlog %[4]s/error.log {
  logLevel WARN
  rollingSize 10M
  keepDays 14
}
accesslog %[4]s/access.log {
  rollingSize 10M
  keepDays 14
}
tuning {
  maxConnections 2000
  maxSSLConnections 200
}
accessControl {
  allow ALL
}

# senza almeno un sito il server non parte: risponde a chi non è in sites.conf
virtualhost nyra-empty {
  vhRoot %[3]s/empty/
  docRoot %[3]s/empty/
}

include %[5]s
`, p.user(), litespeedBase(p), p.data(), p.logs(), p.config("sites.conf"))}, nil
	},
	prepare: func(p paths) error {
		for _, name := range append([]string{"empty", "swap"}, litespeedFolders...) {
			dir := filepath.Join(p.data(), name)
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return err
			}
			if err := own(dir, p.user()); err != nil {
				return err
			}
		}
		return system.WriteAtomic(p.config("sites.conf"), []byte(litespeedListener(p, "")), 0o644)
	},
	// scrive in percorsi fissi sotto /tmp e /dev/shm, che qui sono privati; il
	// pid passa dalla cartella del servizio perché systemd possa leggerlo
	unit: func(p paths) string {
		return webUnit(p, "OpenLiteSpeed", "forking", command{litespeedBase(p) + "/bin/openlitespeed"}, p.logs()+" "+p.data()+" "+p.etc(),
			fmt.Sprintf("PIDFile=%[1]s/lshttpd.pid\nBindPaths=%[1]s:/tmp/lshttpd\nTemporaryFileSystem=/dev/shm:mode=1777\nExecReload=/bin/sh -c 'kill -USR1 $MAINPID'\n%[2]s\n",
				p.runtime(), privileges))
	},
	ready: litespeedReady,
	// -t esce con 1 per i soli avvisi, 2 per gli errori; ma se le cartelle in
	// cui annota l'esito e tiene la memoria condivisa mancano, il codice è sbagliato
	test: func(p paths) command {
		return command{"systemd-run", "--quiet", "--collect", "--wait", "--pipe", "-p", "PrivateTmp=true",
			"-p", "TemporaryFileSystem=/dev/shm:mode=1777", "/bin/sh", "-c", `mkdir -p /tmp/lshttpd /dev/shm/ols; "$0" -t; [ $? -le 1 ]`,
			litespeedBase(p) + "/bin/openlitespeed"}
	},
}

// litespeedReady è il pid del processo principale, se ha già avviato quelli che
// rispondono e systemd lo conosce: prima un segnale andrebbe al processo
// vecchio, che lo ignora, o fermerebbe quello nuovo.
func litespeedReady(p paths) string {
	content, err := os.ReadFile(p.runtime() + "/lshttpd.pid")
	pid := strings.TrimSpace(string(content))
	if err != nil || pid == "" {
		return ""
	}
	children, err := os.ReadFile("/proc/" + pid + "/task/" + pid + "/children")
	if err != nil || len(children) == 0 {
		return ""
	}
	known, _, err := system.Exec(nil, "systemctl", "show", "-P", "MainPID", p.service())
	if err != nil || strings.TrimSpace(known) != pid {
		return ""
	}
	return pid
}

// litespeedFolders sono le cartelle accanto al programma in cui scrive.
var litespeedFolders = []string{"tmp", "cachedata", "cgid", "autoupdate", "extapp-sock"}

func litespeedListener(p paths, maps string) string {
	return fmt.Sprintf("\nlistener nyra {\n  address 127.0.0.1:%d\n  secure 0\n%s  map nyra-empty *\n}\n", p.port, maps)
}

// LitespeedListener è il blocco che associa i domini ai siti: una riga
// "map <sito> <domini>" per ognuno.
func (i Instance) LitespeedListener(maps string) string { return litespeedListener(pathsOf(i), maps) }

func litespeedBase(p paths) string { return p.current() + "/" + litespeedHome }
