package databases

import (
	"slices"
	"sync"
)

// simulatedState sono dati finti, per sviluppare l'interfaccia.
type simulatedState struct {
	mu       sync.Mutex
	database map[string][]database // per istanza
	user     map[string][]user
}

var fake = simulatedState{database: map[string][]database{}, user: map[string][]user{}}

func size(value int64) *int64 { return &value }

// load va chiamata con mu.
func (s *simulatedState) load(id, app string) []database {
	if _, known := s.database[id]; !known {
		sql := []database{{"mysql", size(31), size(2_490_368), true}, {"negozio", size(48), size(96_468_992), false},
			{"wordpress", size(12), size(18_874_368), false}}
		s.database[id] = map[string][]database{
			"mariadb": sql, "mysql": sql, "redis": {{Name: "db0", ObjectCount: size(128)}},
			"postgresql": {{"postgres", size(0), size(7_864_320), true}, {"gestionale", size(23), size(41_943_040), false}},
			"mongodb":    {{"admin", size(2), size(40_960), true}, {"catalogo", size(5), size(7_340_032), false}},
		}[app]
		if app == "mariadb" || app == "mysql" {
			s.user[id] = []user{{Name: "wordpress", Scope: "localhost", Databases: []string{"wordpress"}, Managed: true}}
		}
	}
	return s.database[id]
}

func (s *simulatedState) databases(id, app string) []database {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.load(id, app))
}

func (s *simulatedState) users(id string) []user {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]user{}, s.user[id]...)
}

func (s *simulatedState) createDatabase(id, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.database[id] = append(s.database[id], database{name, size(0), size(0), false})
	return nil
}

func (s *simulatedState) dropDatabase(id, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.database[id] = slices.DeleteFunc(slices.Clone(s.database[id]), func(d database) bool { return d.Name == name })
	return nil
}

func (s *simulatedState) setUser(id, name string, access []string) error {
	s.dropUser(id, name)
	s.mu.Lock()
	defer s.mu.Unlock()
	access = append([]string{}, access...)
	slices.Sort(access)
	s.user[id] = append(s.user[id], user{Name: name, Scope: "localhost", Databases: access, Managed: true})
	return nil
}

func (s *simulatedState) dropUser(id, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.user[id] = slices.DeleteFunc(slices.Clone(s.user[id]), func(u user) bool { return u.Name == name })
	return nil
}

// simulated sono istanze finte del catalogo di sistema.
func simulated() result {
	s := func(value string) *string { return &value }
	return result{Instances: []instance{
		{
			Engine: "mariadb", AppID: "mariadb11.4", Name: "MariaDB 11.4 LTS",
			Version: s("1:11.4.5+maria~deb12"), ServiceState: s("active"), OK: true, Users: []user{},
			Databases: []database{
				{"information_schema", size(79), size(0), true},
				{"mysql", size(31), size(2_490_368), true},
				{"wordpress", size(12), size(18_874_368), false},
			},
		},
		{
			Engine: "redis", AppID: "redis", Name: "Redis",
			Version: s("7.4.2-1"), ServiceState: s("active"), OK: true, Users: []user{},
			Databases: []database{{Name: "db0", ObjectCount: size(128)}},
		},
	}}
}
