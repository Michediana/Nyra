package stack

import (
	"strings"
	"testing"
	"time"
)

func TestServiceProblems(t *testing.T) {
	open := func(port int) bool { return port == 80 }
	const up = time.Hour
	running := "ActiveState=active\nSubState=running\nActiveEnterTimestampMonotonic=60000000\n" // da 59 minuti
	for name, test := range map[string]struct {
		unit  string
		port  int
		state string
		want  string // parte del problema, vuota se non ce n'è
	}{
		"running":        {running + "NRestarts=0", 80, "active", ""},
		"no port":        {running, 0, "active", ""},
		"silent":         {running, 3306, "active", "porta 3306"},
		"old restart":    {running + "NRestarts=2", 80, "active", ""},
		"recent restart": {"ActiveState=active\nNRestarts=1\nActiveEnterTimestampMonotonic=3500000000", 80, "active", "ripartito"},
		"reloading":      {"ActiveState=reloading", 80, "active", ""},
		"stopped":        {"ActiveState=inactive\nSubState=dead\nResult=success", 80, "inactive", ""},
		"starting":       {"ActiveState=activating\nSubState=start", 80, "unknown", ""},
		"looping":        {"ActiveState=activating\nSubState=auto-restart\nResult=exit-code\nExecMainStatus=7", 80, "unknown", "codice 7"},
		"out of memory":  {"ActiveState=failed\nResult=oom-kill", 80, "failed", "memoria"},
		"missing":        {"", 80, "unknown", ""},
	} {
		unit := parseUnits("Id=x.service\n" + test.unit + "\n\nId=other.service\nActiveState=failed\n")["x.service"]
		if got := unit.state(); got != test.state {
			t.Errorf("%s: state %s, want %s", name, got, test.state)
		}
		got := unit.problem(test.port, up, open)
		if (got == "") != (test.want == "") || !strings.Contains(got, test.want) {
			t.Errorf("%s: problem %q, want %q", name, got, test.want)
		}
	}
}

func TestServiceHealth(t *testing.T) {
	any := func(int) bool { return true }
	unit := unitProperties{"ActiveState": "active", "MemoryCurrent": "1024", "ActiveEnterTimestampMonotonic": "1000000"}
	if got := unit.health(0, time.Minute, any); got.MemoryBytes == nil || *got.MemoryBytes != 1024 || got.StartedAt == nil {
		t.Errorf("unexpected health: %+v", got)
	}
	unit["MemoryCurrent"] = "18446744073709551615" // sconosciuta
	if got := unit.health(0, time.Minute, any); got.MemoryBytes != nil {
		t.Errorf("the memory is unknown: %d", *got.MemoryBytes)
	}
}

func TestParseListening(t *testing.T) {
	ports := map[int]bool{}
	parseListening(`  sl  local_address rem_address   st tx_queue
   0: 0100007F:0CEA 00000000:0000 0A 00000000:00000000
   1: 0100007F:1F90 0100007F:0CEA 01 00000000:00000000
`, ports)
	if len(ports) != 1 || !ports[3306] {
		t.Errorf("only 3306 is listening: %v", ports)
	}
}
