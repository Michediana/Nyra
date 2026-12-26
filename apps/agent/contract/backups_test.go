package contract

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func (f filesystem) backups(t *testing.T) []any {
	t.Helper()
	return f.ok(t, "viewer", "db.backup.list", object{}).(object)["backups"].([]any)
}

func TestBackupsSimulated(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	// una pianificazione già scaduta parte da sola
	must(t, os.MkdirAll(filepath.Join(home, "panel"), 0o755))
	due, _ := json.Marshal([]object{{"instanceId": "mariadb@10.11", "enabled": true, "hour": 3, "keep": 2,
		"since": time.Now().AddDate(0, 0, -3)}})
	must(t, os.WriteFile(filepath.Join(home, "panel", "backups.json"), due, 0o600))
	f := filesystem{start(t, "NYRA_PKG_SIMULATE=1", "NYRA_HOME="+home), "\x00"}

	var schedule object
	for range 200 {
		schedule = f.ok(t, "viewer", "db.backup.list", object{}).(object)["schedules"].([]any)[0].(object)
		if schedule["lastSuccess"] != nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if list := f.backups(t); len(list) != 2 || list[0].(object)["origin"] != "scheduled" || schedule["lastSuccess"] == nil {
		t.Fatalf("the scheduled backup should have run: %v %v", schedule, list)
	}

	const id = "mariadb@10.11"
	f.fails(t, "viewer", "db.backup.create", object{"instanceId": id}, "requires the operator role")
	f.fails(t, "operator", "db.backup.create", object{"instanceId": "mysql@8.4"}, "non è installato")
	f.fails(t, "operator", "db.backup.create", object{"instanceId": "nginx@1.30"}, "invalid request")
	f.fails(t, "operator", "db.backup.create", object{"instanceId": id, "database": "mysql"}, "non esiste")
	f.fails(t, "operator", "db.backup.create", object{"instanceId": id, "database": "--all"}, "non esiste")
	f.succeed(t, "db.backup.create", object{"instanceId": id, "database": "negozio"})
	backup := f.backups(t)[0].(object)
	if backup["database"] != "negozio" || backup["origin"] != "manual" || backup["instanceId"] != id {
		t.Fatalf("unexpected backup: %v", backup)
	}

	read := object{"id": backup["id"]}
	f.fails(t, "operator", "db.backup.read", read, "requires the admin role")
	f.fails(t, "admin", "db.backup.read", object{"id": id + "/../../../panel/backups.json"}, "non trovato")
	chunk := f.ok(t, "admin", "db.backup.read", read).(object)
	content, err := base64.StdEncoding.DecodeString(chunk["contentBase64"].(string))
	must(t, err)
	if float64(len(content)) != chunk["sizeBytes"] || chunk["sizeBytes"] != backup["sizeBytes"] {
		t.Errorf("unexpected size: %v", chunk)
	}
	reader, err := gzip.NewReader(bytes.NewReader(content))
	must(t, err)
	if text, _ := io.ReadAll(reader); !strings.Contains(string(text), "negozio") {
		t.Errorf("unexpected content: %s", text)
	}
	if rest := f.ok(t, "admin", "db.backup.read", object{"id": backup["id"], "offset": len(content)}).(object); rest["contentBase64"] != "" {
		t.Errorf("nothing should remain: %v", rest)
	}

	// il ripristino salva prima ciò che sostituisce
	f.fails(t, "operator", "db.backup.restore", object{"id": backup["id"], "instanceId": id}, "requires the admin role")
	f.succeed(t, "db.backup.restore", object{"id": backup["id"], "instanceId": id})
	if got := f.backups(t); len(got) != 4 || find(object{"b": got}, "b", "origin", "restore")["database"] != "negozio" {
		t.Errorf("the previous data should be saved: %v", got)
	}
	f.succeed(t, "stack.install", object{"app": "mysql", "version": "8.4.13"})
	f.fails(t, "admin", "db.backup.restore", object{"id": backup["id"], "instanceId": "mysql@8.4"}, "altro tipo")

	// un file danneggiato non arriva a toccare i dati
	path := filepath.Join(home, "backups", "mariadb", "10.11", filepath.Base(backup["id"].(string)))
	must(t, os.WriteFile(path, content[:len(content)-6], 0o600))
	started := f.ok(t, "admin", "db.backup.restore", object{"id": backup["id"], "instanceId": id}).(object)
	if job := f.waitJob(t, "stack.job", started["jobId"]); job["state"] != "error" || !strings.Contains(job["error"].(string), "danneggiato") ||
		strings.Contains(job["log"].(string), "ripristino") {
		t.Errorf("a damaged backup should be refused: %v", job)
	}
	f.ok(t, "admin", "db.backup.delete", object{"id": backup["id"]})
	f.fails(t, "admin", "db.backup.delete", object{"id": backup["id"]}, "non trovato")

	plan := object{"instanceId": id, "enabled": false, "hour": 4, "keep": 5}
	f.fails(t, "operator", "db.backup.schedule", plan, "requires the admin role")
	f.fails(t, "admin", "db.backup.schedule", object{"instanceId": id, "enabled": true, "hour": 24, "keep": 5}, "invalid request")
	f.ok(t, "admin", "db.backup.schedule", plan)
	schedules := f.ok(t, "viewer", "db.backup.list", object{}).(object)["schedules"].([]any)
	if s := schedules[0].(object); len(schedules) != 1 || s["enabled"] != false || s["hour"] != 4.0 || s["keep"] != 5.0 {
		t.Errorf("unexpected schedules: %v", schedules)
	}
}
