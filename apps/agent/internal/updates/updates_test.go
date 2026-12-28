package updates

import (
	"os"
	"strings"
	"testing"
	"time"
)

type fake struct {
	simulated
	alive bool
}

func (f *fake) running() bool { return f.alive }

func TestParseSimulation(t *testing.T) {
	list, held := parseSimulation(`NOTE: This is only a simulation!
The following packages have been kept back:
  snapd
2 upgraded, 1 newly installed, 0 to remove and 3 not upgraded.
Inst curl [8.18.0-1] (8.18.0-2 Ubuntu:26.04/resolute-updates [amd64])
Inst linux-image-7 (7.0.0-60.60 Ubuntu:26.04/resolute-updates [amd64])
Inst libc6 [2.43-2] (2.43-3 Ubuntu:26.04/resolute-updates, Ubuntu:26.04/resolute-security [amd64]) [libc6:amd64 ]
Conf curl (8.18.0-2 Ubuntu:26.04/resolute-updates [amd64])
`)
	names := []string{}
	for _, item := range list {
		names = append(names, item.Name)
	}
	if got := strings.Join(names, " "); got != "libc6 curl linux-image-7" || held != 3 {
		t.Fatalf("got %s, held %d", got, held)
	}
	if !list[0].Security || list[1].Security || *list[0].Current != "2.43-2" || list[0].Next != "2.43-3" || list[2].Current != nil {
		t.Errorf("wrong details: %+v", list)
	}
	if list, _ := parseSimulation("Inst openssl [3.0-1] (3.0-2 Debian-Security:13/stable-security [amd64])\n"); len(list) != 1 || !list[0].Security {
		t.Errorf("Debian security updates: %+v", list)
	}
}

func TestRewrittenLines(t *testing.T) {
	got := cleanLog("a\n(Reading ... \r(Reading ... 5%\r(Reading ... 9 files)\r\nb ...\r\n")
	if got != "a\n(Reading ... 9 files)\nb ...\n" {
		t.Errorf("got %q", got)
	}
}

// Lo stato si ricava dai file: deve valere anche per un agent appena ripartito.
func TestLastAfterRestart(t *testing.T) {
	t.Setenv("NYRA_HOME", t.TempDir())
	b := &fake{}
	if job, _, err := last(b); job != nil || err != nil {
		t.Fatalf("nothing started yet: %v %v", job, err)
	}
	if err := os.MkdirAll(dir(), 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(name, content string) {
		if err := os.WriteFile(file(name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("job.json", `{"id":"A","kind":"install","startedAt":"`+stamp(time.Now())+`"}`)
	expect := func(state, failure string) {
		t.Helper()
		job, got, err := last(b)
		if err != nil || job.State != state || !strings.Contains(got, failure) || (failure == "") != (got == "") {
			t.Errorf("got %+v %q %v, want %s %q", job, got, err, state, failure)
		}
	}
	b.alive = true
	expect("running", "")
	b.alive = false
	expect("error", "interrotto")
	write("exit", "0\n")
	expect("success", "")
	write("exit", "100\n")
	expect("error", "codice 100")
}
