package contract

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestSiteSSHReal entra davvero in SSH in due siti. NYRA_TEST_SSH=1, solo in una
// macchina usa e getta con systemd, come root: installa openssh-server, nginx,
// PHP, Node.js e MariaDB.
func TestSiteSSHReal(t *testing.T) {
	if os.Getenv("NYRA_TEST_SSH") != "1" {
		t.Skip("set NYRA_TEST_SSH=1 in a disposable machine")
	}
	f := startDocker(t)
	dir := t.TempDir()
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
	install := func(app string) string {
		t.Helper()
		for _, item := range f.ok(t, "viewer", "stack.versions", object{"app": app}).(object)["versions"].([]any) {
			if version := item.(object); version["support"] == "stable" || version["support"] == "lts" {
				f.succeed(t, "stack.install", object{"app": app, "version": version["version"]})
				return version["series"].(string)
			}
		}
		t.Fatalf("no version of %s", app)
		return ""
	}
	info := func(domain string) object {
		t.Helper()
		return f.ok(t, "viewer", "site.ssh.get", object{"domain": domain}).(object)
	}

	shell("{ command -v sftp && command -v rsync; } || " + installTools("openssh-server openssh-client rsync", "openssh-server openssh-clients rsync"))
	shell("systemctl start ssh")
	before := shell("mkdir -p /run/sshd; /usr/sbin/sshd -T -C user=root,host=x,addr=127.0.0.1")
	install("nginx")
	php, node := install("php"), install("node")
	install("mariadb")
	f.ok(t, "admin", "site.create", object{"domain": "a.test", "kind": "php", "phpVersion": php})
	f.ok(t, "admin", "site.create", object{"domain": "b.test", "kind": "node", "nodeVersion": node, "startCommand": "node server.js"})

	users := map[string]string{}
	enter := func(domain, command string) (string, error) {
		return run("ssh -i " + dir + "/" + domain + " -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR " +
			users[domain] + "@127.0.0.1 " + command)
	}
	// stdout e basta per PHP: su Debian il suo binario avvisa che libpcre2 è vecchia
	expect := func(domain, command, want string) {
		t.Helper()
		if got, err := enter(domain, command); err != nil || got != want {
			t.Errorf("%s: %s: want %q, got %q %v", domain, command, want, got, err)
		}
	}
	denied := func(domain, command string) {
		t.Helper()
		if got, err := enter(domain, command); err == nil {
			t.Errorf("%s: %s should fail, got %q", domain, command, got)
		}
	}
	addKey := func(domain string) string {
		t.Helper()
		added := f.ok(t, "admin", "site.ssh.key.add", object{"domain": domain, "name": "portatile"}).(object)
		must(t, os.WriteFile(filepath.Join(dir, domain), []byte(added["privateKey"].(string)), 0o600))
		got := info(domain)
		if got["supported"] != true || got["warning"] != nil || got["port"] != 22.0 || len(got["keys"].([]any)) != 1 {
			t.Fatalf("%s: unexpected access: %v", domain, got)
		}
		users[domain] = got["username"].(string)
		return added["fingerprint"].(string)
	}
	fingerprint := addKey("a.test")
	addKey("b.test")

	// per gli altri utenti sshd resta com'era
	if after := shell("/usr/sbin/sshd -T -C user=root,host=x,addr=127.0.0.1"); after != before {
		t.Error("the configuration of root changed")
	}

	expect("a.test", "pwd", "/nyra/www/a.test")
	expect("a.test", "whoami", users["a.test"])
	expect("a.test", `'php -r "echo PHP_MAJOR_VERSION.\".\".PHP_MINOR_VERSION, extension_loaded(\"mysqli\") ? \" ok\" : \" no\", ini_get(\"memory_limit\");" 2>/dev/null'`, php+" ok-1")
	expect("a.test", `'php -r "passthru(PHP_BINARY.\" -r \\\"echo (int) extension_loaded(chr(99).chr(117).chr(114).chr(108));\\\"\");" 2>/dev/null'`, "1")
	expect("b.test", "'node -p 1+1'", "2")
	expect("b.test", "'npm --version >/dev/null && echo ok'", "ok")
	expect("a.test", "'mysql --version >/dev/null && mysqldump --version >/dev/null && echo ok'", "ok")
	expect("a.test", "'echo ciao > nuovo.txt && cat nuovo.txt'", "ciao")
	expect("a.test", "'echo x > /tmp/y && cat ~/tmp/y && echo z > /dev/null && echo $HOME'", "x\n/nyra/data/sites/"+users["a.test"])
	expect("a.test", "'bash -lc pwd'", "/nyra/www/a.test")
	expect("a.test", "'stat -c %U nuovo.txt'", users["a.test"])
	if got := shell("stat -c %U /nyra/www/a.test/nuovo.txt"); got != users["a.test"] {
		t.Errorf("unexpected owner: %s", got)
	}
	// una sessione interattiva, con il terminale
	if got, err := run("echo 'tty; pwd; exit' | ssh -tt -i " + dir + "/a.test -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null " + users["a.test"] + "@127.0.0.1"); err != nil ||
		!strings.Contains(got, "/dev/pts/") || !strings.Contains(got, "a.test:/nyra/www/a.test$") {
		t.Errorf("interactive session: %q %v", got, err)
	}

	// dalla gabbia non si vede né si tocca il resto
	expect("a.test", "'ls /nyra/www'", "a.test")
	expect("a.test", "'ls /nyra/data/sites'", users["a.test"])
	expect("a.test", "'cut -d: -f1 /etc/passwd | tr \"\\n\" \" \"'", "root "+users["a.test"])
	expect("a.test", "'ls -d /proc/1 2>/dev/null | wc -l'", "0")
	for _, command := range []string{
		"ls /nyra/www/b.test", "ls /nyra/etc", "ls /nyra/panel", "ls /root", "ls /run", "ls /home", "cat /etc/shadow", "ls /etc/ssh",
		"touch /x", "touch /usr/x", "touch /etc/x", "touch /nyra/cli/bin/x", "touch /nyra/server/x", "ls /proc/1/root", "sudo -n true",
	} {
		denied("a.test", "'"+command+"'")
	}
	if got := shell("findmnt -rno OPTIONS /nyra/jail/" + users["a.test"] + "/usr"); !strings.Contains(got, "ro") || !strings.Contains(got, "nosuid") {
		t.Errorf("unexpected mount options: %s", got)
	}
	// né si usa la connessione per arrivare ad altri servizi
	if got, err := run("timeout 5 ssh -i " + dir + "/a.test -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -W 127.0.0.1:80 " + users["a.test"] + "@127.0.0.1 </dev/null"); err == nil {
		t.Errorf("forwarding is open: %s", got)
	}
	// la chiave di un sito non apre l'altro
	if got, err := run("ssh -i " + dir + "/a.test -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null " + users["b.test"] + "@127.0.0.1 id"); err == nil {
		t.Errorf("the key of a.test opens b.test: %s", got)
	}

	// SFTP e rsync partono dalla cartella del sito
	options := " -i " + dir + "/a.test -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null "
	if got := shell("echo 'pwd' | sftp -b - " + options + users["a.test"] + "@127.0.0.1"); !strings.Contains(got, "/nyra/www/a.test") {
		t.Errorf("sftp: %s", got)
	}
	shell("mkdir -p " + dir + "/up && echo su > " + dir + "/up/caricato.txt && rsync -r -e 'ssh" + options + "' " + dir + "/up/ " + users["a.test"] + "@127.0.0.1:./ && test -f /nyra/www/a.test/caricato.txt")

	// dopo un riavvio la gabbia torna da sola
	shell("systemctl restart nyra-jail-" + users["a.test"] + ".service")
	expect("a.test", "pwd", "/nyra/www/a.test")

	// un'opzione nella chiave non passa
	public := shell("ssh-keygen -q -t ed25519 -N '' -C 'io@casa' -f " + dir + "/mia && cat " + dir + "/mia.pub")
	f.ok(t, "admin", "site.ssh.key.add", object{"domain": "a.test", "name": "mia", "publicKey": `command="id",no-pty ` + public})
	f.fails(t, "admin", "site.ssh.key.add", object{"domain": "a.test", "name": "mia", "publicKey": public}, "c'è già")
	f.fails(t, "admin", "site.ssh.key.add", object{"domain": "a.test", "name": "no", "publicKey": "ssh-ed25519 AAAA"}, "non è valida")
	if got := shell("cat /nyra/panel/ssh/" + users["a.test"] + "/authorized_keys"); strings.Contains(got, "command") || strings.Contains(got, "casa") {
		t.Errorf("options or comment were kept: %s", got)
	}
	shell("mv " + dir + "/a.test " + dir + "/tolta && mv " + dir + "/mia " + dir + "/a.test")
	expect("a.test", "pwd", "/nyra/www/a.test")

	// togliere una chiave chiude le sessioni, ma non l'app del sito
	open := exec.Command("bash", "-c", "ssh"+options+users["a.test"]+"@127.0.0.1 'nohup sleep 300 >/dev/null 2>&1 & sleep 300'")
	must(t, open.Start())
	time.Sleep(2 * time.Second)
	f.ok(t, "admin", "site.ssh.key.remove", object{"domain": "a.test", "fingerprint": fingerprint})
	if err := open.Wait(); err == nil {
		t.Error("the session should have been closed")
	}
	if got, _ := run("pgrep -u " + users["a.test"] + " sleep"); got != "" {
		t.Errorf("a background process survived: %s", got)
	}
	expect("a.test", "pwd", "/nyra/www/a.test")

	// salvare il sito non perde le chiavi, eliminarlo toglie tutto tranne i file
	f.ok(t, "admin", "site.update", object{"domain": "a.test", "kind": "static"})
	expect("a.test", "'php -r \"echo 1;\" 2>/dev/null'", "1")
	f.ok(t, "admin", "site.delete", object{"domain": "a.test"})
	denied("a.test", "id")
	shell("test -f /nyra/www/a.test/nuovo.txt && test ! -e /nyra/jail/" + users["a.test"] + " && test ! -e /nyra/panel/ssh/" + users["a.test"])
	if got := shell("getent passwd " + users["a.test"]); !strings.HasSuffix(got, "nologin") {
		t.Errorf("the shell was not removed: %s", got)
	}
	if got := shell("systemctl is-active nyra-" + users["b.test"] + ".service"); got != "active" {
		t.Errorf("the app of b.test is %s", got)
	}

	// senza più chiavi sshd torna com'era
	keys := info("b.test")["keys"].([]any)
	f.ok(t, "admin", "site.ssh.key.remove", object{"domain": "b.test", "fingerprint": keys[0].(object)["fingerprint"]})
	denied("b.test", "id")
	shell("test ! -e /etc/ssh/sshd_config.d/nyra-sites.conf && systemctl is-active ssh nyra-" + users["b.test"] + ".service")
	f.ok(t, "admin", "site.delete", object{"domain": "b.test", "deleteFiles": true})
	shell("test ! -e /nyra/www/b.test && test -f /nyra/www/a.test/nuovo.txt && test -x /usr/bin/env")
	if got := shell("grep -c /nyra/jail /proc/self/mountinfo || true"); got != "0" {
		t.Errorf("%s mounts are left", got)
	}
}
