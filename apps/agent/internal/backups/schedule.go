package backups

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"

	"nyra/agent/internal/jobs"
	"nyra/agent/internal/stack"
	"nyra/agent/internal/system"
)

// retryAfter: dopo un errore si riprova, ma non a ogni giro.
const retryAfter = time.Hour

// schedule è il backup giornaliero di tutti i database di un'istanza, o dei file
// di un sito.
type schedule struct {
	InstanceID string `json:"instanceId"`
	Enabled    bool   `json:"enabled"`
	Hour       int    `json:"hour"` // nel fuso orario del server
	Keep       int    `json:"keep"` // quanti tenerne per ogni database
	// Since evita che attivarla nel pomeriggio recuperi la notte precedente
	Since       time.Time  `json:"since"`
	LastSuccess *time.Time `json:"lastSuccess"`
	LastAttempt *time.Time `json:"lastAttempt"`
	LastError   *string    `json:"lastError"`
}

// due: è passata l'ora di oggi (o quella di ieri, se il server era spento) e
// da allora non c'è un backup riuscito.
func (s *schedule) due(now time.Time) bool {
	if !s.Enabled {
		return false
	}
	planned := time.Date(now.Year(), now.Month(), now.Day(), s.Hour, 0, 0, 0, now.Location())
	if planned.After(now) {
		planned = time.Date(now.Year(), now.Month(), now.Day()-1, s.Hour, 0, 0, 0, now.Location())
	}
	if s.Since.After(planned) || s.LastSuccess != nil && !s.LastSuccess.Before(planned) {
		return false
	}
	return s.LastAttempt == nil || s.LastAttempt.Before(planned) || now.Sub(*s.LastAttempt) >= retryAfter
}

var schedulesMu sync.Mutex

func schedulesFile() string { return filepath.Join(system.Home(), "panel", "backups.json") }

func readSchedules() ([]schedule, error) {
	content, err := os.ReadFile(schedulesFile())
	if errors.Is(err, fs.ErrNotExist) {
		return []schedule{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []schedule{}
	return out, json.Unmarshal(content, &out)
}

// changeSchedule modifica (o crea) la pianificazione di un'istanza.
func changeSchedule(instanceID string, change func(*schedule)) error {
	schedulesMu.Lock()
	defer schedulesMu.Unlock()
	list, err := readSchedules()
	if err != nil {
		return err
	}
	index := slices.IndexFunc(list, func(s schedule) bool { return s.InstanceID == instanceID })
	if index < 0 {
		list, index = append(list, schedule{InstanceID: instanceID}), len(list)
	}
	change(&list[index])
	content, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(schedulesFile()), 0o755); err != nil {
		return err
	}
	return system.WriteAtomic(schedulesFile(), append(content, '\n'), 0o600)
}

// changed sveglia Watch quando un job può aver creato un backup.
var changed = make(chan struct{}, 1)

// start avvia un job che crea backup: alla fine si copiano subito fuori.
func start(i stack.Instance, action string, steps []jobs.Step, finally func(error)) (any, error) {
	return stack.StartJob(i, action, steps, func(err error) {
		if finally != nil {
			finally(err)
		}
		select {
		case changed <- struct{}{}:
		default:
		}
	})
}

// Watch avvia i backup pianificati e le copie esterne. Non ritorna mai.
func Watch() {
	removePartial()
	for {
		runDue(time.Now())
		syncIfDue(time.Now())
		select {
		case <-changed:
		case <-time.After(time.Minute):
		}
	}
}

func runDue(now time.Time) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("panic in scheduled backups: %v\n%s", r, debug.Stack())
		}
	}()
	list, err := readSchedules()
	if err != nil {
		log.Printf("cannot read backup schedules: %v", err)
		return
	}
	for _, item := range list {
		if !item.due(now) {
			continue
		}
		instance, err := find(item.InstanceID)
		if err != nil { // disinstallata, o sito eliminato: vale di nuovo se torna
			continue
		}
		// se un'altra operazione è in corso si riprova tra un minuto
		if _, err := start(*instance, "backup", scheduledSteps(*instance, item.Keep), func(err error) {
			finished := time.Now()
			if err != nil {
				log.Printf("scheduled backup of %s: %v", item.InstanceID, err)
			}
			if err := changeSchedule(item.InstanceID, func(s *schedule) {
				s.LastAttempt, s.LastError = &finished, nil
				if err != nil {
					message := strings.TrimSpace(err.Error())
					s.LastError = &message
				} else {
					s.LastSuccess = &finished
				}
			}); err != nil {
				log.Printf("cannot save backup schedules: %v", err)
			}
		}); err == nil {
			return // un job alla volta
		}
	}
}
