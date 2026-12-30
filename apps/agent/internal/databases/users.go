package databases

import (
	"cmp"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"nyra/agent/internal/protocol"
	"nyra/agent/internal/stack"
	"nyra/agent/internal/system"
)

// user è un utente di un'istanza sotto /nyra. Quelli creati da Nyra entrano
// solo da questo server e vedono solo i database assegnati.
type user struct {
	Name string `json:"name"`
	// Scope: da dove può entrare (MariaDB e MySQL) o il database in cui è definito
	// (MongoDB)
	Scope        string   `json:"scope"`
	Databases    []string `json:"databases"`
	AllDatabases bool     `json:"allDatabases"`
	Managed      bool     `json:"managed"` // si può modificare dal pannello

	grants []grant
}

// grant è un accesso come è scritto in MariaDB e MySQL, dove il nome del
// database è un modello: "a\_b", mentre "a_b" vale anche per "aXb".
type grant struct {
	pattern string
	option  bool // può a sua volta dare accesso ad altri
}

// ownScope è lo scope degli utenti gestiti da Nyra.
var ownScope = map[string]string{"mariadb": "localhost", "mysql": "localhost", "postgresql": "localhost", "mongodb": "admin"}

// reserved sono gli utenti del programma e l'amministratore usato da Nyra.
// nyra-mariadb è l'utente di sistema, a cui MariaDB dà accesso quando nasce.
var reserved = map[string][]string{
	"mariadb":    {"root", "mysql", "mariadb.sys", "public", "nyra-mariadb"},
	"mysql":      {"root", "mysql", "mysql.session", "mysql.sys", "mysql.infoschema"},
	"postgresql": {"postgres", "public", "none"},
	"mongodb":    {"admin"},
}

func isReserved(app, name string) bool { return slices.Contains(reserved[app], strings.ToLower(name)) }

// changes: due modifiche insieme leggerebbero gli stessi permessi di partenza.
var changes sync.Mutex

// ------------------------------------------------------------- operazioni

func manageable(id string) (*stack.Instance, error) {
	instances, err := stack.Instances()
	if err != nil {
		return nil, err
	}
	for _, instance := range instances {
		if instance.ID == id && ownScope[instance.App] != "" {
			return &instance, nil
		}
	}
	return nil, fmt.Errorf("%s non è installato", id)
}

// Check: l'istanza c'è e contiene il database.
func Check(id, name string) error {
	i, err := manageable(id)
	if err != nil {
		return err
	}
	return checkDatabases(*i, []string{name}, nil)
}

// request comune a tutte le modifiche.
func begin(request *protocol.Request) (*stack.Instance, protocol.Object, error) {
	payload := request.Operation.Payload
	instance, err := manageable(payload.String("instanceId"))
	return instance, payload, err
}

// CreateDatabase crea un database e, se richiesto, gli dà un utente: nuovo se
// c'è la password, altrimenti uno che esiste già.
func CreateDatabase(request *protocol.Request) (any, error) {
	i, payload, err := begin(request)
	if err != nil {
		return nil, err
	}
	changes.Lock()
	defer changes.Unlock()
	name := payload.String("name")
	list, err := managedDatabases(*i)
	if err != nil {
		return nil, err
	}
	if slices.ContainsFunc(internal[i.App], func(s string) bool { return strings.EqualFold(s, name) }) {
		return nil, fmt.Errorf("%s è un nome riservato", name)
	}
	// MongoDB non ammette nomi diversi solo per le maiuscole
	if slices.ContainsFunc(list, func(d database) bool { return strings.EqualFold(d.Name, name) }) {
		return nil, fmt.Errorf("il database %s esiste già", name)
	}
	username, password := payload.OptionalString("username"), payload.OptionalString("password")
	var existing *user
	if username != nil {
		if password != nil {
			err = checkNew(*i, *username)
		} else if existing, err = editable(*i, *username); err == nil && existing.AllDatabases {
			existing = nil // vede già tutto
		}
		if err != nil {
			return nil, err
		}
	}
	if err := createDatabase(*i, name); err != nil {
		return nil, err
	}
	switch {
	case username != nil && password != nil:
		err = createUser(*i, *username, *password, []string{name})
	case existing != nil:
		err = setAccess(*i, existing, append(slices.Clone(existing.Databases), name))
	}
	if err != nil { // appena creato e vuoto: si torna a prima
		return nil, errors.Join(err, dropDatabase(*i, name))
	}
	return nil, nil
}

func CreateUser(request *protocol.Request) (any, error) {
	i, payload, err := begin(request)
	if err != nil {
		return nil, err
	}
	changes.Lock()
	defer changes.Unlock()
	name, access := payload.String("username"), payload.Strings("databases")
	if err := checkNew(*i, name); err != nil {
		return nil, err
	}
	if err := checkDatabases(*i, access, nil); err != nil {
		return nil, err
	}
	return nil, createUser(*i, name, payload.String("password"), access)
}

// UpdateUser cambia la password, i database accessibili o entrambi.
func UpdateUser(request *protocol.Request) (any, error) {
	i, payload, err := begin(request)
	if err != nil {
		return nil, err
	}
	changes.Lock()
	defer changes.Unlock()
	u, err := editable(*i, payload.String("username"))
	if err != nil {
		return nil, err
	}
	if payload["databases"] != nil {
		access := payload.Strings("databases")
		if u.AllDatabases {
			return nil, fmt.Errorf("%s ha accesso a tutti i database: si può cambiare solo dalla riga di comando", u.Name)
		}
		if err := checkDatabases(*i, access, u.Databases); err != nil {
			return nil, err
		}
		if err := setAccess(*i, u, access); err != nil {
			return nil, err
		}
	}
	if password := payload.OptionalString("password"); password != nil {
		return nil, setPassword(*i, u.Name, *password)
	}
	return nil, nil
}

func DeleteUser(request *protocol.Request) (any, error) {
	i, payload, err := begin(request)
	if err != nil {
		return nil, err
	}
	changes.Lock()
	defer changes.Unlock()
	u, err := editable(*i, payload.String("username"))
	if err != nil {
		return nil, err
	}
	return nil, dropUser(*i, u.Name)
}

// Drop elimina un database e gli accessi che lo riguardano: altrimenti
// varrebbero per un database futuro con lo stesso nome.
func Drop(i stack.Instance, name string) error {
	changes.Lock()
	defer changes.Unlock()
	names, err := Names(i)
	if err != nil {
		return err
	}
	if !slices.Contains(names, name) {
		return fmt.Errorf("il database %s non esiste in %s", name, i.Name)
	}
	users, err := managedUsers(i)
	if err != nil {
		return err
	}
	if err := dropDatabase(i, name); err != nil {
		return err
	}
	for index := range users {
		u := &users[index]
		if u.Managed && !u.AllDatabases && slices.Contains(u.Databases, name) {
			rest := slices.DeleteFunc(slices.Clone(u.Databases), func(s string) bool { return s == name })
			err = errors.Join(err, setAccess(i, u, rest))
		}
	}
	return err
}

// checkNew: il nome è libero.
func checkNew(i stack.Instance, name string) error {
	if isReserved(i.App, name) {
		return fmt.Errorf("%s è un nome riservato", name)
	}
	users, err := managedUsers(i)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(users, func(u user) bool { return u.Name == name && u.Scope == ownScope[i.App] }) {
		return fmt.Errorf("l'utente %s esiste già", name)
	}
	return nil
}

// editable cerca un utente tra quelli che si possono modificare.
func editable(i stack.Instance, name string) (*user, error) {
	users, err := managedUsers(i)
	if err != nil {
		return nil, err
	}
	for index := range users {
		if users[index].Name == name && users[index].Managed {
			return &users[index], nil
		}
	}
	return nil, fmt.Errorf("l'utente %s non esiste in %s, o non si può modificare da qui", name, i.Name)
}

// checkDatabases: si dà accesso solo a database che esistono, o a cui l'utente
// l'aveva già (current).
func checkDatabases(i stack.Instance, wanted, current []string) error {
	names, err := Names(i)
	if err != nil {
		return err
	}
	for _, name := range wanted {
		if !slices.Contains(names, name) && !slices.Contains(current, name) {
			return fmt.Errorf("il database %s non esiste in %s", name, i.Name)
		}
	}
	return nil
}

// ------------------------------------------------------------- differenze
// tra MariaDB/MySQL, PostgreSQL e MongoDB

func createDatabase(i stack.Instance, name string) error {
	switch {
	case stack.Simulated():
		return fake.createDatabase(i.ID, name)
	case i.App == "mongodb":
		// un database vuoto non esiste: lo fa nascere una collezione
		return mongoRun(i, "db.getSiblingDB("+js(name)+").createCollection('nyra')")
	}
	if i.App == "postgresql" {
		_, err := pgCreate(i, name, name)
		return err
	}
	return sqlRun(i, "CREATE DATABASE "+identifier(name)+" CHARACTER SET utf8mb4")
}

func dropDatabase(i stack.Instance, name string) error {
	switch {
	case stack.Simulated():
		return fake.dropDatabase(i.ID, name)
	case i.App == "mongodb":
		return mongoRun(i, "db.getSiblingDB("+js(name)+").dropDatabase()")
	case i.App == "postgresql":
		return pgDrop(i, name)
	}
	return sqlRun(i, "DROP DATABASE "+identifier(name))
}

func createUser(i stack.Instance, name, password string, access []string) error {
	switch {
	case stack.Simulated():
		return fake.setUser(i.ID, name, access)
	case i.App == "mongodb":
		return mongoRun(i, "db.createUser("+js(map[string]any{"user": name, "pwd": password, "roles": mongoRoles(access)})+")")
	}
	var err error
	if i.App == "postgresql" {
		err = pgRun(i, "postgres", "CREATE ROLE "+pgIdentifier(name)+" LOGIN PASSWORD "+pgLiteral(password))
	} else {
		err = sqlRun(i, "CREATE USER "+account(name)+" IDENTIFIED BY "+literal(password))
	}
	if err != nil {
		return err
	}
	if err := setAccess(i, &user{Name: name}, access); err != nil {
		return errors.Join(err, dropUser(i, name))
	}
	return nil
}

func setPassword(i stack.Instance, name, password string) error {
	switch {
	case stack.Simulated():
		return nil
	case i.App == "mongodb":
		return mongoRun(i, "db.updateUser("+js(name)+", "+js(map[string]any{"pwd": password})+")")
	case i.App == "postgresql":
		return pgRun(i, "postgres", "ALTER ROLE "+pgIdentifier(name)+" PASSWORD "+pgLiteral(password))
	}
	return sqlRun(i, "ALTER USER "+account(name)+" IDENTIFIED BY "+literal(password))
}

func dropUser(i stack.Instance, name string) error {
	switch {
	case stack.Simulated():
		return fake.dropUser(i.ID, name)
	case i.App == "mongodb":
		return mongoRun(i, "db.dropUser("+js(name)+")")
	case i.App == "postgresql":
		return pgDropUser(i, name)
	}
	return sqlRun(i, "DROP USER "+account(name))
}

// setAccess porta gli accessi di u a wanted, lasciando com'erano quelli che
// restano: chi ha solo la lettura non deve guadagnare la scrittura.
func setAccess(i stack.Instance, u *user, wanted []string) error {
	if stack.Simulated() {
		return fake.setUser(i.ID, u.Name, wanted)
	}
	added, removed := []string{}, []string{}
	for _, name := range wanted {
		if !slices.Contains(u.Databases, name) && !slices.Contains(added, name) {
			added = append(added, name)
		}
	}
	for _, name := range u.Databases {
		if !slices.Contains(wanted, name) {
			removed = append(removed, name)
		}
	}
	if i.App == "mongodb" {
		return mongoRun(i, fmt.Sprintf(`{
	const name = %s, removed = %s;
	const roles = db.getUser(name).roles.filter(r => !removed.includes(r.db));
	db.updateUser(name, { roles: roles.concat(%s) });
}`, js(u.Name), js(removed), js(mongoRoles(added))))
	}
	if i.App == "postgresql" {
		return pgSetAccess(i, u.Name, added, removed)
	}
	statements := []string{}
	for _, g := range u.grants {
		if !slices.Contains(removed, unescapePattern(g.pattern)) {
			continue
		}
		if g.option {
			statements = append(statements, "REVOKE GRANT OPTION ON "+identifier(g.pattern)+".* FROM "+account(u.Name))
		}
		statements = append(statements, "REVOKE ALL PRIVILEGES ON "+identifier(g.pattern)+".* FROM "+account(u.Name))
	}
	for _, name := range added {
		statements = append(statements, "GRANT ALL PRIVILEGES ON "+identifier(escapePattern(name))+".* TO "+account(u.Name))
	}
	if len(statements) == 0 {
		return nil
	}
	return sqlRun(i, statements...)
}

func managedUsers(i stack.Instance) ([]user, error) {
	if stack.Simulated() {
		return fake.users(i.ID), nil
	}
	var out []user
	var err error
	switch i.App {
	case "mongodb":
		out, err = mongoUsers(i)
	case "postgresql":
		out, err = pgUsers(i)
	case "mariadb", "mysql":
		out, err = sqlUsers(i)
	}
	if err != nil {
		return nil, err
	}
	out = slices.DeleteFunc(out, func(u user) bool { return isReserved(i.App, u.Name) })
	for index := range out {
		u := &out[index]
		u.Managed = u.Scope == ownScope[i.App] && u.Name != ""
		slices.Sort(u.Databases)
		u.Databases = slices.Compact(u.Databases)
	}
	slices.SortFunc(out, func(a, b user) int {
		return cmp.Or(strings.Compare(a.Name, b.Name), strings.Compare(a.Scope, b.Scope))
	})
	return out, nil
}

// --------------------------------------------------------- MariaDB e MySQL

func sqlAccess(i stack.Instance) []string {
	return []string{"--no-defaults", "--socket=" + i.Socket(), "--user=root"}
}

// sqlRun passa i comandi dallo stdin: tra gli argomenti le password le
// vedrebbero tutti gli utenti del sistema. sql_mode è fissato perché da lui
// dipende il significato di "\" in literal.
func sqlRun(i stack.Instance, statements ...string) error {
	_, err := sqlScript(i, statements...)
	return err
}

func sqlScript(i stack.Instance, statements ...string) (string, error) {
	script := "SET SESSION sql_mode = '';\n" + strings.Join(statements, ";\n") + ";\n"
	return queryInput([]byte(script), i.Client(i.App),
		append(sqlAccess(i), "--default-character-set=utf8mb4", "--binary-mode", "-N", "-B")...)
}

func identifier(name string) string { return "`" + strings.ReplaceAll(name, "`", "``") + "`" }

func literal(text string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(text) + "'"
}

func account(name string) string { return literal(name) + "@'localhost'" }

func escapePattern(name string) string {
	return strings.NewReplacer(`_`, `\_`, `%`, `\%`).Replace(name)
}

func unescapePattern(pattern string) string {
	return strings.NewReplacer(`\_`, `_`, `\%`, `%`).Replace(pattern)
}

// sqlUsers legge i nomi in esadecimale: possono contenere qualunque carattere.
func sqlUsers(i stack.Instance) ([]user, error) {
	accounts := "SELECT 'u', HEX(user), HEX(host), select_priv FROM mysql.user"
	if i.App == "mariadb" {
		accounts += " WHERE is_role = 'N'"
	}
	stdout, err := sqlScript(i, accounts, "SELECT 'g', HEX(user), HEX(host), grant_priv, HEX(db) FROM mysql.db")
	if err != nil {
		return nil, err
	}
	out := []user{}
	for _, line := range strings.Split(stdout, "\n") {
		fields := strings.Split(strings.TrimSuffix(line, "\r"), "\t")
		if len(fields) < 4 {
			continue
		}
		name, scope := unhex(fields[1]), unhex(fields[2])
		if fields[0] == "u" {
			out = append(out, user{Name: name, Scope: scope, Databases: []string{}, AllDatabases: fields[3] == "Y"})
			continue
		}
		index := slices.IndexFunc(out, func(u user) bool { return u.Name == name && u.Scope == scope })
		if index < 0 || len(fields) != 5 {
			continue
		}
		pattern := unhex(fields[4])
		out[index].grants = append(out[index].grants, grant{pattern, fields[3] == "Y"})
		out[index].Databases = append(out[index].Databases, unescapePattern(pattern))
	}
	return out, nil
}

func unhex(text string) string {
	content, _ := hex.DecodeString(text)
	return string(content)
}

// ----------------------------------------------------------------- MongoDB

func js(value any) string {
	content, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return string(content)
}

func mongoRoles(databases []string) []map[string]string {
	out := []map[string]string{}
	for _, name := range databases {
		out = append(out, map[string]string{"role": "readWrite", "db": name}, map[string]string{"role": "dbAdmin", "db": name})
	}
	return out
}

func mongoRun(i stack.Instance, script string) error {
	_, err := mongoFile(i, script+";")
	return err
}

// mongoFile fa leggere lo script da un file: tra gli argomenti le password le
// vedrebbero tutti gli utenti del sistema.
func mongoFile(i stack.Instance, script string) (string, error) {
	login, err := i.MongoLogin()
	if err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp("", "nyra-mongo-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, "script.js")
	if err := os.WriteFile(file, []byte(login+"\n"+script), 0o600); err != nil {
		return "", err
	}
	stdout, stderr, err := system.Exec(nil, i.Client("mongosh"), "--quiet", "--nodb", "--file", file)
	if err == nil {
		return stdout, nil
	}
	// la prima riga è l'errore, le altre dicono in che punto dello script
	message, _, _ := strings.Cut(strings.TrimSpace(cmp.Or(strings.TrimSpace(stderr), stdout, err.Error())), "\n")
	return "", errors.New(message)
}

func mongoUsers(i stack.Instance) ([]user, error) {
	stdout, err := mongoFile(i, `print(JSON.stringify(db.adminCommand({ usersInfo: { forAllDBs: true } }).users.map(u => ({
	name: u.user, scope: u.db, roles: u.roles.map(r => ({ role: r.role, db: r.db })) }))))`)
	if err != nil {
		return nil, err
	}
	var rows []struct {
		Name, Scope string
		Roles       []struct{ Role, DB string }
	}
	if json.Unmarshal([]byte(stdout), &rows) != nil {
		return nil, errors.New("output inatteso da mongosh")
	}
	out := []user{}
	for _, row := range rows {
		u := user{Name: row.Name, Scope: row.Scope, Databases: []string{}}
		for _, role := range row.Roles {
			if slices.Contains(internal["mongodb"], role.DB) { // root, readWriteAnyDatabase…
				u.AllDatabases = true
			} else {
				u.Databases = append(u.Databases, role.DB)
			}
		}
		out = append(out, u)
	}
	return out, nil
}
