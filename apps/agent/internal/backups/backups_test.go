package backups

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestScheduleDue(t *testing.T) {
	at := func(text string) time.Time {
		value, err := time.ParseInLocation("2006-01-02 15:04", text, time.Local)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	pointer := func(text string) *time.Time {
		if text == "" {
			return nil
		}
		value := at(text)
		return &value
	}
	for name, c := range map[string]struct {
		since, success, attempt, now string
		want                         bool
	}{
		"attivata nel pomeriggio":  {"2026-05-10 15:00", "", "", "2026-05-10 15:01", false},
		"la notte dopo":            {"2026-05-10 15:00", "", "", "2026-05-11 03:00", true},
		"già fatto oggi":           {"2026-05-01 00:00", "2026-05-11 03:01", "2026-05-11 03:01", "2026-05-11 20:00", false},
		"server spento di notte":   {"2026-05-01 00:00", "2026-05-10 03:01", "2026-05-10 03:01", "2026-05-11 09:00", true},
		"prima dell'ora":           {"2026-05-01 00:00", "2026-05-10 03:01", "2026-05-10 03:01", "2026-05-11 02:59", false},
		"appena fallito":           {"2026-05-01 00:00", "2026-05-10 03:01", "2026-05-11 03:01", "2026-05-11 03:30", false},
		"fallito da un'ora":        {"2026-05-01 00:00", "2026-05-10 03:01", "2026-05-11 03:01", "2026-05-11 04:02", true},
		"il primo del mese":        {"2026-05-01 00:00", "2026-05-31 03:01", "", "2026-06-01 02:00", false},
		"saltato a cavallo d'anno": {"2026-05-01 00:00", "2026-12-30 03:01", "", "2027-01-01 02:00", true},
	} {
		s := schedule{Enabled: true, Hour: 3, Since: at(c.since), LastSuccess: pointer(c.success), LastAttempt: pointer(c.attempt)}
		if got := s.due(at(c.now)); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
		s.Enabled = false
		if s.due(at(c.now)) {
			t.Errorf("%s: disattivata, non deve partire", name)
		}
	}
}

func TestStore(t *testing.T) {
	t.Setenv("NYRA_HOME", t.TempDir())
	strange := "../è/50%_a b"
	path, err := place("mysql", "8.4", manual, strange)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(path) != filepath.Join(root(), "mysql", "8.4") {
		t.Fatalf("fuori dalla cartella: %s", path)
	}
	write := func(path string) {
		t.Helper()
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(path)
	folder := filepath.Dir(path)
	for _, name := range []string{
		"20260101T030000Z_scheduled_a.sql.gz", "20260102T030000Z_scheduled_a.sql.gz", "20260103T030000Z_scheduled_a.sql.gz",
		"20260101T030000Z_manual_a.sql.gz", "20260101T030000Z_scheduled_vecchio.sql.gz",
		"altro.gz", "20260101T030000Z_scheduled_b.sql.gz.partial",
	} {
		write(filepath.Join(folder, name))
	}
	list, err := all()
	if err != nil || len(list) != 6 {
		t.Fatalf("%v %v", list, err)
	}
	if first := list[0]; *first.Database != strange || first.InstanceID != "mysql@8.4" || first.Origin != manual {
		t.Errorf("%+v", first)
	}
	if b, err := lookup(list[0].ID); err != nil || b.path != path {
		t.Errorf("%v %v", b, err)
	}
	for _, id := range []string{"mysql@8.4/altro.gz", "mysql@8.4/../../panel/backups.json", ""} {
		if _, err := lookup(id); err == nil {
			t.Errorf("%q non è un backup", id)
		}
	}
	removed, err := prune("mysql@8.4", []string{"a"}, 2)
	if err != nil || strings.Join(removed, ",") != "20260101T030000Z_scheduled_a.sql.gz" {
		t.Errorf("%v %v", removed, err)
	}
	removePartial()
	if entries, _ := os.ReadDir(folder); len(entries) != 6 {
		t.Errorf("restano %d file", len(entries))
	}
}

func TestReconcile(t *testing.T) {
	item := func(name string, size int64, local bool) backup {
		b := parse("mariadb", "11.4", name, size)
		if b == nil {
			t.Fatalf("nome non riconosciuto: %s", name)
		}
		b.Local, b.Remote = local, !local
		return *b
	}
	local := []backup{
		item("20260505T030000Z_scheduled_a.sql.gz", 1, true),
		item("20260504T030000Z_scheduled_a.sql.gz", 1, true),
		item("20260504T030000Z_scheduled_b.sql.gz", 1, true),
		item("20260101T030000Z_manual_a.sql.gz", 1, true),
		item("20260102T030000Z_manual_a.sql.gz", 7, true),
	}
	outside := []backup{
		item("20260504T030000Z_scheduled_a.sql.gz", 1, false),
		item("20260503T030000Z_scheduled_a.sql.gz", 1, false),
		item("20260502T030000Z_scheduled_a.sql.gz", 1, false),
		item("20260401T030000Z_scheduled_eliminato.sql.gz", 1, false),
		item("20260101T040000Z_manual_a.sql.gz", 1, false),
		item("20260102T030000Z_manual_a.sql.gz", 6, false), // dimensione diversa: si ricopia
	}
	names := func(list []backup) string {
		out := []string{}
		for _, b := range list {
			out = append(out, strings.TrimSuffix(filepath.Base(b.path), ".sql.gz"))
		}
		return strings.Join(out, " ")
	}
	for keep, want := range map[int][2]string{
		0: {"20260505T030000Z_scheduled_a 20260504T030000Z_scheduled_b 20260102T030000Z_manual_a 20260101T030000Z_manual_a", ""},
		3: {"20260505T030000Z_scheduled_a 20260504T030000Z_scheduled_b 20260102T030000Z_manual_a 20260101T030000Z_manual_a", "20260502T030000Z_scheduled_a"},
		1: {"20260505T030000Z_scheduled_a 20260504T030000Z_scheduled_b 20260102T030000Z_manual_a 20260101T030000Z_manual_a",
			"20260504T030000Z_scheduled_a 20260503T030000Z_scheduled_a 20260502T030000Z_scheduled_a"},
	} {
		upload, remove := reconcile(local, outside, keep)
		if got := [2]string{names(upload), names(remove)}; got != want {
			t.Errorf("keep %d: %q", keep, got)
		}
	}
	// non si ricopia ciò che verrebbe subito eliminato
	if upload, remove := reconcile(local[:2], nil, 1); names(upload) != "20260505T030000Z_scheduled_a" || len(remove) != 0 {
		t.Errorf("%q %q", names(upload), names(remove))
	}
}

// I nomi arrivano da fuori: non devono uscire dalla cartella dei backup.
func TestRemoteNames(t *testing.T) {
	const good = "20260505T030000Z_manual_a.sql.gz"
	files := map[string]int64{"mariadb/11.4/" + good: 1}
	for _, bad := range []string{good, "x/11.4/" + good, "mariadb/../" + good, "mariadb/11.4/../" + good, "/mariadb/11.4/" + good,
		"mariadb/11.4/altro.txt", `mariadb/11.4/20260505T030000Z_manual_a\..\..\b.sql.gz`, "mariadb/11.4/20260505T030000Z_manual_a/b.sql.gz"} {
		files[bad] = 1
	}
	if got := remoteBackups(files); len(got) != 1 || got[0].remoteName() != "mariadb/11.4/"+good {
		t.Errorf("%+v", got)
	}
}

// I nomi letti fuori dal server diventano percorsi: solo quelli previsti.
func TestRemoteSources(t *testing.T) {
	list := remoteBackups(map[string]int64{
		"files/shop.example/20260101T030000Z_manual.tar.gz":   1,
		"mysql/8.4/20260101T030000Z_manual_a.sql.gz":          1,
		"files/../20260101T030000Z_manual.tar.gz":             1,
		"files/a..b/20260101T030000Z_manual.tar.gz":           1,
		"mysql/shop.example/20260101T030000Z_manual_a.sql.gz": 1,
		"altro/8.4/20260101T030000Z_manual_a.sql.gz":          1,
		"files/a.test/x/20260101T030000Z_manual.tar.gz":       1,
	})
	sortBackups(list)
	if len(list) != 2 || list[0].ID != "files@shop.example/20260101T030000Z_manual.tar.gz" || list[1].Engine != "mysql" {
		t.Errorf("%+v", list)
	}
}
