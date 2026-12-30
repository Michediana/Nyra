package stack

import (
	"errors"
	"fmt"
	"log"
	"runtime/debug"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"nyra/agent/internal/protocol"
)

const (
	checkEvery = 12 * time.Hour
	// dopo un controllo fallito, per esempio all'avvio della macchina senza rete
	retryAfter = 15 * time.Minute
)

// listed è un'istanza con ciò che dice di lei l'ultimo elenco di versioni
// letto. I campi sono nil se non è installata o se l'elenco non c'è ancora.
type listed struct {
	Instance
	Update        *string `json:"update"`
	Support       *string `json:"support"`
	SupportEndsAt *string `json:"supportEndsAt"`
}

var checking atomic.Bool

// WatchUpdates tiene aggiornati gli elenchi di versioni delle app installate.
// Non ritorna mai, tranne dove lo stack non è supportato.
func WatchUpdates() {
	b, unsupported := current()
	if unsupported != nil {
		return
	}
	for {
		delay := checkEvery
		if checking.CompareAndSwap(false, true) {
			if err := check(b, versionsTTL); err != nil {
				log.Printf("update check: %v", err)
				delay = retryAfter
			}
			checking.Store(false)
		}
		select {
		case <-time.After(delay):
		case <-recheck:
		}
	}
}

// Check avvia subito un controllo, senza aspettarlo: List dice quando finisce.
func Check(*protocol.Request) (any, error) {
	b, err := current()
	if err != nil {
		return nil, err
	}
	if checking.CompareAndSwap(false, true) {
		go func() {
			defer checking.Store(false)
			if err := check(b, 0); err != nil {
				log.Printf("update check: %v", err)
			}
		}()
	}
	return nil, nil
}

// check rilegge gli elenchi più vecchi di maxAge delle app installate.
func check(b backend, maxAge time.Duration) error {
	instances, err := b.instances()
	if err != nil {
		return err
	}
	apps := installedApps(instances)
	failures := make([]error, len(apps))
	var pending sync.WaitGroup
	for i, app := range apps {
		pending.Add(1)
		go func() {
			defer pending.Done()
			// qui un errore di lettura inatteso fermerebbe tutto l'agent
			defer func() {
				if r := recover(); r != nil {
					cache[app.ID].failed.Store(true)
					failures[i] = fmt.Errorf("panic reading %s versions: %v\n%s", app.ID, r, debug.Stack())
				}
			}()
			_, failures[i] = refresh(b, app, maxAge)
		}()
	}
	pending.Wait()
	composer := b.syncComposer(false, func(string) {})
	if composer != nil {
		composer = fmt.Errorf("composer: %w", composer)
	}
	return errors.Join(append(failures, composer)...)
}

func installedApps(instances []Instance) (out []*recipe) {
	for _, instance := range instances {
		if app := recipeByID(instance.App); instance.Installed && !slices.Contains(out, app) {
			out = append(out, app)
		}
	}
	return out
}

// describe aggiunge alle istanze gli avvisi già noti, senza usare la rete.
func describe(instances []Instance) []listed {
	out := []listed{}
	for _, instance := range instances {
		item := listed{Instance: instance}
		if known := cache[instance.App].known.Load(); instance.Installed && known != nil {
			if update := updateFor(recipeByID(instance.App), instance, known.list); update != nil {
				item.Update = &update.Version
			}
			index := slices.IndexFunc(known.list, func(v Version) bool { return v.Series == instance.Series })
			if index >= 0 {
				item.Support, item.SupportEndsAt = &known.list[index].Support, known.list[index].SupportEndsAt
			}
		}
		out = append(out, item)
	}
	return out
}

// updateFor sceglie la versione a cui aggiornare, nil se non ce n'è. list parte
// dalla più recente.
func updateFor(app *recipe, instance Instance, list []Version) *Version {
	var sameSeries *Version
	for i := range list {
		version := &list[i]
		if compare(version.Version, instance.Version) <= 0 {
			break
		}
		if version.Prerelease {
			continue
		}
		// con una sola versione si passa anche alla serie successiva, se è stabile
		if app.Single && version.Support == "stable" {
			return version
		}
		if sameSeries == nil && version.Series == instance.Series {
			sameSeries = version
		}
	}
	return sameSeries
}

// checkState dice a quando risale il controllo (il più vecchio tra le app
// installate, nil se ne manca uno) e di quali app non si è riusciti a leggere
// le versioni.
func checkState(instances []Instance) (checkedAt *string, failed []string) {
	failed = []string{}
	var oldest time.Time
	complete := true
	for _, app := range installedApps(instances) {
		c := cache[app.ID]
		if c.failed.Load() {
			failed = append(failed, app.Name)
		}
		known := c.known.Load()
		if known == nil {
			complete = false
		} else if oldest.IsZero() || known.at.Before(oldest) {
			oldest = known.at
		}
	}
	if complete && !oldest.IsZero() {
		text := oldest.UTC().Format(time.RFC3339)
		checkedAt = &text
	}
	return checkedAt, failed
}
