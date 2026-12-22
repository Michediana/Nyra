// Package sysinfo legge le metriche e i processi della macchina, senza
// privilegi e senza avviare comandi esterni (tranne ps su macOS).
package sysinfo

import (
	"os"
	"runtime"
	"sync"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/host"
	"github.com/shirou/gopsutil/v4/load"
	"github.com/shirou/gopsutil/v4/mem"
)

type Metrics struct {
	Hostname      string `json:"hostname"`
	Platform      string `json:"platform"`
	UptimeSeconds uint64 `json:"uptimeSeconds"`
	LoadAverage   Load   `json:"loadAverage"`
	CPU           CPU    `json:"cpu"`
	Memory        Memory `json:"memory"`
	Disks         []Disk `json:"disks"`
}

type Load struct {
	One     float64 `json:"one"`
	Five    float64 `json:"five"`
	Fifteen float64 `json:"fifteen"`
}

type CPU struct {
	UsagePercent float64 `json:"usagePercent"`
	Cores        int     `json:"cores"`
	Model        string  `json:"model"`
}

type Memory struct {
	TotalBytes  uint64  `json:"totalBytes"`
	FreeBytes   uint64  `json:"freeBytes"`
	UsedBytes   uint64  `json:"usedBytes"`
	UsedPercent float64 `json:"usedPercent"`
}

type Disk struct {
	Filesystem     string  `json:"filesystem"`
	Mountpoint     string  `json:"mountpoint"`
	TotalBytes     uint64  `json:"totalBytes"`
	UsedBytes      uint64  `json:"usedBytes"`
	AvailableBytes uint64  `json:"availableBytes"`
	UsedPercent    float64 `json:"usedPercent"`
}

var readCPUModel = sync.OnceValue(func() string {
	if model := cpuModel(); model != "" {
		return model
	}
	return "sconosciuto"
})

func ReadMetrics() (*Metrics, error) {
	memory, err := mem.VirtualMemory()
	if err != nil {
		return nil, err
	}
	usage, err := cpuUsage()
	if err != nil {
		return nil, err
	}
	hostname, _ := os.Hostname()
	uptime, _ := host.Uptime()
	metrics := &Metrics{
		Hostname:      hostname,
		Platform:      runtime.GOOS,
		UptimeSeconds: uptime,
		CPU:           CPU{UsagePercent: usage, Cores: runtime.NumCPU(), Model: readCPUModel()},
		Memory:        Memory{TotalBytes: memory.Total, FreeBytes: memory.Available},
		Disks:         listDisks(),
	}
	if memory.Total > memory.Available {
		metrics.Memory.UsedBytes = memory.Total - memory.Available
		metrics.Memory.UsedPercent = float64(metrics.Memory.UsedBytes) / float64(memory.Total) * 100
	}
	// Windows non ha un carico medio: gopsutil lo simulerebbe con una goroutine fissa
	if runtime.GOOS != "windows" {
		if average, err := load.Avg(); err == nil {
			metrics.LoadAverage = Load{average.Load1, average.Load5, average.Load15}
		}
	}
	return metrics, nil
}

type cpuTimes struct {
	takenAt     time.Time
	busy, total float64
}

var (
	cpuMu       sync.Mutex
	cpuPrevious cpuTimes
	cpuPercent  float64
)

const (
	cpuMinInterval = 250 * time.Millisecond
	cpuMaxInterval = 10 * time.Second
)

// cpuUsage confronta i contatori con la lettura precedente. Attende solo se
// non ce n'è una abbastanza recente.
func cpuUsage() (float64, error) {
	cpuMu.Lock()
	defer cpuMu.Unlock()
	age := time.Since(cpuPrevious.takenAt)
	if age < cpuMinInterval {
		return cpuPercent, nil
	}
	if age > cpuMaxInterval {
		first, err := readCPUTimes()
		if err != nil {
			return 0, err
		}
		cpuPrevious = first
		time.Sleep(cpuMinInterval)
	}
	current, err := readCPUTimes()
	if err != nil {
		return 0, err
	}
	if total := current.total - cpuPrevious.total; total > 0 {
		cpuPercent = clampPercent((current.busy - cpuPrevious.busy) / total * 100)
	}
	cpuPrevious = current
	return cpuPercent, nil
}

func readCPUTimes() (cpuTimes, error) {
	all, err := cpu.Times(false)
	if err != nil {
		return cpuTimes{}, err
	}
	if len(all) == 0 {
		return cpuTimes{}, os.ErrNotExist
	}
	t := all[0]
	busy := t.User + t.Nice + t.System + t.Irq + t.Softirq + t.Steal
	return cpuTimes{time.Now(), busy, busy + t.Idle + t.Iowait}, nil
}

func clampPercent(value float64) float64 { return min(100, max(0, value)) }
