package sysinfo

import (
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/load"
	"github.com/shirou/gopsutil/v4/mem"
)

// Usage è l'uso delle risorse da una lettura all'altra. I campi nil non si
// possono leggere su questo sistema.
type Usage struct {
	CPU, Memory         float64 // percentuali
	Load                *float64
	DiskRead, DiskWrite *float64 // byte al secondo
	Disks               map[string]float64
}

// Sampler tiene contatori suoi: quelli di ReadMetrics cambiano ogni volta che
// qualcuno guarda la dashboard.
type Sampler struct {
	cpu         cpuTimes
	read, write uint64
	disksAt     time.Time
}

// Read restituisce nil la prima volta, quando non c'è ancora niente da confrontare.
func (s *Sampler) Read() (*Usage, error) {
	current, err := readCPUTimes()
	if err != nil {
		return nil, err
	}
	memory, err := mem.VirtualMemory()
	if err != nil {
		return nil, err
	}
	previous := s.cpu
	s.cpu = current
	usage := &Usage{Disks: map[string]float64{}}
	usage.DiskRead, usage.DiskWrite = s.throughput()
	if previous.takenAt.IsZero() || current.total <= previous.total {
		return nil, nil
	}
	usage.CPU = clampPercent((current.busy - previous.busy) / (current.total - previous.total) * 100)
	if memory.Total > memory.Available {
		usage.Memory = float64(memory.Total-memory.Available) / float64(memory.Total) * 100
	}
	if runtime.GOOS != "windows" { // vedi ReadMetrics
		if average, err := load.Avg(); err == nil {
			usage.Load = &average.Load1
		}
	}
	for _, d := range listDisks() {
		usage.Disks[d.Mountpoint] = d.UsedPercent
	}
	return usage, nil
}

func (s *Sampler) throughput() (read, write *float64) {
	counters, err := disk.IOCounters()
	if err != nil || len(counters) == 0 {
		s.disksAt = time.Time{}
		return nil, nil
	}
	var totalRead, totalWrite uint64
	for name, c := range counters {
		if physicalDisk(name) {
			totalRead += c.ReadBytes
			totalWrite += c.WriteBytes
		}
	}
	now := time.Now()
	seconds := now.Sub(s.disksAt).Seconds()
	// un disco staccato fa scendere i contatori
	if !s.disksAt.IsZero() && seconds > 0 && totalRead >= s.read && totalWrite >= s.write {
		r, w := float64(totalRead-s.read)/seconds, float64(totalWrite-s.write)/seconds
		read, write = &r, &w
	}
	s.read, s.write, s.disksAt = totalRead, totalWrite, now
	return read, write
}

// physicalDisk esclude ciò che conterebbe due volte gli stessi byte: partizioni,
// LVM, RAID e dischi virtuali.
func physicalDisk(name string) bool {
	if runtime.GOOS != "linux" {
		return true
	}
	for _, prefix := range []string{"loop", "ram", "zram", "dm-", "md", "sr"} {
		if strings.HasPrefix(name, prefix) {
			return false
		}
	}
	_, err := os.Stat("/sys/block/" + name)
	return err == nil
}
