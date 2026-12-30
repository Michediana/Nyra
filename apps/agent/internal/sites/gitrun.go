package sites

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os/exec"
	"strings"
	"time"

	"nyra/agent/internal/system"
)

// gitUnit è uno script di bash eseguito in un servizio systemd temporaneo, con
// l'utente del sito e gli stessi limiti di un'app Node.js. Così non resta acceso
// niente dopo la fine e lo si può interrompere per intero.
//
// Lo script arriva dallo stdin: negli argomenti lo leggerebbe ogni utente del
// server, e può contenere credenziali.
type gitUnit struct {
	name        string
	description string // facoltativa
	account     string
	writable    []string // cartelle in cui può scrivere, la prima è la HOME
	folder      string   // da dove parte; vuoto per /
	tools       string   // comandi php, node e mysql del sito
	env         []string
	timeout     time.Duration // 0 per nessun limite
	script      string
}

func gitUnitName() string { return "nyra-git-" + strings.ToLower(rand.Text()) + ".service" }

var errGitTimeout = errors.New("ci ha messo troppo ed è stato interrotto")

// arguments sono quelli di systemd-run, tranne il comando.
func (u gitUnit) arguments() []string {
	args := []string{"--quiet", "--wait", "--collect", "--unit=" + u.name,
		"--uid=" + u.account, "--gid=" + u.account}
	property := func(values ...string) {
		for _, value := range values {
			args = append(args, "--property="+value)
		}
	}
	description := u.description
	if description == "" {
		description = "Git (Nyra)"
	}
	property("Description="+description, "NoNewPrivileges=true", "CapabilityBoundingSet=", "PrivateTmp=true",
		"PrivateDevices=true", "ProtectHome=true", "ProtectSystem=strict", "TimeoutStopSec=5",
		// una build pesante non deve rallentare i siti; se manca la memoria è la prima a chiudersi
		"Nice=10", "OOMScoreAdjust=800")
	if u.timeout > 0 {
		property(fmt.Sprintf("RuntimeMaxSec=%d", int(u.timeout.Seconds())))
	}
	home, path := "/tmp", "/usr/local/bin:/usr/bin:/bin"
	if len(u.writable) > 0 {
		home = u.writable[0]
		property("ReadWritePaths=" + strings.Join(u.writable, " "))
	}
	if u.folder != "" {
		property("WorkingDirectory=" + u.folder)
	}
	if u.tools != "" {
		cli := system.Home() + "/cli"
		property("BindReadOnlyPaths=" + u.tools + ":" + cli)
		path = home + "/bin:" + home + "/.local/bin:" + cli + "/bin:" + path
	}
	for _, value := range append([]string{"HOME=" + home, "PATH=" + path, "LANG=C.UTF-8", "LC_ALL=C.UTF-8",
		"NPM_CONFIG_PREFIX=" + home + "/.local"}, u.env...) {
		args = append(args, "--setenv="+value)
	}
	return args
}

func (u gitUnit) command() *exec.Cmd {
	cmd := exec.Command("systemd-run", append(u.arguments(), "--pipe", "--setenv=CI=true", "/bin/bash", "-s")...)
	// tra graffe bash lo legge tutto prima di cominciare: i comandi non ne consumano il resto
	cmd.Stdin = strings.NewReader("{\n" + u.script + "\nexit\n} </dev/null\n")
	return cmd
}

// run restituisce lo stdout; ciò che serve a chi guarda va in messages.
func (u gitUnit) run(messages io.Writer) (string, error) {
	var stdout bytes.Buffer
	cmd := u.command()
	cmd.Stdout, cmd.Stderr = &limited{&stdout, 8 << 20}, messages
	cmd.WaitDelay = 10 * time.Second
	started := time.Now()
	err := cmd.Run()
	if err != nil && time.Since(started) >= u.timeout {
		err = errGitTimeout
	}
	return stdout.String(), err
}

// limited ignora ciò che supera il limite.
type limited struct {
	out  *bytes.Buffer
	left int
}

func (l *limited) Write(p []byte) (int, error) {
	kept := p[:min(len(p), l.left)]
	l.left -= len(kept)
	l.out.Write(kept)
	return len(p), nil
}

// quote rende un testo un solo argomento della shell.
func quote(text string) string { return "'" + strings.ReplaceAll(text, "'", `'\''`) + "'" }

// gitPrelude definisce remote, cioè git con le credenziali della repository. I
// file che le contengono stanno in /tmp, che è privata e sparisce alla fine.
// GIT_ALLOW_PROTOCOL vale anche per i sottomoduli, i cui indirizzi li decide la
// repository.
func gitPrelude(address string, credentials gitCredentials) string {
	var out strings.Builder
	out.WriteString(`set -euo pipefail
export GIT_TERMINAL_PROMPT=0 GIT_ALLOW_PROTOCOL=http:https:ssh GIT_CONFIG_NOSYSTEM=1
remote() { git -c credential.helper= "$@"; }
`)
	switch credentials.Auth {
	case "token":
		username := credentials.Username
		if username == "" {
			username = "git" // GitHub e GitLab non lo guardano
		}
		origin := ""
		if parsed, err := url.Parse(address); err == nil {
			origin = "https://" + parsed.Host
		}
		// solo per questo server: un sottomodulo altrove non deve ricevere il token
		fmt.Fprintf(&out, `(umask 077; printf 'username=%%s\npassword=%%s\n' %s %s >/tmp/nyra-login)
remote() { git -c credential.helper= -c %s "$@"; }
`, quote(username), quote(credentials.Token),
			quote("credential."+origin+".helper=!f() { cat /tmp/nyra-login; }; f"))
	case "key":
		// la chiave del server si accetta la prima volta e poi non può cambiare
		fmt.Fprintf(&out, `(umask 077; printf '%%s' %s >/tmp/nyra-key)
known=/tmp/nyra-hosts
if [ "$HOME" != /tmp ]; then mkdir -p "$HOME/git"; known=$HOME/git/known_hosts; fi
export GIT_SSH_COMMAND="ssh -i /tmp/nyra-key -o IdentitiesOnly=yes -o BatchMode=yes -o ConnectTimeout=15 -o StrictHostKeyChecking=accept-new -o UserKnownHostsFile=$known"
`, quote(credentials.PrivateKey))
	}
	return out.String()
}

func listRefs(address string, credentials gitCredentials) (string, error) {
	var messages bytes.Buffer
	output, err := gitUnit{
		name: gitUnitName(), account: gitUser, timeout: 20 * time.Second, // il pannello si arrende dopo 30
		script: gitPrelude(address, credentials) +
			"remote ls-remote --symref " + quote(address) + " HEAD 'refs/heads/*' 'refs/tags/*'",
	}.run(&limited{&messages, 64 << 10})
	if err != nil {
		return "", gitFailure(messages.String(), err)
	}
	return output, nil
}

// gitHint spiega gli errori più comuni, "" se non è uno di questi.
func gitHint(output string) string {
	for _, item := range []struct{ text, hint string }{
		{"Permission denied (publickey", "La repository ha rifiutato la deploy key: aggiungila nelle sue impostazioni e riprova."},
		{"could not read Username", "La repository non esiste oppure è privata: serve un token o una deploy key."},
		{"Authentication failed", "Nome utente o token non validi, oppure il token non può leggere questa repository."},
		{"HTTP Basic: Access denied", "Nome utente o token non validi, oppure il token non può leggere questa repository."},
		{"epository not found", "Repository non trovata: controlla l'indirizzo e che le credenziali possano leggerla."},
		{"/' not found", "Repository non trovata: controlla l'indirizzo e che le credenziali possano leggerla."},
		{"Host key verification failed", "La chiave del server della repository è cambiata rispetto alla prima volta. Se è previsto, elimina git/known_hosts nella home del sito."},
		{"Could not resolve host", "Il server non trova questo indirizzo."},
	} {
		if strings.Contains(output, item.text) {
			return item.hint
		}
	}
	return ""
}

func gitFailure(output string, err error) error {
	output = strings.TrimSpace(output)
	if hint := gitHint(output); hint != "" {
		return errors.New(hint + "\n" + output)
	}
	if output == "" || errors.Is(err, errGitTimeout) {
		return errors.New(strings.TrimSpace(err.Error() + "\n" + output))
	}
	return errors.New(output)
}

// initPushRepo crea la repository a cui fare push. L'hook segna i rami aggiornati.
func initPushRepo(account, id string) error {
	var messages bytes.Buffer
	_, err := gitUnit{
		name: gitUnitName(), account: account, timeout: 20 * time.Second, writable: []string{siteData(account)},
		script: `set -eu
dir="$HOME/git/"` + quote(id) + `.git
mkdir -p "$HOME/git"
git init -q --bare "$dir"
cat >"$dir/hooks/post-receive" <<'END'
#!/bin/sh
# Creato da Nyra: avvisa il pannello dei rami aggiornati.
cat >>` + pushMarker + `
echo "Nyra ha ricevuto il push: segui il deploy dal pannello."
END
chmod 755 "$dir/hooks/post-receive"`,
	}.run(&limited{&messages, 64 << 10})
	if err != nil {
		return gitFailure(messages.String(), err)
	}
	return nil
}
