package sites

import (
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestCronSchedule(t *testing.T) {
	from := time.Date(2026, 12, 31, 10, 7, 30, 0, time.UTC) // un giovedì
	for text, want := range map[string]struct{ calendars, next string }{
		"* * * * *":            {"*-*-* *:*:00", "2026-12-31 10:08"},
		"*/15 * * * *":         {"*-*-* *:0,15,30,45:00", "2026-12-31 10:15"},
		"30 3 * * *":           {"*-*-* 3:30:00", "2027-01-01 03:30"},
		"0 9-17/4 * * mon-fri": {"mon,tue,wed,thu,fri *-*-* 9,13,17:0:00", "2026-12-31 13:00"},
		"0 0 * * 7":            {"sun *-*-* 0:0:00", "2027-01-03 00:00"},
		"0 0 * * 5-7":          {"sun,fri,sat *-*-* 0:0:00", "2027-01-01 00:00"},
		"0 0 1 * *":            {"*-*-1 0:0:00", "2027-01-01 00:00"},
		"0 0 29 feb *":         {"*-2-29 0:0:00", "2028-02-29 00:00"},
		// giorno del mese e della settimana insieme: basta uno dei due
		"0 0 15 * 1":   {"*-*-15 0:0:00|mon *-*-* 0:0:00", "2027-01-04 00:00"},
		"0 0 */10 * 1": {"mon *-*-1,11,21,31 0:0:00", "2027-01-11 00:00"},
		"5/20 * * * *": {"*-*-* *:5,25,45:00", "2026-12-31 10:25"},
		"@weekly":      {"sun *-*-* 0:0:00", "2027-01-03 00:00"},
	} {
		s, err := parseCron(text)
		if err != nil {
			t.Errorf("%s: %v", text, err)
			continue
		}
		if got := strings.Join(s.calendars(), "|"); got != want.calendars {
			t.Errorf("%s: %s, want %s", text, got, want.calendars)
		}
		if got := s.next(from).Format("2006-01-02 15:04"); got != want.next {
			t.Errorf("%s: next %s, want %s", text, got, want.next)
		}
	}
	for _, text := range []string{"", "* * * *", "* * * * * *", "60 * * * *", "* 24 * * *", "* * 0 * *", "* * * 13 *", "* * * * 8",
		"5-1 * * * *", "*/0 * * * *", "a * * * *", "1, * * * *", "0 0 30 2 *", "@reboot", "* * * * mon-"} {
		if _, err := parseCron(text); err == nil {
			t.Errorf("%q should be refused", text)
		}
	}
}

func TestCronLast(t *testing.T) {
	for content, want := range map[string][3]string{
		"1700000000\n":                          {"2023-11-14T22:13:20.000Z", "", ""},
		"1700000000\nsuccess 0 1700000005\n":    {"2023-11-14T22:13:20.000Z", "2023-11-14T22:13:25.000Z", ""},
		"1700000000\nexit-code 3 1700000005\n":  {"2023-11-14T22:13:20.000Z", "2023-11-14T22:13:25.000Z", "3"},
		"1700000000\ntimeout TERM 1700000005\n": {"2023-11-14T22:13:20.000Z", "2023-11-14T22:13:25.000Z", "timeout"},
		"":                                      {},
	} {
		var s cronStatus
		s.readLast(content)
		text := func(value *string) string {
			if value == nil {
				return ""
			}
			return *value
		}
		if got := [3]string{text(s.LastStarted), text(s.LastEnded), s.LastError}; got != want {
			t.Errorf("%q: %v, want %v", content, got, want)
		}
	}
}

func TestStats(t *testing.T) {
	now := time.Now()
	stamp := now.Add(-10 * time.Second).Format("02/Jan/2006:15:04:05 -0700")
	lines := `1.2.3.4 - - [` + stamp + `] "GET /a?x=1 HTTP/1.1" 200 100 "-" "curl \x22x\x22" 0.250
1.2.3.4 - me [x [` + stamp + `] "GET /a HTTP/2.0" 503 50 "-" "curl" 0.750
::1 - - [` + stamp + `] "\x16\x03" 400 0 "-" "-"
rotto
9.9.9.9 - - [` + stamp + `] "GET /` + strings.Repeat("b", 70<<10) + ` HTTP/1.1" 200 1 "-" "-" 0.1
5.6.7.8 - - [` + stamp + `] "GET /meta`
	s := siteStats{live: &liveStats{traffic: map[int64]*trafficPoint{}, minutes: map[int64]*liveMinute{}}}
	file := strings.NewReader(lines)
	end := readHits(file, 0, file.Size(), func(h hit) { s.line.add(h); s.live.add(h) })
	if want := int64(strings.LastIndex(lines, "\n") + 1); end != want {
		t.Errorf("stopped at %d, want %d", end, want)
	}
	if l := s.line; l.Requests != 3 || l.Bytes != 150 || l.Client != 1 || l.Server != 1 || l.Timed != 2 || l.Millis != 1000 {
		t.Errorf("unexpected line: %+v", l)
	}
	live := s.live.result(now.Unix())
	if live.Requests != 3 || *live.Average != 500 || len(live.Traffic) != liveWindow/liveStep || len(live.Statuses) != 3 {
		t.Errorf("unexpected totals: %+v", live)
	}
	if p := live.Pages; len(p) != 2 || p[1].Name != "/a" && p[0].Name != "/a" {
		t.Errorf("unexpected pages: %+v", p)
	}
	if v := live.Visitors; len(v) != 2 || v[0].Name != "1.2.3.4" || v[0].Requests != 2 {
		t.Errorf("unexpected visitors: %+v", v)
	}
	sum := 0
	for _, point := range live.Traffic {
		sum += point.Requests
	}
	if sum != 3 {
		t.Errorf("the chart has %d requests", sum)
	}
}

func TestStatsHistory(t *testing.T) {
	const day = int64(20000 * 86400)
	file := strings.NewReader(`{"t":1728000000,"r":10,"ms":100,"n":10,"cpu":60,"mem":300,"php":2}
{"t":1728000300,"r":5,"cpu":60,"mem":300,"php":4,"lim":15}
{"t":17280
{"t":1728003600,"r":1}
`)
	points, err := history(file, day+3600+600+20, 24*3600, 3600, 2)
	if err != nil || len(points) != 2 {
		t.Fatalf("%v %+v", err, points)
	}
	if p := points[0]; p.At != day || p.Requests != 15 || *p.Average != 10 || p.CPU != 1.67 || p.Memory != 50 || p.PHP != 4 || p.Limited != 15 {
		t.Errorf("unexpected first point: %+v", p)
	}
	if p := points[1]; p.Requests != 1 || p.Average != nil {
		t.Errorf("unexpected last point: %+v", p)
	}
	if !slices.IsSortedFunc(points, func(a, b historyPoint) int { return int(a.At - b.At) }) {
		t.Error("points out of order")
	}
}

func TestWaitsForRequest(t *testing.T) {
	if runtime.GOARCH != "amd64" {
		t.Skip("syscall numbers of amd64")
	}
	for _, c := range []struct {
		fpm  bool
		call string
		idle bool
	}{
		{true, "43 0x0 0x7ffc 0x7ffc 0x0\n", true}, // accept
		{true, "7 0x7ffc 0x1 0x5265c00\n", false},  // poll on a database
		{true, "running\n", false},                 //
		{false, "270 0x5 0x7fff 0x0 0x0\n", true},  // pselect6
		{false, "230 0x0 0x0 0x7fff 0x0\n", false}, // sleep
	} {
		if got := waitsForRequest(c.fpm, c.call); got != c.idle {
			t.Errorf("waitsForRequest(%v, %q) = %v", c.fpm, c.call, got)
		}
	}
}
