package api

import (
	"testing"
	"time"

	"nyra/server/internal/store"
	"nyra/server/internal/sysinfo"
)

func TestResourceHistory(t *testing.T) {
	c, st := start(t)
	c.expect(401, "GET", "/api/system/history?range=1h", "")
	c.expect(200, "POST", "/api/setup", credentials)
	c.expect(400, "GET", "/api/system/history?range=2h", "")

	var sampler sysinfo.Sampler
	if err := recordUsage(t.Context(), st, &sampler); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	if err := recordUsage(t.Context(), st, &sampler); err != nil {
		t.Fatal(err)
	}
	if err := st.AddSample(t.Context(), store.Sample{At: time.Now().AddDate(0, 0, -20).Unix(), Disks: map[string]float64{}}); err != nil {
		t.Fatal(err)
	}
	history := c.expect(200, "GET", "/api/system/history?range=30d", "")
	points := history["points"].([]any)
	if len(points) != 2 || history["retentionDays"] != 30.0 {
		t.Fatalf("storico inatteso: %v", history)
	}
	if memory := points[1].(map[string]any)["memory"].(float64); memory <= 0 || memory > 100 {
		t.Errorf("memoria inattesa: %v", memory)
	}
	c.expect(400, "PUT", "/api/system/history/retention", `{"days":2}`)
	c.expect(200, "PUT", "/api/system/history/retention", `{"days":7}`)
	history = c.expect(200, "GET", "/api/system/history?range=30d", "")
	if len(history["points"].([]any)) != 1 || history["retentionDays"] != 7.0 {
		t.Errorf("i punti vecchi dovevano sparire: %v", history)
	}
}
