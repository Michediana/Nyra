package contract

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// TestSiteFTPSReal entra in FTPS con curl. Come TestSiteSFTPReal, e in più
// installa vsftpd, che alla fine resta installato ma spento.
func TestSiteFTPSReal(t *testing.T) {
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
	const domain, root = "ftps-prova.test", "/nyra/www/ftps-prova.test"
	const password = "una-password-di-prova-lunga"
	shell("test ! -e " + root + " && test ! -e /etc/systemd/system/nyra-ftps.service && command -v curl openssl")
	const firewallRules = "if command -v ufw >/dev/null; then ufw show added; elif command -v firewall-offline-cmd >/dev/null; then firewall-offline-cmd --list-ports; fi"
	rules, _ := run(firewallRules)

	f.ok(t, "admin", "site.create", object{"domain": domain, "kind": "static"})
	t.Cleanup(func() {
		f.call(t, "admin", "site.delete", object{"domain": domain, "deleteFiles": true})
	})
	shell("mkdir " + root + "/immagini && echo ciao > " + root + "/immagini/a.txt && echo x > " + root + "/.htaccess && ln -s /etc " + root + "/etc && chown -hR --reference=" + root + " " + root)
	siteUser := shell("stat -c %U " + root)

	info := func() object {
		t.Helper()
		return f.ok(t, "viewer", "site.sftp.list", object{"domain": domain}).(object)["ftps"].(object)
	}
	account := func(username string, extra object) object {
		payload := object{"domain": domain, "username": username, "folder": "", "ftps": true, "password": password}
		for key, value := range extra {
			payload[key] = value
		}
		return payload
	}
	if info()["installed"] != true {
		f.fails(t, "admin", "site.sftp.create", account("provaftps1", nil), "non è installato")
		job := f.ok(t, "admin", "site.ftps.install", object{}).(object)
		if done := f.waitJob(t, "site.job", job["jobId"]); done["state"] != "success" {
			t.Fatalf("install: %v\n%s", done["error"], done["log"])
		}
	}
	// il server del pacchetto, in chiaro, non deve essere mai partito
	if out, _ := run("systemctl is-active vsftpd; systemctl is-enabled vsftpd; journalctl -q -u vsftpd | grep -c Started"); out != "inactive\nmasked\n0" {
		t.Errorf("the packaged service: %q", out)
	}
	if got := info(); got["installed"] != true || got["active"] != false {
		t.Errorf("unexpected state: %v", got)
	}

	curl := func(user, options string) (string, error) {
		return run("curl -sS -k --max-time 20 --ssl-reqd -u '" + user + ":" + password + "' " + options)
	}
	const url = "ftp://127.0.0.1"

	f.fails(t, "admin", "site.sftp.create", account("provaftps1", object{"password": nil, "generateKey": true}), "solo con una password")
	f.ok(t, "admin", "site.sftp.create", account("provaftps1", nil))
	f.ok(t, "admin", "site.sftp.create", account("provaftps2", object{"ftps": false}))
	if got := info(); got["active"] != true || got["warning"] != nil || got["certificate"] != nil {
		t.Errorf("unexpected state: %v", got)
	}
	if out, _ := run(firewallRules); rules != "" && !strings.Contains(out, "21/tcp") {
		t.Errorf("the firewall was not opened: %s", out)
	}
	if got, want := info()["fingerprint"], strings.ToLower(shell("openssl s_client -starttls ftp -connect 127.0.0.1:21 </dev/null 2>/dev/null | openssl x509 -noout -fingerprint -sha256 | cut -d= -f2")); got != want {
		t.Errorf("fingerprint %v, the server has %s", got, want)
	}

	if out, err := curl("provaftps1", url+"/"); err != nil || !strings.Contains(out, "immagini") {
		t.Errorf("starting folder: %q %v", out, err)
	}
	if out, err := curl("provaftps1", url+"//"); err != nil || strings.Count(out, "\n") != 0 || !strings.HasSuffix(out, " www") {
		t.Errorf("root of the jail: %q %v", out, err)
	}
	if out, err := curl("provaftps1", url+"//www/"); err != nil || !strings.Contains(out, ".htaccess") || !strings.Contains(out, "immagini") {
		t.Errorf("list: %q %v", out, err)
	}
	if out, err := curl("provaftps1", url+"//www/immagini/a.txt"); err != nil || out != "ciao" {
		t.Errorf("download: %q %v", out, err)
	}
	shell("head -c 30000000 /dev/urandom > /tmp/ftps-prova.bin")
	defer os.Remove("/tmp/ftps-prova.bin")
	if out, err := curl("provaftps1", "-T /tmp/ftps-prova.bin "+url+"//www/su.bin"); err != nil {
		t.Errorf("upload: %q %v", out, err)
	}
	shell("cmp /tmp/ftps-prova.bin " + root + "/su.bin")
	if got := shell("stat -c '%U %a' " + root + "/su.bin"); got != siteUser+" 644" {
		t.Errorf("unexpected owner: %s", got)
	}
	for what, options := range map[string]string{
		"a symlink leads outside":  url + "//www/etc/passwd",
		"the parent is reachable":  "--path-as-is " + url + "/../../../etc/passwd",
		"the jail root is written": "-T /tmp/ftps-prova.bin " + url + "//fuori.bin",
	} {
		if out, err := curl("provaftps1", options); err == nil {
			t.Errorf("%s: %.200s", what, out)
		}
	}

	// senza TLS non si passa, nemmeno col nome utente o per i soli dati
	if out, err := run("curl -sS --max-time 20 -u 'provaftps1:" + password + "' " + url + "//www/"); err == nil {
		t.Errorf("plain FTP works: %s", out)
	}
	if out, err := run("curl -sS -k --max-time 20 --ftp-ssl-control -u 'provaftps1:" + password + "' " + url + "//www/"); err == nil {
		t.Errorf("plain data connections work: %s", out)
	}
	for _, version := range []string{"-tls1", "-tls1_1"} {
		if out, err := run("openssl s_client " + version + " -cipher 'ALL:@SECLEVEL=0' -starttls ftp -connect 127.0.0.1:21 </dev/null"); err == nil {
			t.Errorf("%s is accepted: %.300s", version, out)
		}
	}
	// su RHEL il TLS 1.3 è spento: vsftpd perderebbe la fine dei file
	for version, accepted := range map[string]bool{"-tls1_2": true, "-tls1_3": !onRHEL()} {
		if out, err := run("openssl s_client " + version + " -starttls ftp -connect 127.0.0.1:21 </dev/null"); (err == nil) != accepted {
			t.Errorf("%s accepted: %v, want %v: %.300s", version, err == nil, accepted, out)
		}
	}

	// chi non ha FTPS non entra: né un altro account, né gli utenti del server
	refused := func(user string) {
		t.Helper()
		if out, err := curl(user, url+"/"); err == nil {
			t.Errorf("%s should not be able to enter: %s", user, out)
		}
	}
	refused("provaftps2")
	refused(siteUser)
	shell("useradd --no-create-home --shell /bin/bash provaftps-os && echo 'provaftps-os:" + password + "' | chpasswd")
	t.Cleanup(func() { run("userdel provaftps-os") })
	refused("provaftps-os")
	refused("anonymous")

	// sospendere chiude anche un trasferimento in corso
	update := func(username string, enabled, ftps bool) {
		t.Helper()
		f.ok(t, "admin", "site.sftp.update", object{"domain": domain, "username": username, "folder": "", "enabled": enabled, "ftps": ftps})
	}
	open := exec.Command("bash", "-c", "curl -sS -k --ssl-reqd --limit-rate 100k -o /dev/null -u 'provaftps1:"+password+"' "+url+"//www/su.bin")
	must(t, open.Start())
	shell("sleep 2")
	update("provaftps1", false, true)
	if err := open.Wait(); err == nil {
		t.Error("the transfer was not interrupted")
	}
	refused("provaftps1")
	update("provaftps1", true, true)
	if out, err := curl("provaftps1", url+"//www/immagini/a.txt"); err != nil || out != "ciao" {
		t.Errorf("after resuming: %q %v", out, err)
	}
	f.fails(t, "admin", "site.sftp.update", object{"domain": domain, "username": "provaftps1", "folder": "", "enabled": true, "ftps": true, "generateKey": true}, "solo con una password")

	// il certificato di un sito, e di nuovo quello di Nyra quando il sito lo perde
	shell("openssl req -x509 -newkey rsa:2048 -nodes -days 30 -subj /CN=" + domain + " -keyout /tmp/ftps-prova.key -out /tmp/ftps-prova.crt 2>/dev/null")
	t.Cleanup(func() { run("rm -f /tmp/ftps-prova.key /tmp/ftps-prova.crt") })
	subject := func() string {
		return shell("openssl s_client -starttls ftp -connect 127.0.0.1:21 </dev/null 2>/dev/null | openssl x509 -noout -subject")
	}
	f.fails(t, "admin", "site.ftps.certificate", object{"domain": domain}, "non ha un certificato")
	f.ok(t, "admin", "site.update", object{"domain": domain, "kind": "static", "ssl": object{"mode": "manual", "certPath": "/tmp/ftps-prova.crt", "keyPath": "/tmp/ftps-prova.key", "redirectHttp": false, "letsencryptEmail": nil}})
	f.ok(t, "admin", "site.ftps.certificate", object{"domain": domain})
	if got := subject(); !strings.Contains(got, domain) || info()["certificate"] != domain {
		t.Errorf("unexpected certificate: %s", got)
	}
	if out, err := run("curl -sS --cacert /tmp/ftps-prova.crt --resolve " + domain + ":21:127.0.0.1 --ssl-reqd -u 'provaftps1:" + password + "' ftp://" + domain + "//www/immagini/a.txt"); err != nil || out != "ciao" {
		t.Errorf("with a trusted certificate: %q %v", out, err)
	}
	f.ok(t, "admin", "site.update", object{"domain": domain, "kind": "static"})
	if got := subject(); !strings.Contains(got, "Nyra FTPS") {
		t.Errorf("unexpected certificate: %s", got)
	}

	// senza più account il server si spegne e il firewall torna com'era
	update("provaftps1", true, false)
	if out, _ := run("systemctl is-active nyra-ftps; ls /etc/systemd/system/nyra-ftps.service /etc/pam.d/nyra-ftps 2>/dev/null; ss -Hltn 'sport = :21'"); out != "inactive" {
		t.Errorf("the server is still there: %s", out)
	}
	if out, _ := run(firewallRules); out != rules {
		t.Errorf("the firewall rules changed: %s", out)
	}
	update("provaftps2", true, true)
	if out, err := curl("provaftps2", url+"//www/immagini/a.txt"); err != nil || out != "ciao" {
		t.Errorf("the server did not start again: %q %v", out, err)
	}
	f.ok(t, "admin", "site.delete", object{"domain": domain, "deleteFiles": true})
	if out, _ := run("systemctl is-active nyra-ftps; getent group nyra-ftps | cut -d: -f4; ls -d /nyra/jail/provaftps* 2>/dev/null"); out != "inactive" {
		t.Errorf("leftovers: %q", out)
	}
	if out, _ := run(firewallRules); out != rules {
		t.Errorf("the firewall rules changed: %s", out)
	}
}
