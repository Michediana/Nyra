package sysinfo

import (
	"os"
	"os/exec"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

func cpuModel() string {
	model, _ := unix.Sysctl("machdep.cpu.brand_string")
	return model
}

// lstart è sempre di cinque campi: "Tue Dec 22 10:00:00 2026"
var psLine = regexp.MustCompile(`^\s*(\d+)\s+(\S+)\s+(\S+)\s+(\d+)\s+((?:\S+\s+){4}\S+)\s+(.+)$`)

func readProcesses() ([]Process, error) {
	command := exec.Command("/bin/ps", "-axo", "pid=,user=,time=,rss=,lstart=,comm=")
	command.Env = append(os.Environ(), "LC_ALL=C")
	output, err := command.Output()
	if err != nil {
		return nil, err
	}
	var processes []Process
	for line := range strings.Lines(string(output)) {
		match := psLine.FindStringSubmatch(strings.TrimRight(line, "\n"))
		if match == nil {
			continue
		}
		pid, _ := strconv.Atoi(match[1])
		rss, _ := strconv.ParseUint(match[4], 10, 64)
		processes = append(processes, Process{
			PID:         pid,
			Name:        path.Base(strings.TrimSpace(match[6])),
			User:        &match[2],
			MemoryBytes: rss * 1024,
			cpuTime:     parsePsTime(match[3]),
			startID:     match[5],
		})
	}
	return processes, nil
}

// parsePsTime converte [[gg-]hh:]mm:ss.cc.
func parsePsTime(value string) time.Duration {
	days, clock, found := strings.Cut(value, "-")
	if !found {
		days, clock = "0", value
	}
	seconds, _ := strconv.ParseFloat(days, 64)
	seconds *= 24
	parts := strings.Split(clock, ":")
	for len(parts) < 3 {
		parts = append([]string{"0"}, parts...)
	}
	for i, part := range parts {
		number, _ := strconv.ParseFloat(part, 64)
		if i > 0 {
			seconds *= 60
		}
		seconds += number
	}
	return time.Duration(seconds * float64(time.Second))
}
