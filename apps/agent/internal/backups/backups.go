package backups

import (
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"nyra/agent/internal/databases"
	"nyra/agent/internal/jobs"
	"nyra/agent/internal/protocol"
	"nyra/agent/internal/sites"
	"nyra/agent/internal/stack"
)

// chunkBytes, in base64, sta in un frame (vedi MAX_FS_FILE_BYTES).
const chunkBytes = 5 << 20

type listResult struct {
	Backups   []backup     `json:"backups"`
	Schedules []schedule   `json:"schedules"`
	TimeZone  string       `json:"timeZone"`
	Remote    *offsiteInfo `json:"remote"`
}

func List(request *protocol.Request) (any, error) {
	list, err := everywhere()
	if err != nil {
		return nil, err
	}
	schedules, err := readSchedules()
	if err != nil {
		return nil, err
	}
	outside, err := describe(request.Identity.Role)
	if err != nil {
		return nil, err
	}
	zone, _ := time.Now().Zone()
	return listResult{list, schedules, zone, outside}, nil
}

// find: i file di un sito si trattano come un'istanza con un solo contenuto.
func find(id string) (*stack.Instance, error) {
	if domain, ok := strings.CutPrefix(id, siteFiles+"@"); ok {
		if !sites.Exists(domain) {
			return nil, fmt.Errorf("il sito %s non esiste", domain)
		}
		return &stack.Instance{ID: id, App: siteFiles, Series: domain, Name: "File di " + domain}, nil
	}
	instances, err := stack.Instances()
	if err != nil {
		return nil, err
	}
	for _, instance := range instances {
		if instance.ID == id && extensions[instance.App] != "" {
			return &instance, nil
		}
	}
	return nil, fmt.Errorf("%s non è installato", id)
}

// contents sono i database da salvare. Redis e i file di un sito si salvano tutti
// insieme e il loro unico elemento è vuoto.
func contents(i stack.Instance) ([]string, error) {
	if i.App == "redis" || i.App == siteFiles {
		return []string{""}, nil
	}
	return databases.Names(i)
}

func label(i stack.Instance, database string) string {
	if database == "" {
		return i.Name
	}
	return database + " di " + i.Name
}

func save(i stack.Instance, database, origin string) jobs.Step {
	return jobs.Step{Label: "salvo: " + label(i, database), Run: func(logLine func(string)) error {
		return saveNow(i, database, origin, logLine)
	}}
}

func saveNow(i stack.Instance, database, origin string, logLine func(string)) error {
	path, err := place(i.App, i.Series, origin, database)
	if err != nil {
		return err
	}
	if err := dump(i, database, path); err != nil {
		return err
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	logLine(fmt.Sprintf("%s (%s)", path, megabytes(info.Size())))
	return nil
}

func Create(request *protocol.Request) (any, error) {
	instance, err := find(request.Operation.Payload.String("instanceId"))
	if err != nil {
		return nil, err
	}
	available, err := contents(*instance)
	if err != nil {
		return nil, err
	}
	if wanted := request.Operation.Payload.OptionalString("database"); wanted != nil {
		if *wanted == "" || !slices.Contains(available, *wanted) {
			return nil, fmt.Errorf("il database %s non esiste in %s", *wanted, instance.Name)
		}
		available = []string{*wanted}
	}
	if len(available) == 0 {
		return nil, fmt.Errorf("%s non contiene database da salvare", instance.Name)
	}
	steps := []jobs.Step{}
	for _, database := range available {
		steps = append(steps, save(*instance, database, manual))
	}
	return start(*instance, "backup", steps, nil)
}

// scheduledSteps salva tutto: un database che non si riesce a leggere non deve
// lasciare senza copia gli altri. I vecchi si eliminano solo se è andata bene.
func scheduledSteps(i stack.Instance, keep int) []jobs.Step {
	return []jobs.Step{{Label: "backup pianificato: " + i.Name, Run: func(logLine func(string)) error {
		names, err := contents(i)
		if err != nil {
			return err
		}
		saved := []string{}
		for _, database := range names {
			if failure := saveNow(i, database, scheduled, logLine); failure != nil {
				err = errors.Join(err, fmt.Errorf("%s: %w", label(i, database), failure))
			} else {
				saved = append(saved, database)
			}
		}
		removed, pruneErr := prune(i.ID, saved, keep)
		for _, name := range removed {
			logLine("eliminato " + name)
		}
		return errors.Join(err, pruneErr)
	}}}
}

func Restore(request *protocol.Request) (any, error) {
	b, err := lookup(request.Operation.Payload.String("id"))
	if err != nil {
		return nil, err
	}
	instance, err := find(request.Operation.Payload.String("instanceId"))
	if err != nil {
		return nil, err
	}
	if instance.App != b.Engine {
		return nil, fmt.Errorf("il backup è di un altro tipo: non si può ripristinare in «%s»", instance.Name)
	}
	if b.Engine != siteFiles && stack.Older(instance.Series, b.Series) {
		return nil, fmt.Errorf("il backup viene dalla serie %s: %s è più vecchio e potrebbe non saperlo leggere", b.Series, instance.Name)
	}
	existing, err := contents(*instance)
	if err != nil {
		return nil, err
	}
	database := ""
	if b.Database != nil {
		database = *b.Database
	} else if b.Engine != "redis" && b.Engine != siteFiles {
		return nil, errors.New("il nome del backup non indica il database")
	}
	steps := []jobs.Step{}
	if !b.Local {
		steps = append(steps, downloadStep(b))
	}
	steps = append(steps, jobs.Step{Label: "controllo il backup", Run: func(func(string)) error { return verify(b) }})
	safe := slices.Contains(existing, database)
	if safe {
		step := save(*instance, database, beforeRestore)
		step.Label = "salvo i dati attuali: " + label(*instance, database)
		steps = append(steps, step)
	}
	return start(*instance, "restore", append(steps, jobs.Step{
		Label: "ripristino: " + label(*instance, database),
		Run: func(logLine func(string)) error {
			err := load(*instance, b, logLine)
			if err != nil && safe {
				logLine("i dati di prima sono nel backup appena creato, con origine «prima di un ripristino»")
			}
			return err
		},
	}), nil)
}

// DeleteDatabase elimina un database, salvo richiesta contraria dopo averlo
// salvato.
func DeleteDatabase(request *protocol.Request) (any, error) {
	payload := request.Operation.Payload
	instance, err := find(payload.String("instanceId"))
	if err != nil {
		return nil, err
	}
	name := payload.String("name")
	available, err := contents(*instance)
	if err != nil {
		return nil, err
	}
	if name == "" || !slices.Contains(available, name) {
		return nil, fmt.Errorf("il database %s non esiste in %s", name, instance.Name)
	}
	steps := []jobs.Step{}
	if payload.Bool("backup", true) {
		steps = append(steps, save(*instance, name, beforeDelete))
	}
	return start(*instance, "drop", append(steps, jobs.Step{
		Label: "elimino " + label(*instance, name),
		Run:   func(func(string)) error { return databases.Drop(*instance, name) },
	}), nil)
}

func Delete(request *protocol.Request) (any, error) {
	b, err := lookup(request.Operation.Payload.String("id"))
	if err != nil {
		return nil, err
	}
	outside := request.Operation.Payload.Bool("remote", false)
	if !b.Local && !outside {
		return nil, errors.New("il backup è solo fuori dal server")
	}
	if outside && b.Remote {
		if err := removeOutside(b); err != nil {
			return nil, err
		}
	}
	if !b.Local {
		return nil, nil
	}
	return nil, os.Remove(b.path)
}

// Read restituisce un pezzo del file, a partire da offset.
func Read(request *protocol.Request) (any, error) {
	b, err := lookup(request.Operation.Payload.String("id"))
	if err != nil {
		return nil, err
	}
	if !b.Local {
		return nil, errors.New("il backup è solo fuori dal server: prima riportalo qui")
	}
	offset := 0
	if value := request.Operation.Payload.OptionalInt("offset"); value != nil {
		offset = *value
	}
	file, err := os.Open(b.path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	content, err := io.ReadAll(io.NewSectionReader(file, int64(offset), chunkBytes))
	if err != nil {
		return nil, err
	}
	return struct {
		SizeBytes int64  `json:"sizeBytes"`
		Content   []byte `json:"contentBase64"`
	}{b.SizeBytes, content}, nil
}

func SetSchedule(request *protocol.Request) (any, error) {
	payload := request.Operation.Payload
	instance, err := find(payload.String("instanceId"))
	if err != nil {
		return nil, err
	}
	enabled, hour, keep := payload.Bool("enabled", true), *payload.OptionalInt("hour"), *payload.OptionalInt("keep")
	return nil, changeSchedule(instance.ID, func(s *schedule) {
		if !s.Enabled || s.Hour != hour {
			s.Since = time.Now()
		}
		if !enabled {
			s.LastError = nil
		}
		s.Enabled, s.Hour, s.Keep = enabled, hour, keep
	})
}
