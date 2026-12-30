package memory

import (
	"testing"

	"nyra/agent/internal/sites"
	"nyra/agent/internal/stack"
	"nyra/agent/internal/system"
)

func server(cache string, processes int) []*item {
	db := &item{ID: "mysql@8.4", App: "mysql", Running: true, values: map[string]string{"cache": cache, "connections": "151"}}
	size := map[string]float64{"128": 128, "4096": 4096}[cache]
	db.add(stack.MemoryPart{Label: "cache dei dati", Steady: size, Peak: size})
	db.add(stack.MemoryPart{Label: "151 connessioni", Steady: 20, Peak: 302})
	php := &item{ID: "php@8.5", App: "php", Running: true, values: map[string]string{"memory": "128"}}
	php.site(sites.Load{Domain: "a.it", App: "php", Processes: processes}, php.values)
	return []*item{db, php}
}

func TestLevels(t *testing.T) {
	info := system.MemoryInfo{Total: 2048 * mb, Available: 1848 * mb}
	find := func(r result, key string) *suggestion {
		for i := range r.Suggestions {
			if r.Suggestions[i].Key == key {
				return &r.Suggestions[i]
			}
		}
		return nil
	}
	if r := summarize(server("128", 5), info); r.Level != "ok" || len(r.Suggestions) != 0 || r.Other != 200*mb {
		t.Errorf("unexpected: %+v", r)
	}
	r := summarize(server("128", 20), info)
	if r.Level != "tight" || find(r, "cache") != nil {
		t.Fatalf("unexpected: %+v", r)
	}
	if s := find(r, "connections"); s == nil || s.Value != "50" || s.Current != "151" {
		t.Errorf("unexpected: %+v", s)
	}
	// con i valori proposti deve bastare
	s := find(r, "processes")
	if s == nil || *s.Domain != "a.it" || s.Current != "20" || s.Value != "11" {
		t.Errorf("unexpected: %+v", s)
	}
	r = summarize(server("4096", 1), info)
	if s := find(r, "cache"); r.Level != "over" || s == nil || s.Value != "1504" {
		t.Errorf("unexpected: %+v %+v", r, s)
	}
	stopped := server("4096", 1)
	stopped[0].Running = false
	if r := summarize(stopped, info); r.Level != "ok" {
		t.Errorf("a stopped service uses no memory: %+v", r)
	}
}

func TestCeiling(t *testing.T) {
	for _, test := range []struct {
		sizes        []float64
		budget, want float64
	}{{[]float64{5000, 1000}, 3000, 2000}, {[]float64{5000, 1000}, 1000, 500}, {[]float64{100}, -5, 0}} {
		if got := ceiling(test.sizes, test.budget); got != test.want {
			t.Errorf("%v in %v: want %v, got %v", test.sizes, test.budget, test.want, got)
		}
	}
	if got := ceiling([]float64{1, 2}, 3); got < 2 {
		t.Errorf("everything fits: %v", got)
	}
}
