package stack

import (
	"os"
	"strconv"
	"strings"
)

// Quanta RAM usano i servizi e quanta possono arrivare a usarne con le
// impostazioni che hanno. La somma, con i siti, la fa il modulo memory.

// MemoryPart è una voce della stima, in MB. Steady è ciò che il programma
// occupa lavorando normalmente, con le cache piene; Peak il caso peggiore.
type MemoryPart struct {
	Label  string
	Steady float64
	Peak   float64
}

// settingValues sono i valori delle impostazioni di un'istanza, per chiave.
// Manca ciò che nel file non si capisce.
type settingValues map[string]string

func (v settingValues) number(key string) float64 { return number(v[key]) }

// SettingValues legge i valori in uso; changes li sostituisce, per sapere cosa
// succederebbe cambiandoli.
func (i Instance) SettingValues(changes map[string]string) (map[string]string, error) {
	file, content, err := settingsOf(recipeByID(i.App), &i)
	if err != nil {
		return nil, err
	}
	found, out := file.syntax.scan(content), settingValues{}
	for _, s := range file.list {
		if value, _ := file.read(&s, found, i.Series); value != nil {
			out[s.Key] = *value
		}
		if value, ok := changes[s.Key]; ok {
			if _, err := s.format(value); err != nil {
				return nil, err
			}
			out[s.Key] = value
		}
	}
	return out, nil
}

// MemoryParts stima la RAM di un servizio; nil per PHP, che dipende dai siti.
func (i Instance) MemoryParts(values map[string]string) []MemoryPart {
	if file := appSettings[i.App]; file != nil && file.memory != nil {
		return file.memory(values)
	}
	return nil
}

// ServiceName è il servizio di systemd dell'istanza, vuoto se non ne ha uno.
func (i Instance) ServiceName() string {
	if recipeByID(i.App).unit == nil {
		return ""
	}
	return pathsOf(i).service()
}

// MemoryUse dice quanta RAM occupano i servizi attivi, in byte.
func MemoryUse(services ...string) map[string]int64 {
	out := map[string]int64{}
	for name, unit := range showUnits(services...) {
		if used := unit.memory(); used != nil && unit.state() == "active" {
			out[name] = *used
		}
	}
	return out
}

// Running descrive un servizio che non è di un'app installata.
type Running struct {
	Memory    *int64
	StartedAt *string
	// Restarts sono le volte in cui è ripartito da solo da quando è acceso
	Restarts int64
	// Failure dice perché si è fermato, vuoto se non è in errore
	Failure string
}

func RunningService(service string) Running {
	unit := showUnits(service)[service]
	health := unit.health(0, uptime(), nil)
	out := Running{Memory: health.MemoryBytes, StartedAt: health.StartedAt}
	if restarts := unit.number("NRestarts"); restarts != nil {
		out.Restarts = *restarts
	}
	if unit["ActiveState"] == "failed" || unit["SubState"] == "auto-restart" {
		out.Failure = unit.failure()
	}
	return out
}

// memory non conta la cache dei file, che MemoryCurrent invece comprende: il
// sistema la libera da sé quando serve spazio.
func (u unitProperties) memory() *int64 {
	if group := u["ControlGroup"]; strings.HasPrefix(group, "/") {
		if content, err := os.ReadFile("/sys/fs/cgroup" + group + "/memory.stat"); err == nil {
			if used := ownMemory(string(content)); used > 0 {
				return &used
			}
		}
	}
	return u.number("MemoryCurrent")
}

func ownMemory(stat string) (total int64) {
	for line := range strings.Lines(stat) {
		name, value, _ := strings.Cut(strings.TrimSpace(line), " ")
		switch name {
		case "anon", "shmem", "kernel_stack", "pagetables", "slab_unreclaimable":
			bytes, _ := strconv.ParseInt(value, 10, 64)
			total += bytes
		}
	}
	return total
}
