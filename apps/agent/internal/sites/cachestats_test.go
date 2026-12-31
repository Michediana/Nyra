package sites

import (
	"strings"
	"testing"
)

func TestCacheStats(t *testing.T) {
	line := func(request, status, end string) string {
		return `1.1.1.1 - - [31/Dec/2026:10:00:00 +0000] "` + request + ` HTTP/1.1" ` + status + ` 5 "-" "x" ` + end + "\n"
	}
	log := line("GET /a", "200", "0.002 HIT:1:1::-") + line("GET /a", "200", "0.004 STALE:1:1::500") + line("GET /a", "200", "0.200 MISS:1:1::200") +
		line("GET /b", "200", "0.400 MISS:1:1:1:200") + line("GET /c", "404", "0.000 EXPIRED:1:1::404") +
		line("GET /a", "200", "0.1 -:1:::200") + line("GET /d", "200", "0.1 -:1:1::200") + line("POST /a", "200", "0.1 -:::1:502, 200") +
		line("GET /a.css", "200", "0.1 -:1:1::200") + line("GET /a", "301", "0.0 -:1:1::-") + line("GET /a", "200", "0.1")
	var l statsLine
	readHits(strings.NewReader(log), 0, int64(len(log)), func(h hit) { l.add(h) })
	want := cacheCounts{Hit: 2, Stale: 1, Miss: 1, Refused: 2, Visitor: 1, Uncovered: 1, Other: 1, HitMillis: 6, SiteMillis: 600}
	if l.Cache != want || l.Timed != 11 {
		t.Errorf("unexpected counts: %+v", l)
	}
	const day = int64(20000 * 86400)
	file := strings.NewReader(`{"t":1728000000,"r":9}
{"t":1728003600,"r":3,"cache":{"h":2,"m":1}}
`)
	total, points, err := cacheHistory(file, statsLine{At: day + 3*3600, Cache: want}, day+3*3600+20, 24*3600, 3600)
	if err != nil || total.Hit != 4 || total.total() != 11 || len(points) != 2 {
		t.Fatalf("unexpected history: %+v %+v %v", total, points, err)
	}
	if points[0] != (cachePoint{day + 3600, 2, 1}) || points[1] != (cachePoint{At: day + 7200}) {
		t.Errorf("unexpected points: %+v", points)
	}
	if _, points, _ = cacheHistory(nil, statsLine{At: day, Cache: want}, day+20, 24*3600, 3600); len(points) != 1 || points[0].Site != 6 {
		t.Errorf("unexpected first point: %+v", points)
	}
}
