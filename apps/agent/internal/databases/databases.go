// Package databases elenca i database degli engine installati dal catalogo.
package databases

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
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
}

type instance struct {
	Engine       string     `json:"engine"`
	AppID        string     `json:"appId"`
	Name         string     `json:"name"`
	Version      *string    `json:"version"`
	ServiceState *string    `json:"serviceState"`
	OK           bool       `json:"ok"`
	Error        *string    `json:"error"`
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
		return sqlQueryWith(i.Client("mariadb"), "--no-defaults", "--socket="+i.Socket(), "--user=root")
	},
	"mysql": func(i stack.Instance) ([]database, error) {
		return sqlQueryWith(i.Client("mysql"), "--no-defaults", "--socket="+i.Socket(), "--user=root")
	},
	"mongodb": managedMongo,
	"redis":   managedRedis,
}

func Instances(*protocol.Request) (any, error) {
	if packages.Simulated() {
		return simulated(), nil
	}
	status, err := packages.CurrentStatus()
	if err != nil {
		return nil, err
	}
	installed := map[string]packages.AppStatus{}
	for _, app := range status.Apps {
		if app.Installed {
			installed[app.ID] = app
		}
	}
	out := result{Instances: []instance{}}
	for _, app := range packages.Catalog {
		list, known := engines[app.Family]
		current, ok := installed[app.ID]
		if !known || !ok {
			continue
		}
		item := instance{
			Engine: app.Family, AppID: app.ID, Name: app.Name, OK: true,
			Version: current.InstalledVersion, ServiceState: current.ServiceState,
		}
		// un engine fermo non deve nascondere gli altri
		if item.Databases, err = list(); err != nil {
			message := err.Error()
			item.OK, item.Error, item.Databases = false, &message, []database{}
		}
		out.Instances = append(out.Instances, item)
	}
	managed, err := stack.Instances()
	if err != nil {
		return nil, err
	}
	for _, current := range managed {
		list, known := managedEngines[current.App]
		if !known {
			continue
		}
		item := instance{
			Engine: current.App, AppID: current.ID, Name: current.Name, OK: true,
			Version: &current.Version, ServiceState: current.ServiceState,
		}
		if item.Databases, err = list(current); err != nil {
			message := err.Error()
			item.OK, item.Error, item.Databases = false, &message, []database{}
		}
		out.Instances = append(out.Instances, item)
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
			out = append(out, database{fields[0], number(fields[1]), number(fields[2])})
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

// managedMongo fa leggere la password a mongosh: tra gli argomenti la vedrebbero
// tutti gli utenti del sistema.
func managedMongo(i stack.Instance) ([]database, error) {
	file, err := json.Marshal(i.MongoPasswordFile())
	if err != nil {
		return nil, err
	}
	login := fmt.Sprintf(`db = connect("mongodb://127.0.0.1:%d/admin", "admin", require("fs").readFileSync(%s, "utf8").trim()); `, i.Port, file)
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

// simulated sono dati finti per sviluppare l'interfaccia.
func simulated() result {
	n := func(value int64) *int64 { return &value }
	s := func(value string) *string { return &value }
	return result{Instances: []instance{
		{
			Engine: "mariadb", AppID: "mariadb11.4", Name: "MariaDB 11.4 LTS",
			Version: s("1:11.4.5+maria~deb12"), ServiceState: s("active"), OK: true,
			Databases: []database{
				{"information_schema", n(79), n(0)},
				{"mysql", n(31), n(2_490_368)},
				{"wordpress", n(12), n(18_874_368)},
			},
		},
		{
			Engine: "redis", AppID: "redis", Name: "Redis",
			Version: s("7.4.2-1"), ServiceState: s("active"), OK: true,
			Databases: []database{{Name: "db0", ObjectCount: n(128)}},
		},
	}}
}
