package stack

import (
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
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

func litespeedSource(distro, codename string) source {
	const site = "https://rpms.litespeedtech.com/"
	if distro != "rhel" {
		return source{url: site + "debian", component: "main", key: litespeedKey}
	}
	key := litespeedKey
	if codename == "9" {
		key = litespeedRPMKey
	}
	return source{url: site + "centos/" + codename + "/update/" + rpmArch(), also: []string{site + "centos/" + codename + "/" + rpmArch()}, key: key, rpm: true}
}

var openlitespeed = &recipe{
	ID: "openlitespeed", Name: "OpenLiteSpeed", Category: "webserver", Single: true,
	Description: "Dietro nginx, con il PHP di LiteSpeed (LSPHP). Legge le regole di riscrittura dei file .htaccess. Dai pacchetti ufficiali di LiteSpeed Technologies.",
	account:     WebUser,
	port:        8088,
	rotatesLogs: true,
	packages:    always(`^openlitespeed$`),
	// il pacchetto chiede "libexpat", che in Debian e Ubuntu si chiama libexpat1
	skip:     regexp.MustCompile(`^libexpat$`),
	system:   []string{"libexpat1"},
	binaries: []string{litespeedHome + "/bin/openlitespeed"},
	versions: func(distro, codename string) ([]Version, error) {
		from := litespeedSource(distro, codename)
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
%[6]s}
accessControl {
  allow ALL
}

# senza almeno un sito il server non parte: risponde a chi non è in sites.conf
virtualhost nyra-empty {
  vhRoot %[3]s/empty/
  docRoot %[3]s/empty/
}

include %[5]s
`, p.user(), litespeedBase(p), p.data(), p.logs(), p.config("sites.conf"), litespeedTimeout)}, nil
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
			fmt.Sprintf("PIDFile=%[1]s/lshttpd.pid\nBindPaths=%[1]s:/tmp/lshttpd\nTemporaryFileSystem=/dev/shm:mode=1777\nExecReload=%[3]s\nSuccessExitStatus=255\nRestart=always\n%[2]s\n",
				p.runtime(), privileges, litespeedReload(p)))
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

// litespeedReload: il processo nuovo prende il posto del vecchio, che esce sempre
// con 255 e a volte quando il file del pid è ancora vuoto. systemd crederebbe il
// servizio fallito e fermerebbe anche il nuovo, con i siti irraggiungibili per
// alcuni secondi: per questo 255 è un'uscita regolare e il comando aspetta il
// pid nuovo. Restart=always, perché con 255 esce anche quando si ferma da solo.
func litespeedReload(p paths) string {
	return fmt.Sprintf(`/bin/sh -c 'kill -USR1 $MAINPID || exit 1; for i in $$(seq 100); do read -r pid <%s/lshttpd.pid; `+
		`[ -n "$$pid" ] && [ "$$pid" != $MAINPID ] && exit 0; sleep 0.1; done'`, p.runtime())
}

// RefreshLitespeedUnit porta alle installazioni esistenti il servizio di questa
// versione di Nyra. Il server non si riavvia: le righe nuove valgono da subito.
func RefreshLitespeedUnit() error {
	instance, err := Installed("openlitespeed", "")
	if err != nil || instance == nil {
		return err
	}
	p := pathsOf(*instance)
	changed, err := replaceUnit(p.unit(), openlitespeed.unit(p))
	if err != nil || !changed {
		return err
	}
	_, _, err = system.Exec(nil, "systemctl", "daemon-reload")
	return err
}

// replaceUnit riscrive un servizio che c'è già, se è diverso.
func replaceUnit(file, unit string) (changed bool, err error) {
	previous, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil || string(previous) == unit {
		return false, err
	}
	return true, system.WriteAtomic(file, []byte(unit), 0o644)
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

// litespeedTimeout: OpenLiteSpeed interrompe a 30 secondi anche una richiesta che
// PHP sta ancora elaborando, e il limite vale per tutti i siti. Quanto aspettare
// lo decide nginx, sito per sito. 3600 è il massimo: oltre torna a 30 senza avvisare.
const litespeedTimeout = "  connTimeout 3600\n"

var (
	litespeedTuning  = regexp.MustCompile(`(?m)^tuning\s*\{[^\n]*\n`)
	litespeedTimeSet = regexp.MustCompile(`(?mi)^\s*connTimeout\s`)
)

func addLitespeedTimeout(conf string) string {
	at := litespeedTuning.FindStringIndex(conf)
	if at == nil || litespeedTimeSet.MatchString(conf) {
		return conf
	}
	return conf[:at[1]] + litespeedTimeout + conf[at[1]:]
}

// LitespeedTimeout aggiunge il limite alle configurazioni create prima che ci
// fosse; se qualcuno ne ha scelto uno, resta il suo.
func (i Instance) LitespeedTimeout() error {
	file := i.Config("httpd_config.conf")
	content, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	updated := addLitespeedTimeout(string(content))
	if updated == string(content) {
		return nil
	}
	return system.WriteAtomic(file, []byte(updated), 0o644)
}

func litespeedBase(p paths) string { return p.current() + "/" + litespeedHome }
