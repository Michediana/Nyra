package api

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"runtime"
	"slices"
	"time"

	"nyra/server/internal/store"
	"nyra/server/internal/sysinfo"
)

// Lo storico delle risorse del server: una lettura al minuto, nel database.

// retentionDays sono le durate tra cui si sceglie.
var retentionDays = []int{1, 7, 30, 90, 180, 365}

// historyRanges: quanto si guarda indietro e ogni quanto c'è un punto.
var historyRanges = map[string][2]time.Duration{
	"1h":   {time.Hour, time.Minute},
	"24h":  {24 * time.Hour, 5 * time.Minute},
	"7d":   {7 * 24 * time.Hour, 30 * time.Minute},
	"30d":  {30 * 24 * time.Hour, 2 * time.Hour},
	"90d":  {90 * 24 * time.Hour, 6 * time.Hour},
	"365d": {365 * 24 * time.Hour, 24 * time.Hour},
}

// WatchResources raccoglie lo storico finché ctx non finisce.
func WatchResources(ctx context.Context, st *store.Store) {
	var sampler sysinfo.Sampler
	var compacted time.Time
	if _, err := sampler.Read(); err != nil {
		log.Printf("risorse: %v", err)
	}
	for {
		now := time.Now()
		select {
		case <-ctx.Done():
			return
		case <-time.After(now.Truncate(time.Minute).Add(time.Minute).Sub(now)):
		}
		if err := recordUsage(ctx, st, &sampler); err != nil && ctx.Err() == nil {
			log.Printf("risorse: %v", err)
		}
		if time.Since(compacted) >= time.Hour {
			compacted = time.Now()
			if err := st.CompactSamples(ctx, compacted); err != nil && ctx.Err() == nil {
				log.Printf("risorse: %v", err)
			}
		}
	}
}

func recordUsage(ctx context.Context, st *store.Store, sampler *sysinfo.Sampler) error {
	usage, err := sampler.Read()
	if err != nil || usage == nil {
		return err
	}
	return st.AddSample(ctx, store.Sample{At: time.Now().Unix() / 60 * 60, CPU: usage.CPU, CPUMax: usage.CPU, Memory: usage.Memory,
		MemoryMax: usage.Memory, Load: usage.Load, LoadMax: usage.Load, DiskRead: usage.DiskRead, DiskWrite: usage.DiskWrite, Disks: usage.Disks})
}

func (s *server) resourceHistory(w http.ResponseWriter, r *http.Request) {
	span, ok := historyRanges[r.URL.Query().Get("range")]
	if !ok {
		fail(w, http.StatusBadRequest, "periodo non valido")
		return
	}
	step := int64(span[1].Seconds())
	samples, err := s.store.Samples(r.Context(), time.Now().Add(-span[0]).Unix()/step*step, step)
	if err != nil {
		internalError(w, r, err)
		return
	}
	days, err := s.store.MetricsRetention(r.Context())
	if err != nil {
		internalError(w, r, err)
		return
	}
	reply(w, map[string]any{"step": step, "points": samples, "cores": runtime.NumCPU(),
		"retentionDays": days, "retentionChoices": retentionDays})
}

// setRetention vale subito: accorciando la durata i dati più vecchi si perdono.
func (s *server) setRetention(w http.ResponseWriter, r *http.Request) {
	object, ok := readObject(w, r, defaultBodyLimit)
	if !ok {
		return
	}
	var days int
	if json.Unmarshal(object["days"], &days) != nil || !slices.Contains(retentionDays, days) {
		fail(w, http.StatusBadRequest, "durata non valida")
		return
	}
	if err := s.store.SetMetricsRetention(r.Context(), days); err != nil {
		internalError(w, r, err)
		return
	}
	if err := s.store.CompactSamples(r.Context(), time.Now()); err != nil {
		internalError(w, r, err)
		return
	}
	reply(w, map[string]bool{"ok": true})
}
