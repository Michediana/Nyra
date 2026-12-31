package stack

import (
	"crypto/rand"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
)

// Redis (DEB Repository Signing), 7D18 B311 8601 AE8E 7164 060C 1DAF BC58 6C45
// B649, da https://packages.redis.io/keys/deb. Dal 16 dicembre 2026 sostituisce
// 5431 8FA4 052D 1E61 A6B6 F7BB 5F43 49D6 BF53 AA0C, compromessa e revocata.
//
//go:embed keys/redis.asc
var redisKey []byte

var redis = &recipe{
	ID: "redis", Name: "Redis", Category: "database",
	Description: "Store chiave-valore in memoria per cache, code e sessioni, dai pacchetti ufficiali di redis.io. " +
		"Ogni versione ha una sua password, scritta nella configurazione.",
	port:     6379,
	packages: always(`^redis-(server|tools)$`),
	binaries: []string{"usr/bin/redis-server", "usr/bin/redis-cli"},
	versions: redisVersions,
	secret:   "redis.conf",
	editable: []string{"redis.conf"},
	config: func(p paths) (map[string]string, error) {
		modules, err := redisModules(p)
		if err != nil {
			return nil, err
		}
		return map[string]string{"redis.conf": fmt.Sprintf(`# Creato da Nyra. Puoi modificarlo: gli aggiornamenti non lo sovrascrivono.
# La porta è impostata dal servizio.
bind 127.0.0.1
unixsocket %s
unixsocketperm 777
dir %s
logfile %s/error.log

# Senza password ogni sito di questo server leggerebbe i dati degli altri.
requirepass %s
%s`, p.socket(), p.data(), p.logs(), rand.Text(), modules)}, nil
	},
	unit: func(p paths) string {
		return fmt.Sprintf(`# Creato da Nyra: viene riscritto a ogni installazione.
[Unit]
Description=Redis %[1]s (Nyra)
After=network.target

[Service]
Type=notify
User=%[2]s
Group=%[2]s
ExecStart=%[3]s/usr/bin/redis-server %[4]s --port %[5]d --supervised systemd --daemonize no
RuntimeDirectory=%[6]s
RuntimeDirectoryMode=0755
Restart=on-failure
RestartSec=5
TimeoutStartSec=900
TimeoutStopSec=900
LimitNOFILE=65535
UMask=0077
CapabilityBoundingSet=
NoNewPrivileges=true
PrivateTmp=true
PrivateDevices=true
ProtectHome=true
ProtectSystem=strict
ReadWritePaths=%[7]s %[8]s

[Install]
WantedBy=multi-user.target
`, p.series, p.user(), p.current(), p.config("redis.conf"), p.port, p.runtimeName(), p.data(), p.logs())
	},
}

// redisModules elenca, disattivati, i moduli inclusi nella versione: caricarli
// tutti, come fa il pacchetto, occupa memoria anche a chi non li usa.
func redisModules(p paths) (string, error) {
	files, err := filepath.Glob(p.current() + "/usr/lib/redis/modules/*.so") // solo dalla 8.0
	if err != nil || len(files) == 0 {
		return "", err
	}
	out := "\n# Moduli inclusi (ricerca, JSON, serie temporali, filtri): togli il # a quelli\n# che ti servono e riavvia.\n"
	for _, file := range files {
		out += "# loadmodule " + file + "\n"
	}
	return out, nil
}

var redisPassword = regexp.MustCompile(`(?mi)^[ \t]*requirepass[ \t]+(.*\S)`)

// RedisPassword è la password dell'istanza come scritta nella configurazione
// (tra virgolette, se le ha), vuota se è stata tolta.
func (i Instance) RedisPassword() (string, error) {
	content, err := os.ReadFile(i.Config("redis.conf"))
	if err != nil {
		return "", err
	}
	// come per Redis, vale l'ultima
	all := redisPassword.FindAllSubmatch(content, -1)
	if len(all) == 0 || string(all[len(all)-1][1]) == `""` {
		return "", nil
	}
	return string(all[len(all)-1][1]), nil
}

const redisPolicy = "https://raw.githubusercontent.com/redis/redis/unstable/SECURITY.md"

// una riga come "| 7.4.x | :white_check_mark: |"; "< 7.2.x" non interessa
var redisSupport = regexp.MustCompile(`(?m)^\|\s*(\d+\.\d+)\.x\s*\|\s*:(\w+):`)

// redisVersions: le serie supportate sono quelle dichiarate da Redis. La
// tabella arriva in ritardo sulle uscite: una serie più nuova è supportata.
func redisVersions(distro, codename string) ([]Version, error) {
	from := source{url: "https://packages.redis.io/deb", component: "main", key: redisKey}
	if distro == "rhel" {
		from = source{url: "https://packages.redis.io/rpm/rockylinux" + codename, key: redisRPMKey, rpm: true}
	}
	list, err := index(from, codename)
	if err != nil {
		return nil, err
	}
	policy, err := fetch(redisPolicy)
	if err != nil {
		return nil, err
	}
	name := "redis-server"
	if from.rpm {
		name = "redis"
	}
	supported, latest := map[string]bool{}, ""
	for _, match := range redisSupport.FindAllStringSubmatch(string(policy), -1) {
		supported[match[1]] = match[2] == "white_check_mark"
		if latest == "" || compare(match[1], latest) > 0 {
			latest = match[1]
		}
	}
	if latest == "" {
		return nil, errors.New("elenco delle serie supportate non riconosciuto: " + redisPolicy)
	}
	out := releases(list, from, name)
	for i := range out {
		if !supported[out[i].Series] && compare(out[i].Series, latest) <= 0 {
			out[i].Support = "eol"
		}
	}
	return out, nil
}
