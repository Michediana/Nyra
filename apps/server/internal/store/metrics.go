package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"time"
)

// Sample è un punto dello storico delle risorse, una media con il suo massimo.
type Sample struct {
	At        int64   `json:"at"`
	CPU       float64 `json:"cpu"` // percentuali
	CPUMax    float64 `json:"cpuMax"`
	Memory    float64 `json:"memory"`
	MemoryMax float64 `json:"memoryMax"`
	// Load è nil dove il sistema non lo misura (Windows)
	Load    *float64 `json:"load"`
	LoadMax *float64 `json:"loadMax"`
	// byte al secondo, nil se non si possono leggere
	DiskRead  *float64 `json:"diskRead"`
	DiskWrite *float64 `json:"diskWrite"`
	// Disks è la percentuale occupata di ogni disco: non una media, l'ultima letta
	Disks map[string]float64 `json:"disks"`
}

const (
	// metricsFine: più indietro di così resta un punto ogni metricsCoarse secondi
	metricsFine   = 48 * time.Hour
	metricsCoarse = 600

	retentionSetting = "metrics_days"
	defaultRetention = 30
)

func (s *Store) AddSample(ctx context.Context, sample Sample) error {
	disks, err := json.Marshal(sample.Disks)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT OR REPLACE INTO metrics
		(at, cpu, cpu_max, memory, memory_max, load, load_max, disk_read, disk_write, disks)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		sample.At, sample.CPU, sample.CPUMax, sample.Memory, sample.MemoryMax, sample.Load, sample.LoadMax,
		sample.DiskRead, sample.DiskWrite, string(disks))
	return err
}

// Samples raggruppa i punti da from in poi, uno ogni step secondi. Con max(at)
// SQLite prende le colonne senza funzione, qui disks, dalla riga più recente.
func (s *Store) Samples(ctx context.Context, from, step int64) ([]Sample, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT at / ?1 * ?1, max(at), avg(cpu), max(cpu_max), avg(memory), max(memory_max),
		avg(load), max(load_max), avg(disk_read), avg(disk_write), disks
		FROM metrics WHERE at >= ?2 GROUP BY at / ?1 ORDER BY 1`, step, from)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Sample{}
	for rows.Next() {
		var sample Sample
		var last int64
		var disks string
		if err := rows.Scan(&sample.At, &last, &sample.CPU, &sample.CPUMax, &sample.Memory, &sample.MemoryMax,
			&sample.Load, &sample.LoadMax, &sample.DiskRead, &sample.DiskWrite, &disks); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(disks), &sample.Disks); err != nil {
			return nil, err
		}
		out = append(out, sample)
	}
	return out, rows.Err()
}

// CompactSamples toglie i punti oltre la durata scelta e dirada quelli non recenti.
func (s *Store) CompactSamples(ctx context.Context, now time.Time) error {
	days, err := s.MetricsRetention(ctx)
	if err != nil {
		return err
	}
	// a un confine: un gruppo diradato due volte peserebbe male le medie
	fine := now.Add(-metricsFine).Unix() / metricsCoarse * metricsCoarse
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM metrics WHERE at < ?`, now.AddDate(0, 0, -days).Unix()); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `CREATE TEMP TABLE coarse AS
			SELECT at / ?1 * ?1 AS slot, max(at) AS last, avg(cpu) AS cpu, max(cpu_max) AS cpu_max, avg(memory) AS memory,
				max(memory_max) AS memory_max, avg(load) AS load, max(load_max) AS load_max, avg(disk_read) AS disk_read,
				avg(disk_write) AS disk_write, disks
			FROM metrics WHERE at < ?2 GROUP BY at / ?1 HAVING count(*) > 1`, metricsCoarse, fine); err != nil {
			return err
		}
		for _, statement := range []string{
			`DELETE FROM metrics WHERE at < ?2 AND at / ?1 * ?1 IN (SELECT slot FROM coarse)`,
			`INSERT INTO metrics (at, cpu, cpu_max, memory, memory_max, load, load_max, disk_read, disk_write, disks)
				SELECT slot, cpu, cpu_max, memory, memory_max, load, load_max, disk_read, disk_write, disks FROM coarse`,
			`DROP TABLE coarse`,
		} {
			args := []any{}
			if statement[:6] == "DELETE" {
				args = []any{metricsCoarse, fine}
			}
			if _, err := tx.ExecContext(ctx, statement, args...); err != nil {
				return err
			}
		}
		return nil
	})
}

// MetricsRetention è per quanti giorni si tiene lo storico.
func (s *Store) MetricsRetention(ctx context.Context) (int, error) {
	var value string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE name = ?`, retentionSetting).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return defaultRetention, nil
	}
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(value)
}

func (s *Store) SetMetricsRetention(ctx context.Context, days int) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO settings (name, value) VALUES (?, ?)
		ON CONFLICT (name) DO UPDATE SET value = excluded.value`, retentionSetting, strconv.Itoa(days))
	return err
}
