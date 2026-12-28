package contract

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// TestSiteSFTPReal entra davvero con degli account SFTP. NYRA_TEST_SSH=1, come
// root, solo in una macchina di prova con systemd, openssh-server e l'nginx di
// Nyra. Alla fine toglie il sito che ha creato.
func TestSiteSFTPReal(t *testing.T) {
	if os.Getenv("NYRA_TEST_SSH") != "1" {
		t.Skip("set NYRA_TEST_SSH=1 in a disposable machine")
	}
	f := startDocker(t)
	run := func(script string) (string, error) {
		out, err := exec.Command("bash", "-c", script).CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	shell := func(script string) string {
		t.Helper()
		out, err := run(script)
		if err != nil {
			t.Fatalf("%s: %v\n%s", script, err, out)
		}
		return out
	}
	const domain, root = "sftp-prova.test", "/nyra/www/sftp-prova.test"
	const password = "una password: con spazi è lunga"
	shell("test ! -e " + root + " && test -x /usr/sbin/sshd")
	settings := func(user string) string {
		return shell("mkdir -p /run/sshd; /usr/sbin/sshd -T -C user=" + user + ",host=x,addr=127.0.0.1")
	}
	hadConf := exec.Command("test", "-e", "/etc/ssh/sshd_config.d/nyra-sites.conf").Run() == nil
	beforeRoot, beforeOther := settings("root"), settings("www-data")

	f.ok(t, "admin", "site.create", object{"domain": domain, "kind": "static"})
	deleted := false
	t.Cleanup(func() {
		if !deleted {
			f.call(t, "admin", "site.delete", object{"domain": domain, "deleteFiles": true})
		}
	})
	shell("mkdir -p " + root + "/immagini/2026 && echo ciao > " + root + "/immagini/a.txt && ln -s /etc " + root + "/etc && chown -hR --reference=" + root + " " + root + "/immagini " + root + "/etc")
	siteUser := shell("stat -c %U " + root)
	// un processo del sito: non deve impedire di togliere gli account, né venire chiuso
	worker := exec.Command("setpriv", "--reuid="+siteUser, "--clear-groups", "sleep", "300")
	must(t, worker.Start())
	t.Cleanup(func() { worker.Process.Kill(); worker.Wait() })

	// da indirizzi diversi: dopo qualche errore sshd rifiuta per un po' chi li ha fatti
	source := byte(1)
	dial := func(user string, auth ssh.AuthMethod) (*ssh.Client, error) {
		source++
		dialer := net.Dialer{Timeout: 10 * time.Second, LocalAddr: &net.TCPAddr{IP: net.IPv4(127, 0, 0, source)}}
		raw, err := dialer.Dial("tcp", "127.0.0.1:22")
		if err != nil {
			return nil, err
		}
		conn, channels, requests, err := ssh.NewClientConn(raw, "127.0.0.1:22", &ssh.ClientConfig{User: user,
			Auth: []ssh.AuthMethod{auth}, HostKeyCallback: ssh.InsecureIgnoreHostKey(), Timeout: 10 * time.Second})
		if err != nil {
			raw.Close()
			return nil, err
		}
		return ssh.NewClient(conn, channels, requests), nil
	}
	enter := func(user string, auth ssh.AuthMethod) (*ssh.Client, *sftp.Client) {
		t.Helper()
		conn, err := dial(user, auth)
		if err != nil {
			t.Fatalf("%s: %v", user, err)
		}
		t.Cleanup(func() { conn.Close() })
		client, err := sftp.NewClient(conn)
		must(t, err)
		return conn, client
	}
	refused := func(user string, auth ssh.AuthMethod) {
		t.Helper()
		if conn, err := dial(user, auth); err == nil {
			conn.Close()
			t.Errorf("%s should not be able to enter", user)
		}
	}
	accounts := func() []any {
		t.Helper()
		got := f.ok(t, "viewer", "site.sftp.list", object{"domain": domain}).(object)
		if got["supported"] != true {
			t.Fatalf("not supported: %v", got)
		}
		for _, account := range got["accounts"].([]any) {
			if warning := account.(object)["warning"]; warning != nil {
				t.Errorf("unexpected warning: %v", account)
			}
		}
		return got["accounts"].([]any)
	}
	create := func(extra object) object {
		payload := object{"domain": domain, "username": "provasftp1", "folder": ""}
		for key, value := range extra {
			payload[key] = value
		}
		return payload
	}
	names := func(client *sftp.Client, dir string) string {
		t.Helper()
		entries, err := client.ReadDir(dir)
		must(t, err)
		out := []string{}
		for _, entry := range entries {
			out = append(out, entry.Name())
		}
		slices.Sort(out)
		return strings.Join(out, " ")
	}

	for _, name := range []string{"root", "mysql", "www-data", "nyra-x"} {
		payload := create(object{"username": name, "password": password})
		if message, _ := f.call(t, "admin", "site.sftp.create", payload)["error"].(string); !strings.Contains(message, "riservat") {
			t.Errorf("%s: %q", name, message)
		}
	}
	f.fails(t, "operator", "site.sftp.create", create(object{"password": password}), "requires the admin role")
	f.fails(t, "admin", "site.sftp.create", create(nil), "serve una password o una chiave")
	f.fails(t, "admin", "site.sftp.create", create(object{"password": "corta"}), "password")
	f.fails(t, "admin", "site.sftp.create", create(object{"password": password, "folder": "manca"}), "non c'è")
	f.fails(t, "admin", "site.sftp.create", create(object{"password": password, "folder": "etc"}), "collegamento")

	// tutto il sito, con la password
	f.ok(t, "admin", "site.sftp.create", create(object{"password": password}))
	f.fails(t, "admin", "site.sftp.create", create(object{"password": password}), "già usato")
	conn, client := enter("provasftp1", ssh.Password(password))
	if cwd, err := client.Getwd(); err != nil || cwd != "/www" {
		t.Errorf("starts in %q %v", cwd, err)
	}
	if got := names(client, "/"); got != "www" {
		t.Errorf("the root shows: %s", got)
	}
	file, err := client.Create("/www/caricato.txt")
	must(t, err)
	_, err = file.Write([]byte("su"))
	must(t, err)
	must(t, file.Close())
	if got := shell("stat -c '%U %a' " + root + "/caricato.txt"); got != siteUser+" 644" {
		t.Errorf("unexpected owner: %s", got)
	}
	if _, err := client.Create("/fuori.txt"); err == nil {
		t.Error("the root of the jail is writable")
	}
	if _, err := client.Open("/www/etc/passwd"); err == nil {
		t.Error("a symlink leads outside the jail")
	}
	// niente comandi, terminale o tunnel
	for _, command := range []string{"id", "/bin/sh -c id"} {
		session, err := conn.NewSession()
		must(t, err)
		session.Stdin = strings.NewReader("")
		if out, _ := session.CombinedOutput(command); strings.Contains(string(out), "uid=") {
			t.Errorf("a command was executed: %s", out)
		}
		session.Close()
	}
	session, err := conn.NewSession()
	must(t, err)
	if session.RequestPty("xterm", 24, 80, ssh.TerminalModes{}) == nil {
		t.Error("a terminal was allowed")
	}
	session.Close()
	if tunnel, err := conn.Dial("tcp", "127.0.0.1:80"); err == nil {
		tunnel.Close()
		t.Error("forwarding is open")
	}
	refused("provasftp1", ssh.Password("un'altra password sbagliata"))

	// una sottocartella, con la chiave creata da Nyra
	private := f.ok(t, "admin", "site.sftp.create", create(object{"username": "provasftp2", "folder": "immagini", "generateKey": true})).(object)["privateKey"].(string)
	signer, err := ssh.ParsePrivateKey([]byte(private))
	must(t, err)
	_, second := enter("provasftp2", ssh.PublicKeys(signer))
	if got := names(second, "/www"); got != "2026 a.txt" {
		t.Errorf("unexpected files: %s", got)
	}
	if _, err := second.Stat("/www/../../caricato.txt"); err == nil {
		t.Error("the rest of the site is visible")
	}
	refused("provasftp1", ssh.PublicKeys(signer))
	refused("provasftp2", ssh.Password(password))
	if got := accounts(); len(got) != 2 || got[0].(object)["fingerprint"] != nil || got[1].(object)["fingerprint"] == nil {
		t.Errorf("unexpected accounts: %v", got)
	}

	// l'accesso SSH dello stesso sito resta un'altra cosa: sua gabbia, sua chiave, comandi
	access := f.ok(t, "admin", "site.ssh.key.add", object{"domain": domain, "name": "prova"}).(object)
	siteKey, err := ssh.ParsePrivateKey([]byte(access["privateKey"].(string)))
	must(t, err)
	siteShell := func() {
		t.Helper()
		conn, err := dial(siteUser, ssh.PublicKeys(siteKey))
		must(t, err)
		defer conn.Close()
		session, err := conn.NewSession()
		must(t, err)
		if out, err := session.CombinedOutput("pwd; whoami"); string(out) != root+"\n"+siteUser+"\n" {
			t.Errorf("ssh access: %q %v", out, err)
		}
	}
	siteShell()
	refused(siteUser, ssh.Password(password))
	refused("provasftp1", ssh.PublicKeys(siteKey))
	refused(siteUser, ssh.PublicKeys(signer))

	// gli altri accessi al server non cambiano
	if settings("root") != beforeRoot || settings("www-data") != beforeOther {
		t.Error("the configuration of the other users changed")
	}

	// dopo un riavvio la cartella torna da sola
	shell("systemctl restart nyra-sftp-provasftp2.service && systemctl is-enabled nyra-sftp-provasftp2.service")
	_, second = enter("provasftp2", ssh.PublicKeys(signer))
	names(second, "/www/2026")

	// il sito sostituisce la cartella con un symlink: non si deve montare /etc
	shell("mv " + root + "/immagini " + root + "/vera && ln -s /etc " + root + "/immagini")
	if out, err := run("systemctl restart nyra-sftp-provasftp2.service"); err == nil {
		t.Errorf("a symlink was mounted: %s", out)
	}
	if got := shell("ls /nyra/jail/provasftp2/www"); got != "" {
		t.Errorf("the jail shows: %s", got)
	}
	shell("rm " + root + "/immagini && mv " + root + "/vera " + root + "/immagini")

	// sospendere chiude la sessione aperta e vale anche per la chiave
	update := func(username, folder string, enabled bool, extra object) any {
		t.Helper()
		payload := object{"domain": domain, "username": username, "folder": folder, "enabled": enabled, "ftps": false}
		for key, value := range extra {
			payload[key] = value
		}
		return f.ok(t, "admin", "site.sftp.update", payload)
	}
	update("provasftp1", "", false, nil)
	if _, err := client.Stat("/www"); err == nil {
		t.Error("the session is still open")
	}
	refused("provasftp1", ssh.Password(password))
	update("provasftp2", "immagini", false, nil)
	refused("provasftp2", ssh.PublicKeys(signer))
	update("provasftp1", "", true, nil)
	enter("provasftp1", ssh.Password(password))
	update("provasftp2", "", true, object{"password": password + "2"})
	refused("provasftp2", ssh.PublicKeys(signer))
	_, second = enter("provasftp2", ssh.Password(password+"2"))
	if got := names(second, "/www"); !strings.Contains(got, "caricato.txt") {
		t.Errorf("the folder did not change: %s", got)
	}
	accounts()

	// la password non resta da nessuna parte
	for _, name := range []string{"/nyra/panel/sites/" + domain + "/site.json", f.audit} {
		content, err := os.ReadFile(name)
		if err != nil || strings.Contains(string(content), "con spazi") {
			t.Errorf("%s contains the password: %v", name, err)
		}
	}

	f.ok(t, "admin", "site.update", object{"domain": domain, "kind": "static", "publicDir": "immagini"})
	if got := accounts(); len(got) != 2 {
		t.Errorf("saving the site lost the accounts: %v", got)
	}
	f.ok(t, "admin", "site.sftp.delete", object{"domain": domain, "username": "provasftp1"})
	refused("provasftp1", ssh.Password(password))
	if _, err := run("getent passwd provasftp1"); err == nil {
		t.Error("the user is still there")
	}
	enter("provasftp2", ssh.Password(password+"2"))
	siteShell()
	f.ok(t, "admin", "site.ssh.key.remove", object{"domain": domain, "fingerprint": access["fingerprint"]})
	refused(siteUser, ssh.PublicKeys(siteKey))
	enter("provasftp2", ssh.Password(password+"2"))
	shell("test -f " + root + "/caricato.txt && getent passwd " + siteUser)

	f.ok(t, "admin", "site.delete", object{"domain": domain, "deleteFiles": true})
	deleted = true
	refused("provasftp2", ssh.Password(password+"2"))
	if out, _ := run("getent passwd provasftp2; ls -d /nyra/jail/provasftp* /nyra/panel/sftp/provasftp* /etc/systemd/system/nyra-sftp-provasftp* 2>/dev/null; grep provasftp /proc/self/mountinfo"); out != "" {
		t.Errorf("leftovers: %s", out)
	}
	if !hadConf {
		if left, _ := filepath.Glob("/etc/ssh/sshd_config.d/nyra-sites.conf"); len(left) != 0 {
			t.Error("the configuration of sshd was not removed")
		}
	}
	if got, _ := run("ps -o stat= -p " + shell("pgrep -u "+siteUser+" sleep")); got == "" {
		t.Error("the process of the site was killed")
	}
}
