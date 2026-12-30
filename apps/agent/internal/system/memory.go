package system

import (
	"os"
	"strconv"
	"strings"
)

// MemoryInfo è la RAM della macchina, in byte. Tutto a zero dove non si legge.
type MemoryInfo struct {
	Total, Available, Swap int64
}

func ReadMemory() (info MemoryInfo) {
	content, _ := os.ReadFile("/proc/meminfo")
	for line := range strings.Lines(string(content)) {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		kib, _ := strconv.ParseInt(fields[1], 10, 64)
		switch fields[0] {
		case "MemTotal:":
			info.Total = kib << 10
		case "MemAvailable:":
			info.Available = kib << 10
		case "SwapTotal:":
			info.Swap = kib << 10
		}
	}
	return info
}
