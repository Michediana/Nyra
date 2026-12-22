package sysinfo

import (
	"strconv"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

func cpuModel() string {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE,
		`HARDWARE\DESCRIPTION\System\CentralProcessor\0`, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer key.Close()
	model, _, _ := key.GetStringValue("ProcessorNameString")
	return strings.TrimSpace(model)
}

// readProcesses usa un'unica chiamata di sistema, che a differenza di
// OpenProcess espone tutti i processi anche senza privilegi.
func readProcesses() ([]Process, error) {
	size := uint32(512 * 1024)
	var buffer []byte
	for {
		buffer = make([]byte, size)
		err := windows.NtQuerySystemInformation(
			windows.SystemProcessInformation, unsafe.Pointer(&buffer[0]), size, &size)
		if err == nil {
			break
		}
		if err != windows.STATUS_INFO_LENGTH_MISMATCH {
			return nil, err
		}
		size += 64 * 1024 // nel frattempo possono nascere altri processi
	}

	var processes []Process
	for offset := uint32(0); ; {
		info := (*windows.SYSTEM_PROCESS_INFORMATION)(unsafe.Pointer(&buffer[offset]))
		// il PID 0 è "System Idle Process": il suo tempo CPU è quello inutilizzato
		if info.UniqueProcessID != 0 {
			threads := int(info.NumberOfThreads)
			processes = append(processes, Process{
				PID:  int(info.UniqueProcessID),
				Name: info.ImageName.String(),
				// working set privato: lo stesso valore di Gestione attività
				MemoryBytes: uint64(info.WorkingSetPrivateSize),
				Threads:     &threads,
				cpuTime:     time.Duration(info.KernelTime+info.UserTime) * 100, // unità da 100 ns
				startID:     strconv.FormatInt(info.CreateTime, 10),
			})
		}
		if info.NextEntryOffset == 0 {
			return processes, nil
		}
		offset += info.NextEntryOffset
	}
}

func listDisks() []Disk {
	disks := []Disk{}
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return disks
	}
	for i := range 26 {
		if mask&(1<<i) == 0 {
			continue
		}
		name := string(rune('A'+i)) + ":"
		root, _ := windows.UTF16PtrFromString(name + `\`)
		if windows.GetDriveType(root) != windows.DRIVE_FIXED {
			continue
		}
		var available, total uint64
		if windows.GetDiskFreeSpaceEx(root, &available, &total, nil) != nil || total == 0 {
			continue
		}
		disks = append(disks, Disk{
			Filesystem:     name,
			Mountpoint:     name,
			TotalBytes:     total,
			UsedBytes:      total - available,
			AvailableBytes: available,
			UsedPercent:    float64(total-available) / float64(total) * 100,
		})
	}
	return disks
}
