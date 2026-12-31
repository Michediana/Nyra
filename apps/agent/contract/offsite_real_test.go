package contract

import (
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// TestOffsiteReal perde un server e lo recupera dalle copie esterne. NYRA_TEST_OFFSITE
// è l'indirizzo di un servizio S3 vuoto con bucket "prova", chiave "chiave" e
// segreto "segretissima"; senza, usa OpenSSH, installandolo. Solo in una macchina
// usa e getta con systemd, come root.
func TestOffsiteReal(t *testing.T) {
	endpoint, enabled := os.LookupEnv("NYRA_TEST_OFFSITE")
	if !enabled {
		t.Skip("set NYRA_TEST_OFFSITE in a disposable machine")
	}
	shell := func(script string) string {
		t.Helper()
		out, err := exec.Command("sh", "-c", script).CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", script, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	f := startDocker(t)
	settings := object{"kind": "s3", "folder": "server1", "keep": 2, "endpoint": endpoint, "region": "us-east-1", "bucket": "prova",
		"accessKey": "chiave", "secretKey": "segretissima"}
	if endpoint == "" {
		shell(installTools("openssh-server", "openssh-server") + " >/dev/null 2>&1; systemctl restart ssh || systemctl restart sshd; useradd -m copie; echo 'copie:Pass word1' | chpasswd")
		settings = object{"kind": "sftp", "folder": "backup/server1", "keep": 2, "host": "127.0.0.1", "port": 22, "username": "copie",
			"auth": "password", "password": "Pass word1"}
		asked := f.ok(t, "admin", "db.backup.remote.set", settings).(object)
		fingerprint, _ := asked["hostKey"].(string)
		kind, sum, _ := strings.Cut(fingerprint, " ")
		if asked["saved"] != false || !strings.Contains(shell("ssh-keygen -lf /etc/ssh/ssh_host_"+strings.TrimPrefix(kind, "ssh-")+"_key.pub"), sum) {
			t.Fatalf("the host key should be shown for confirmation: %v", asked)
		}
		settings["hostKey"] = fingerprint
		f.copied(t, f.ok(t, "admin", "db.backup.remote.set", settings))
		// poi con la chiave di Nyra
		key := f.ok(t, "admin", "db.backup.remote.key", object{}).(object)["publicKey"].(string)
		settings["auth"] = "key"
		delete(settings, "password")
		f.fails(t, "admin", "db.backup.remote.set", settings, "rifiutato")
		shell("install -d -m 700 -o copie /home/copie/.ssh; echo '" + key + "' > /home/copie/.ssh/authorized_keys; chown copie /home/copie/.ssh/authorized_keys")
	}
	f.copied(t, f.ok(t, "admin", "db.backup.remote.set", settings))
	if mode := shell("stat -c '%a %U' /nyra/panel/backup-remote.json"); mode != "600 root" {
		t.Errorf("unexpected permissions: %s", mode)
	}

	const id = "mariadb@10.11"
	sql := func(script string) string {
		t.Helper()
		cmd := exec.Command("/nyra/server/mariadb/10.11/current/usr/bin/mariadb", "--no-defaults", "--socket=/run/nyra-mariadb-10.11/mariadb.sock", "-N")
		cmd.Stdin = strings.NewReader(script)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %s", script[:min(200, len(script))], out)
		}
		return strings.TrimSpace(string(out))
	}
	install := object{"app": "mariadb", "version": "10.11.8"}
	f.succeed(t, "stack.install", install)
	sql("CREATE DATABASE `perché no`; CREATE TABLE `perché no`.t (a INT, b LONGBLOB); INSERT INTO `perché no`.t VALUES (1, '')")
	// 80 MB che non si comprimono: con S3 si copiano a pezzi
	for range 8 {
		sql("SET max_statement_time=0; INSERT INTO `perché no`.t VALUES (2, RANDOM_BYTES(1024))" + strings.Repeat(",(2, REPEAT(RANDOM_BYTES(1024), 1))", 9999))
	}
	sum := sql("CHECKSUM TABLE `perché no`.t")
	f.succeed(t, "db.backup.create", object{"instanceId": id})
	var backup object
	for range 300 { // parte da sola
		if backup = f.backups(t)[0].(object); backup["remote"] == true {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if backup["remote"] != true || backup["sizeBytes"].(float64) < 70e6 {
		t.Fatalf("the backup was not copied: %v %v", backup, f.remote(t, "admin"))
	}

	// il server si perde: resta solo ciò che è fuori
	f.succeed(t, "stack.remove", object{"app": "mariadb", "series": "10.11", "deleteData": true})
	f.ok(t, "admin", "db.backup.remote.remove", object{})
	shell("rm -rf /nyra/backups /nyra/panel/backup-remote.json")
	if list := f.backups(t); len(list) != 0 {
		t.Fatalf("nothing should remain: %v", list)
	}
	f.copied(t, f.ok(t, "admin", "db.backup.remote.set", settings))
	f.succeed(t, "stack.install", install)
	if list := f.backups(t); len(list) != 1 || list[0].(object)["local"] != false {
		t.Fatalf("the copy should be listed: %v", list)
	}
	f.succeed(t, "db.backup.restore", object{"id": backup["id"], "instanceId": id})
	if got := sql("CHECKSUM TABLE `perché no`.t"); got != sum {
		t.Errorf("different data: %s, want %s", got, sum)
	}
	f.ok(t, "admin", "db.backup.delete", object{"id": backup["id"], "remote": true})
	if list := f.backups(t); len(list) != 0 {
		t.Errorf("the backup should be gone everywhere: %v", list)
	}
	if endpoint != "" {
		return
	}
	if left := shell("find /home/copie/backup -type f"); left != "" {
		t.Errorf("files left behind: %s", left)
	}

	// un server che si presenta con un'altra chiave non riceve niente
	shell("rm /etc/ssh/ssh_host_*; ssh-keygen -A; systemctl restart ssh")
	if job := f.copyJob(t, f.ok(t, "admin", "db.backup.remote.sync", object{})); job["state"] != "error" || !strings.Contains(job["error"].(string), "è cambiata") {
		t.Errorf("a different host key should be refused: %v", job)
	}
}
