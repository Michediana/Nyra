package sysinfo

import (
	"bufio"
	"bytes"
	"os"
	"path"
	"strconv"
	"strings"
	"time"
)

// tick è USER_HZ, 100 su tutte le architetture supportate.
const tick = time.Second / 100

func cpuModel() string {
	info, err := os.Open("/proc/cpuinfo")
	if err != nil {
		return ""
	}
	defer info.Close()
	for scanner := bufio.NewScanner(info); scanner.Scan(); {
		if name, value, ok := strings.Cut(scanner.Text(), ":"); ok && strings.TrimSpace(name) == "model name" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func readProcesses() ([]Process, error) {
	dir, err := os.Open("/proc")
	if err != nil {
		return nil, err
	}
	names, err := dir.Readdirnames(-1)
	dir.Close()
	if err != nil {
		return nil, err
	}
	users := readUsers()
	processes := make([]Process, 0, len(names))
	for _, name := range names {
		pid, err := strconv.Atoi(name)
		if err != nil {
			continue
		}
		// se manca è terminato durante la lettura
		if process, ok := readProcess(pid, users); ok {
			processes = append(processes, process)
		}
	}
	return processes, nil
}

func readProcess(pid int, users map[string]string) (Process, bool) {
	base := "/proc/" + strconv.Itoa(pid) + "/"
	stat, err := os.ReadFile(base + "stat")
	if err != nil {
		return Process{}, false
	}
	status, err := os.ReadFile(base + "status")
	if err != nil {
		return Process{}, false
	}
	// il nome è tra parentesi e può contenerne altre: si taglia sull'ultima
	open, end := bytes.IndexByte(stat, '('), bytes.LastIndexByte(stat, ')')
	if open < 0 || end < open {
		return Process{}, false
	}
	comm := string(stat[open+1 : end])
	fields := strings.Fields(string(stat[end+1:]))
	if len(fields) < 20 {
		return Process{}, false
	}
	user, _ := strconv.ParseInt(fields[11], 10, 64)
	system, _ := strconv.ParseInt(fields[12], 10, 64)
	threads, _ := strconv.Atoi(fields[17])

	process := Process{
		PID:     pid,
		Name:    comm,
		Threads: &threads,
		cpuTime: time.Duration(user+system) * tick,
		startID: fields[19],
	}
	for line := range strings.Lines(string(status)) {
		key, value, _ := strings.Cut(line, ":")
		switch key {
		case "Uid":
			if ids := strings.Fields(value); len(ids) > 0 {
				owner := ids[0]
				if name, ok := users[owner]; ok {
					owner = name
				}
				process.User = &owner
			}
		case "VmRSS": // assente per i thread del kernel
			if parts := strings.Fields(value); len(parts) > 0 {
				kib, _ := strconv.ParseUint(parts[0], 10, 64)
				process.MemoryBytes = kib * 1024
			}
		}
	}
	// Il kernel tronca comm a 15 caratteri e Node vi scrive "MainThread": in
	// questi casi il nome giusto è quello dell'eseguibile.
	if len(comm) == 15 || comm == "MainThread" {
		if cmdline, err := os.ReadFile(base + "cmdline"); err == nil {
			argument, _, _ := strings.Cut(string(cmdline), "\x00")
			executable := path.Base(argument)
			if argument != "" && (comm == "MainThread" || strings.HasPrefix(executable, comm)) {
				process.Name = executable
			}
		}
	}
	return process, true
}

func readUsers() map[string]string {
	users := map[string]string{}
	passwd, _ := os.ReadFile("/etc/passwd")
	for line := range strings.Lines(string(passwd)) {
		if fields := strings.SplitN(line, ":", 4); len(fields) == 4 {
			users[fields[2]] = fields[0]
		}
	}
	return users
}
