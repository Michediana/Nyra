// Package databases elenca i database degli engine installati dal catalogo.
package databases

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"nyra/agent/internal/packages"
	"nyra/agent/internal/protocol"
	"nyra/agent/internal/stack"
	"nyra/agent/internal/system"
)

type database struct {
	Name        string `json:"name"`
	ObjectCount *int64 `json:"objectCount"` // tabelle, chiavi o collezioni
	SizeBytes   *int64 `json:"sizeBytes"`
	System      bool   `json:"system"` // del programma stesso, non dell'utente
}

type instance struct {
	Engine       string     `json:"engine"`
	AppID        string     `json:"appId"`
	Name         string     `json:"name"`
	Version      *string    `json:"version"`
	ServiceState *string    `json:"serviceState"`
	Managed      bool       `json:"managed"` // sotto /nyra: se ne può fare il backup
	OK           bool       `json:"ok"`
	Error        *string    `json:"error"`
	Port         *int       `json:"port"`  // solo sotto /nyra
	Users        []user     `json:"users"` // solo sotto /nyra
	Databases    []database `json:"databases"`
}

type result struct {
	Instances []instance `json:"instances"`
}

// engines associa la famiglia del catalogo al modo di elencarne i database.
var engines = map[string]func() ([]database, error){
	"mariadb": func() ([]database, error) { return sqlDatabases("mariadb", "mysql") },
	"mysql":   func() ([]database, error) { return sqlDatabases("mysql") },
	"redis":   redisDatabases,
	"mongodb": mongoDatabases,
}

// managedEngines fa lo stesso per le istanze sotto /nyra: ognuna ha il proprio
// client e il proprio socket.
var managedEngines = map[string]func(stack.Instance) ([]database, error){
	"mariadb": func(i stack.Instance) ([]database, error) {
		return sqlQueryWith(i.Client("mariadb"), sqlAccess(i)...)
	},
	"mysql": func(i stack.Instance) ([]database, error) {
		return sqlQueryWith(i.Client("mysql"), sqlAccess(i)...)
	},
	"postgresql": pgDatabases,
	"mongodb":    managedMongo,
	"redis":      managedRedis,
}

func Instances(*protocol.Request) (any, error) {
	out := result{Instances: []instance{}}
	if packages.Simulated() {
		out = simulated()
	} else if err := fromCatalog(&out); err != nil {
		return nil, err
	}
	managed, err := stack.Instances()
	if err != nil {
		return nil, err
	}
	for _, current := range managed {
		if managedEngines[current.App] == nil {
			continue
		}
		item := instance{
			Engine: current.App, AppID: current.ID, Name: current.Name, OK: true, Managed: true,
			Version: &current.Version, ServiceState: current.ServiceState,
		}
		item.Port = &current.Port
		if item.Databases, err = managedDatabases(current); err == nil {
			item.Users, err = managedUsers(current)
		}
		if err != nil {
			message := err.Error()
			item.OK, item.Error, item.Databases = false, &message, []database{}
		}
		if item.Users == nil {
			item.Users = []user{}
		}
		out.Instances = append(out.Instances, item)
	}
	return out, nil
}

// fromCatalog aggiunge gli engine installati nel sistema.
func fromCatalog(out *result) error {
	status, err := packages.CurrentStatus()
	if err != nil {
		return err
	}
	installed := map[string]packages.AppStatus{}
	for _, app := range status.Apps {
		if app.Installed {
			installed[app.ID] = app
		}
	}
	for _, app := range packages.Catalog {
		list, known := engines[app.Family]
		current, ok := installed[app.ID]
		if !known || !ok {
			continue
		}
		item := instance{
			Engine: app.Family, AppID: app.ID, Name: app.Name, OK: true, Users: []user{},
			Version: current.InstalledVersion, ServiceState: current.ServiceState,
		}
		// un engine fermo non deve nascondere gli altri
		if item.Databases, err = list(); err != nil {
			message := err.Error()
			item.OK, item.Error, item.Databases = false, &message, []database{}
		}
		markSystem(app.Family, item.Databases)
		out.Instances = append(out.Instances, item)
	}
	return nil
}

func managedDatabases(i stack.Instance) ([]database, error) {
	if stack.Simulated() {
		return fake.databases(i.ID, i.App), nil
	}
	list, err := managedEngines[i.App](i)
	markSystem(i.App, list)
	return list, err
}

func markSystem(app string, list []database) {
	for i := range list {
		list[i].System = slices.Contains(internal[app], list[i].Name)
	}
}

// internal sono i database del programma stesso, non dell'utente.
var internal = map[string][]string{
	"mariadb":    {"information_schema", "performance_schema", "mysql", "sys"},
	"mysql":      {"information_schema", "performance_schema", "mysql", "sys"},
	"postgresql": {"postgres", "template0", "template1", restoring, replaced},
	"mongodb":    {"admin", "config", "local"},
}

// Names elenca i database creati dagli utenti in un'istanza sotto /nyra.
func Names(i stack.Instance) ([]string, error) {
	list, err := managedDatabases(i)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, item := range list {
		if !item.System {
			out = append(out, item.Name)
		}
	}
	return out, nil
}

// La LEFT JOIN include anche i database senza tabelle.
const sqlQuery = "SELECT s.schema_name, COUNT(t.table_name), COALESCE(SUM(t.data_length + t.index_length), 0) " +
	"FROM information_schema.schemata s " +
	"LEFT JOIN information_schema.tables t ON t.table_schema = s.schema_name " +
	"GROUP BY s.schema_name ORDER BY s.schema_name"

// sqlDatabases usa il primo client che funziona: MariaDB 11 lo chiama
// "mariadb". L'accesso è quello di root via socket, senza password.
func sqlDatabases(clients ...string) ([]database, error) {
	var failure error
	for _, client := range clients {
		out, err := sqlQueryWith(client)
		if err == nil {
			return out, nil
		}
		if failure == nil {
			failure = err
		}
	}
	return nil, failure
}

func sqlQueryWith(client string, args ...string) ([]database, error) {
	stdout, err := query(client, append(args, "--default-character-set=utf8mb4", "-N", "-B", "-e", sqlQuery)...)
	if err != nil {
		return nil, err
	}
	out := []database{}
	for _, line := range strings.Split(stdout, "\n") {
		if fields := strings.Split(strings.TrimSuffix(line, "\r"), "\t"); len(fields) == 3 {
			out = append(out, database{Name: fields[0], ObjectCount: number(fields[1]), SizeBytes: number(fields[2])})
		}
	}
	return out, nil
}

var redisLine = regexp.MustCompile(`(?m)^(db\d+):keys=(\d+)`)

func redisDatabases() ([]database, error) {
	stdout, err := query("redis-cli", "INFO", "keyspace")
	if err != nil {
		return nil, err
	}
	return redisKeyspace(stdout)
}

// managedRedis passa la password dallo stdin: tra gli argomenti la vedrebbero
// tutti gli utenti del sistema.
func managedRedis(i stack.Instance) ([]database, error) {
	password, err := i.RedisPassword()
	if err != nil {
		return nil, err
	}
	input := "INFO keyspace\n"
	if password != "" {
		input = "AUTH " + password + "\n" + input
	}
	stdout, err := queryInput([]byte(input), i.Client("redis-cli"), "-s", i.Socket())
	if err != nil {
		return nil, err
	}
	return redisKeyspace(stdout)
}

func redisKeyspace(stdout string) ([]database, error) {
	// con una password impostata redis-cli stampa l'errore ma esce con 0
	if !strings.Contains(stdout, "# Keyspace") {
		return nil, errors.New(strings.TrimSpace(stdout))
	}
	out := []database{}
	for _, match := range redisLine.FindAllStringSubmatch(stdout, -1) {
		out = append(out, database{Name: match[1], ObjectCount: number(match[2])})
	}
	return out, nil
}

// EJSON "relaxed" scrive sizeOnDisk come numero semplice.
const mongoScript = `EJSON.stringify(db.adminCommand("listDatabases").databases.map(d => ({` +
	`name: d.name, sizeOnDisk: Number(d.sizeOnDisk), ` +
	`collections: db.getSiblingDB(d.name).getCollectionNames().length` +
	`})), { relaxed: true })`

func mongoDatabases() ([]database, error) {
	return mongoQuery("mongosh", "--quiet", "--eval", mongoScript)
}

func managedMongo(i stack.Instance) ([]database, error) {
	login, err := i.MongoLogin()
	if err != nil {
		return nil, err
	}
	return mongoQuery(i.Client("mongosh"), "--quiet", "--nodb", "--eval", login+mongoScript)
}

func mongoQuery(client string, args ...string) ([]database, error) {
	stdout, err := query(client, args...)
	if err != nil {
		return nil, err
	}
	var rows []struct {
		Name        string
		SizeOnDisk  *float64
		Collections *int64
	}
	if json.Unmarshal([]byte(stdout), &rows) != nil {
		return nil, errors.New("output inatteso da mongosh")
	}
	out := []database{}
	for _, row := range rows {
		item := database{Name: row.Name, ObjectCount: row.Collections}
		if row.SizeOnDisk != nil {
			size := int64(*row.SizeOnDisk)
			item.SizeBytes = &size
		}
		out = append(out, item)
	}
	return out, nil
}

func query(binary string, args ...string) (string, error) {
	return queryInput(nil, binary, args...)
}

func queryInput(input []byte, binary string, args ...string) (string, error) {
	stdout, stderr, err := system.Exec(input, binary, args...)
	if err == nil {
		return stdout, nil
	}
	if text := strings.TrimSpace(stderr); text != "" {
		return "", errors.New(text)
	}
	return "", fmt.Errorf("%s: %w", binary, err)
}

func number(text string) *int64 {
	value, err := strconv.ParseInt(text, 10, 64)
	if err != nil {
		return nil
	}
	return &value
}
