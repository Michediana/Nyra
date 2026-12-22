//go:build !windows

package sysinfo

import (
	"strings"

	"github.com/shirou/gopsutil/v4/disk"
)

// ignoredMounts: volumi di sistema che non interessano in dashboard.
var ignoredMounts = []string{"/System/Volumes/", "/private/var/vm", "/boot"}

func listDisks() []Disk {
	disks := []Disk{}
	partitions, err := disk.Partitions(false)
	if err != nil {
		return disks
	}
	seen := map[string]bool{}
next:
	for _, partition := range partitions {
		device := partition.Device
		if !strings.HasPrefix(device, "/dev/") || strings.HasPrefix(device, "/dev/loop") || seen[device] {
			continue
		}
		for _, prefix := range ignoredMounts {
			if strings.HasPrefix(partition.Mountpoint, prefix) {
				continue next
			}
		}
		usage, err := disk.Usage(partition.Mountpoint)
		if err != nil || usage.Total == 0 {
			continue
		}
		seen[device] = true
		disks = append(disks, Disk{
			Filesystem:     device,
			Mountpoint:     partition.Mountpoint,
			TotalBytes:     usage.Total,
			UsedBytes:      usage.Used,
			AvailableBytes: usage.Free,
			// usato/(usato+disponibile): esclude lo spazio riservato, come fa df
			UsedPercent: float64(usage.Used) / float64(max(1, usage.Used+usage.Free)) * 100,
		})
	}
	return disks
}
