package stack

import (
	"slices"
	"sync"
	"time"

	"nyra/agent/internal/jobs"
)

// simulated tiene le istanze in memoria, per sviluppare l'interfaccia.
type simulated struct {
	mu   sync.Mutex
	list []Instance
	// composerUpgraded: si parte da una versione da aggiornare
	composerUpgraded bool
}

func newSimulated() *simulated {
	active := "active"
	instance := newInstance(mariadb, "10.11.19", 3306)
	instance.Installed, instance.ServiceState = true, &active
	return &simulated{list: []Instance{instance}}
}

// Simulated: le istanze sono finte, quindi non si possono interrogare.
func Simulated() bool {
	b, _ := current()
	_, ok := b.(*simulated)
	return ok
}

func (*simulated) message() string {
	return "modalità simulata: nessuna modifica reale al sistema"
}

// simulatedVersions: versione, supporto, fine del supporto.
var simulatedVersions = map[string][][3]string{
	"mariadb": {{"13.1.2", "rolling"}, {"11.4.14", "lts", "2029-05-29"}, {"11.4.13", "lts", "2029-05-29"},
		{"10.11.20", "lts", "2028-02-16"}, {"10.11.19", "lts", "2028-02-16"}, {"10.6.28", "eol"}},
	"mysql": {{"26.10.0.1", "rolling"}, {"9.7.4.1", "lts"}, {"8.4.13.1", "lts"}, {"8.4.13", "lts"}, {"8.4.11", "lts"},
		{"8.0.46", "eol"}},
	"postgresql": {{"19.0", "stable", "2031-11-19"}, {"18.7", "stable", "2030-11-14"}, {"18.6", "stable", "2030-11-14"},
		{"14.25", "eol", "2026-11-12"}},
	"mongodb": {{"9.0.9", "stable", "2031-10-31"}, {"8.0.40", "stable", "2029-10-31"}, {"8.0.38", "stable", "2029-10-31"},
		{"8.2.12", "eol", "2026-07-31"}},
	"node": {{"26.15.1", "lts", "2029-04-30"}, {"24.24.0", "lts", "2028-04-30"}, {"24.23.0", "lts", "2028-04-30"},
		{"20.20.2", "eol", "2026-04-30"}},
	"redis":         {{"8.12.2", "stable"}, {"8.12.1", "stable"}, {"7.4.12", "stable"}, {"7.0.15", "eol"}},
	"nginx":         {{"1.31.11", "rolling"}, {"1.30.9", "stable"}, {"1.30.8", "stable"}, {"1.28.3", "eol"}},
	"apache":        {{"2.4.71", "stable"}},
	"openlitespeed": {{"1.9.6", "stable"}},
	"php": {{"8.5.14", "stable", "2029-12-31"}, {"8.4.29", "stable", "2028-12-31"}, {"8.3.38", "stable", "2027-12-31"},
		{"7.4.33", "eol", "2022-11-28"}},
	"frankenphp": {{"8.6.1-1.14.3", "stable", "2030-12-31"}, {"8.5.14-1.14.3", "stable", "2029-12-31"}, {"8.4.29-1.14.3", "stable", "2028-12-31"}},
	"lsphp":      {{"8.5.14", "stable", "2029-12-31"}, {"8.4.29", "stable", "2028-12-31"}, {"8.3.38", "stable", "2027-12-31"}},
}

func (*simulated) versions(app *recipe) ([]Version, error) {
	out := []Version{}
	if app == mariadb {
		out = append(out, Version{Version: "13.2.1", Series: "13.2", Support: "rolling", Prerelease: true})
	}
	for _, item := range simulatedVersions[app.ID] {
		version := Version{Version: item[0], Series: app.seriesOf(item[0]), Support: item[1]}
		if item[2] != "" {
			version.SupportEndsAt = &item[2]
		}
		if app.extensions != nil {
			version.extensions = []string{"apcu", "curl", "imagick", "memcached", "xdebug"}
		}
		out = append(out, version)
	}
	return out, nil
}

func (s *simulated) instances() ([]Instance, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Instance{}, s.list...), nil
}

// change sostituisce l'istanza con quella restituita da update; nil la toglie.
func (s *simulated) change(id string, update func(*Instance) *Instance) plan {
	return plan{steps: []jobs.Step{{Label: "operazione simulata", Run: func(logLine func(string)) error {
		time.Sleep(time.Second)
		s.mu.Lock()
		defer s.mu.Unlock()
		var existing *Instance
		if index := slices.IndexFunc(s.list, func(i Instance) bool { return i.ID == id }); index >= 0 {
			old := s.list[index]
			existing = &old
			s.list = slices.Delete(s.list, index, index+1)
		}
		if next := update(existing); next != nil {
			s.list = append(s.list, *next)
		}
		logLine("completata (nessuna modifica reale al sistema)")
		return nil
	}}}}
}

func (s *simulated) install(app *recipe, version Version) (plan, error) {
	list, _ := s.instances()
	port := app.port
	for app.port != 0 && slices.ContainsFunc(list, func(i Instance) bool { return i.Port == port }) {
		port++
	}
	if len(app.fixed) > 0 {
		port = app.fixed[0]
	}
	next := newInstance(app, version.Version, port)
	return s.change(next.ID, func(old *Instance) *Instance {
		if old != nil {
			next.Port = old.Port
		}
		next.Installed = true
		if app.unit != nil {
			active := "active"
			next.ServiceState = &active
		}
		return &next
	}), nil
}

func (s *simulated) upgrade(app *recipe, from Instance, to Version, _ bool, extensions []string) (plan, error) {
	return s.change(from.ID, func(old *Instance) *Instance {
		next := newInstance(app, to.Version, old.Port)
		next.Installed, next.ServiceState, next.Extensions = true, old.ServiceState, append(next.Extensions, extensions...)
		return &next
	}), nil
}

func (*simulated) modules(instance Instance) ([]string, error) {
	return append([]string{"Core", "curl", "mbstring"}, instance.Extensions...), nil
}

func (s *simulated) remove(_ *recipe, instance Instance, deleteData bool) (plan, error) {
	return s.change(instance.ID, func(old *Instance) *Instance {
		if deleteData {
			return nil
		}
		old.Installed, old.ServiceState = false, nil
		return old
	}), nil
}

func (s *simulated) service(instance Instance, action string) error {
	state := "active"
	if action == "stop" {
		state = "inactive"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.list {
		if s.list[i].ID == instance.ID {
			s.list[i].ServiceState = &state
		}
	}
	return nil
}

func (s *simulated) composers() ([]Composer, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !slices.ContainsFunc(s.list, func(i Instance) bool { return i.Installed && recipeByID(i.App).Category == "php" }) {
		return []Composer{}, nil
	}
	if s.composerUpgraded {
		return []Composer{{Version: "2.11.4"}}, nil
	}
	update := "2.11.4"
	return []Composer{{Version: "2.11.3", Update: &update}}, nil
}

func (s *simulated) syncComposer(upgrade bool, _ func(string)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.composerUpgraded = s.composerUpgraded || upgrade
	return nil
}
