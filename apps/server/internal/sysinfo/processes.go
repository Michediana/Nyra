package sysinfo

import (
	"runtime"
	"sync"
	"time"
)

type Process struct {
	PID  int    `json:"pid"`
	Name string `json:"name"`
	// User è null dove leggerlo richiede privilegi elevati (Windows).
	User *string `json:"user"`
	// CPUPercent è sulla capacità totale della macchina (tutti i core = 100).
	CPUPercent  float64 `json:"cpuPercent"`
	MemoryBytes uint64  `json:"memoryBytes"`
	// Threads è null dove il sistema non lo espone a basso costo (macOS).
	Threads *int `json:"threads"`

	cpuTime time.Duration // cumulativo dall'avvio
	startID string        // distingue due processi che hanno riusato lo stesso PID
}

type processKey struct {
	pid     int
	startID string
}

const (
	// più client aperti condividono la stessa lettura
	processMinInterval = 900 * time.Millisecond
	// oltre questa età si otterrebbe una media, non l'uso attuale
	processMaxInterval = 10 * time.Second
	processFirstGap    = 500 * time.Millisecond
)

var (
	processMu       sync.Mutex
	processTakenAt  time.Time
	processCPU      map[processKey]time.Duration
	processSnapshot []Process
	processCleanup  *time.Timer
)

// ListProcesses restituisce i processi con la CPU usata dall'ultima lettura.
func ListProcesses() ([]Process, error) {
	processMu.Lock()
	defer processMu.Unlock()
	age := time.Since(processTakenAt)
	if processSnapshot != nil && age < processMinInterval {
		return processSnapshot, nil
	}
	if processCPU == nil || age > processMaxInterval {
		if err := sampleProcesses(); err != nil {
			return nil, err
		}
		time.Sleep(processFirstGap)
	}
	if err := sampleProcesses(); err != nil {
		return nil, err
	}

	// quando nessuno guarda più, i campioni non devono restare in memoria
	if processCleanup != nil {
		processCleanup.Stop()
	}
	processCleanup = time.AfterFunc(processMaxInterval, func() {
		processMu.Lock()
		defer processMu.Unlock()
		if time.Since(processTakenAt) >= processMaxInterval {
			processCPU, processSnapshot = nil, nil
		}
	})
	return processSnapshot, nil
}

func sampleProcesses() error {
	processes, err := readProcesses()
	if err != nil {
		return err
	}
	now := time.Now()
	capacity := float64(now.Sub(processTakenAt)) * float64(runtime.NumCPU())
	current := make(map[processKey]time.Duration, len(processes))
	for i := range processes {
		p := &processes[i]
		key := processKey{p.PID, p.startID}
		current[key] = p.cpuTime
		// chi non c'era prima è nato nell'intervallo: tutto il suo tempo CPU è recente
		p.CPUPercent = clampPercent(float64(p.cpuTime-processCPU[key]) / capacity * 100)
	}
	processTakenAt, processCPU, processSnapshot = now, current, processes
	return nil
}
