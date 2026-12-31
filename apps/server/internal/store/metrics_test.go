package store

import (
	"path/filepath"
	"testing"
	"time"
)

func TestMetrics(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "nyra.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx, now := t.Context(), time.Unix(1_800_000_000, 0)
	add := func(ago time.Duration, cpu, disk float64) {
		t.Helper()
		load := cpu / 10
		if err := st.AddSample(ctx, Sample{At: now.Add(-ago).Unix(), CPU: cpu, CPUMax: cpu, Memory: 50, MemoryMax: 50, Load: &load, LoadMax: &load,
			Disks: map[string]float64{"/": disk}}); err != nil {
			t.Fatal(err)
		}
	}
	const day = 24 * time.Hour
	add(40*day, 99, 1) // oltre i 30 giorni predefiniti
	add(10*day, 10, 1)
	add(10*day-time.Minute, 30, 2)
	add(2*time.Minute, 5, 3)
	add(time.Minute, 7, 4)
	for range 2 { // ripeterlo non cambia niente
		if err := st.CompactSamples(ctx, now); err != nil {
			t.Fatal(err)
		}
	}
	samples, err := st.Samples(ctx, 0, 60)
	if err != nil || len(samples) != 3 {
		t.Fatalf("%v %+v", err, samples)
	}
	if s := samples[0]; s.CPU != 20 || s.CPUMax != 30 || *s.Load != 2 || s.DiskRead != nil || s.Disks["/"] != 2 {
		t.Errorf("punto diradato inatteso: %+v", s)
	}
	if samples, err = st.Samples(ctx, now.Add(-time.Hour).Unix(), 3600); err != nil || len(samples) != 1 || samples[0].CPU != 6 || samples[0].Disks["/"] != 4 {
		t.Errorf("gruppo inatteso: %v %+v", err, samples)
	}
	if err := st.SetMetricsRetention(ctx, 7); err != nil {
		t.Fatal(err)
	}
	if err := st.CompactSamples(ctx, now); err != nil {
		t.Fatal(err)
	}
	if samples, _ = st.Samples(ctx, 0, 60); len(samples) != 2 {
		t.Errorf("restano %d punti", len(samples))
	}
}
