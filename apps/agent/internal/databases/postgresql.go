package databases

import (
	"crypto/rand"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"nyra/agent/internal/stack"
)

// In PostgreSQL ogni tabella appartiene a chi la crea, e gli altri utenti del
// database non la vedono. Perciò ogni database creato da Nyra ha un ruolo
// proprietario, "nyra:<nome>:<caso>", con cui nessuno può entrare: gli utenti ne
// fanno parte e lavorano a suo nome. Dare o togliere l'accesso è aggiungerli o
// toglierli, senza toccare i dati.

const (
	ownerPrefix = "nyra:"
	// restoring riceve i dati di un backup, replaced sono quelli di prima
	restoring = "nyra:restore"
	replaced  = "nyra:old"
)

func pgIdentifier(name string) string { return `"` + strings.ReplaceAll(name, `"`, `""`) + `"` }

// pgLiteral: standard_conforming_strings, fissato da pgScript, lascia "\" com'è.
func pgLiteral(text string) string { return "'" + strings.ReplaceAll(text, "'", "''") + "'" }

func pgHex(column string) string { return "encode(convert_to(" + column + "::text, 'UTF8'), 'hex')" }

// pgScript passa i comandi dallo stdin, come sqlScript. Un comando che fallisce
// finirebbe nel log con la sua password: per questa connessione non si registra.
func pgScript(i stack.Instance, database string, statements ...string) (string, error) {
	script := "SET client_min_messages = error; SET log_statement = 'none'; SET log_min_duration_statement = -1; " +
		"SET log_min_error_statement = panic; SET standard_conforming_strings = on; SET client_encoding = 'UTF8'; " +
		"SET password_encryption = 'scram-sha-256';\n" + strings.Join(statements, ";\n") + ";\n"
	return pgClient(i, database, script, "--set=ON_ERROR_STOP=1")
}

func pgClient(i stack.Instance, database, script string, args ...string) (string, error) {
	return queryInput([]byte(script), i.Client("psql"), append(args, "--no-psqlrc", "--no-password", "--quiet", "--tuples-only",
		"--no-align", "--field-separator=\t", "--dbname="+i.PostgresAccess("postgres", database))...)
}

func pgRun(i stack.Instance, database string, statements ...string) error {
	_, err := pgScript(i, database, statements...)
	return err
}

// pgTogether: tutti i comandi o nessuno. CREATE e DROP DATABASE non si può.
func pgTogether(i stack.Instance, database string, statements ...string) error {
	if len(statements) == 0 {
		return nil
	}
	return pgRun(i, database, slices.Concat([]string{"BEGIN"}, statements, []string{"COMMIT"})...)
}

func pgRows(stdout string, columns int) [][]string {
	out := [][]string{}
	for _, line := range strings.Split(stdout, "\n") {
		if fields := strings.Split(strings.TrimSuffix(line, "\r"), "\t"); len(fields) == columns {
			out = append(out, fields)
		}
	}
	return out
}

// ----------------------------------------------------------------- elenchi

const pgTables = "SELECT encode(convert_to(current_database()::text, 'UTF8'), 'hex'), count(*) FROM pg_catalog.pg_class c " +
	"JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace WHERE c.relkind IN ('r', 'p') AND NOT c.relispartition " +
	"AND n.nspname !~ '^pg_' AND n.nspname <> 'information_schema';\n"

func pgDatabases(i stack.Instance) ([]database, error) {
	stdout, err := pgScript(i, "postgres", "SELECT "+pgHex("datname")+", pg_database_size(oid), datallowconn FROM pg_database "+
		"WHERE NOT datistemplate ORDER BY datname")
	if err != nil {
		return nil, err
	}
	out, script := []database{}, ""
	for _, row := range pgRows(stdout, 3) {
		name := unhex(row[0])
		out = append(out, database{Name: name, SizeBytes: number(row[1])})
		if row[2] == "t" && !strings.ContainsAny(name, "\r\n") {
			access := strings.NewReplacer(`\`, `\\`, `'`, `''`).Replace(i.PostgresAccess("postgres", name))
			script += `\connect -reuse-previous=off '` + access + "'\n" + pgTables
		}
	}
	// le tabelle si contano entrando in ogni database: se con uno non si riesce
	// resta senza numero, e si passa al successivo
	stdout, _ = pgClient(i, "postgres", script)
	for _, row := range pgRows(stdout, 2) {
		if index := slices.IndexFunc(out, func(d database) bool { return d.Name == unhex(row[0]) }); index >= 0 {
			out[index].ObjectCount = number(row[1])
		}
	}
	return out, nil
}

// pgUsers: ha accesso a un database chi fa parte del ruolo proprietario, o chi
// l'ha avuto a mano con GRANT CONNECT.
func pgUsers(i stack.Instance) ([]user, error) {
	stdout, err := pgScript(i, "postgres",
		"SELECT 'u', "+pgHex("r.rolname")+", EXISTS (SELECT FROM pg_roles s WHERE s.rolsuper AND pg_has_role(r.oid, s.oid, 'MEMBER')) "+
			"FROM pg_roles r WHERE r.rolcanlogin",
		"SELECT 'd', "+pgHex("r.rolname")+", "+pgHex("d.datname")+" FROM pg_roles r JOIN pg_database d ON NOT d.datistemplate "+
			"WHERE r.rolcanlogin AND (pg_has_role(r.oid, d.datdba, 'MEMBER') OR EXISTS (SELECT FROM aclexplode(d.datacl) a "+
			"WHERE a.grantee = r.oid AND a.privilege_type = 'CONNECT'))")
	if err != nil {
		return nil, err
	}
	out := []user{}
	for _, row := range pgRows(stdout, 3) {
		name := unhex(row[1])
		if strings.HasPrefix(name, ownerPrefix) { // quello di un ripristino in corso
			continue
		}
		if row[0] == "u" {
			out = append(out, user{Name: name, Scope: ownScope["postgresql"], Databases: []string{}, AllDatabases: row[2] == "t"})
			continue
		}
		index := slices.IndexFunc(out, func(u user) bool { return u.Name == name })
		if database := unhex(row[2]); index >= 0 && !out[index].AllDatabases && !slices.Contains(internal["postgresql"], database) {
			out[index].Databases = append(out[index].Databases, database)
		}
	}
	return out, nil
}

// pgOwners sono i proprietari dei database, per nome del database.
func pgOwners(i stack.Instance) (map[string]string, error) {
	stdout, err := pgScript(i, "postgres", "SELECT "+pgHex("datname")+", "+pgHex("pg_get_userbyid(datdba)")+" FROM pg_database")
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, row := range pgRows(stdout, 2) {
		out[unhex(row[0])] = unhex(row[1])
	}
	return out, nil
}

// ---------------------------------------------------------------- database

var notPlain = regexp.MustCompile(`[^A-Za-z0-9_-]+`)

// pgCreate crea un database, chiuso a tutti, e il suo proprietario. Il nome del
// ruolo è sempre nuovo: uno già usato avrebbe con sé i suoi utenti.
func pgCreate(i stack.Instance, name, label string) (owner string, err error) {
	label = notPlain.ReplaceAllString(label, "_")
	owner = ownerPrefix + label[:min(len(label), 40)] + ":" + strings.ToLower(rand.Text()[:8])
	if err := pgRun(i, "postgres", "CREATE ROLE "+pgIdentifier(owner)+" NOLOGIN"); err != nil {
		return "", err
	}
	if err := pgRun(i, "postgres",
		"CREATE DATABASE "+pgIdentifier(name)+" OWNER "+pgIdentifier(owner)+" TEMPLATE template0 ENCODING 'UTF8'"); err != nil {
		return "", errors.Join(err, pgRun(i, "postgres", "DROP ROLE "+pgIdentifier(owner)))
	}
	err = pgRun(i, "postgres", "REVOKE ALL ON DATABASE "+pgIdentifier(name)+" FROM PUBLIC")
	if err == nil {
		err = pgOwnSchemas(i, name, owner)
	}
	if err != nil {
		return "", errors.Join(err, pgDrop(i, name))
	}
	return owner, nil
}

// pgOwnSchemas dà al proprietario del database gli schemi, tranne quelli delle
// estensioni e "public" dove, da PostgreSQL 15, è già suo.
func pgOwnSchemas(i stack.Instance, database, owner string) error {
	return pgRun(i, database, `DO $nyra$
DECLARE s name;
BEGIN
	FOR s IN SELECT nspname FROM pg_namespace n
		WHERE nspname !~ '^pg_' AND nspname <> 'information_schema' AND pg_get_userbyid(nspowner) <> 'pg_database_owner'
			AND NOT EXISTS (SELECT FROM pg_depend d WHERE d.classid = 'pg_namespace'::regclass AND d.objid = n.oid AND d.deptype = 'e')
	LOOP
		EXECUTE format('ALTER SCHEMA %I OWNER TO %I', s, `+pgLiteral(owner)+`);
	END LOOP;
END $nyra$`)
}

// pgClose impedisce di entrare in un database e chiude le connessioni aperte:
// finché ce ne sono non si può né eliminare né rinominare.
func pgClose(i stack.Instance, name string) error {
	return pgRun(i, "postgres", "ALTER DATABASE "+pgIdentifier(name)+" ALLOW_CONNECTIONS false",
		"SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = "+pgLiteral(name))
}

func pgReopen(i stack.Instance, name string) error {
	return pgRun(i, "postgres", "ALTER DATABASE "+pgIdentifier(name)+" ALLOW_CONNECTIONS true")
}

// pgDrop elimina un database e il suo proprietario, se era di quel solo database.
func pgDrop(i stack.Instance, name string) error {
	owners, err := pgOwners(i)
	if err != nil {
		return err
	}
	owner, exists := owners[name]
	if !exists {
		return fmt.Errorf("il database %s non esiste in %s", name, i.Name)
	}
	delete(owners, name)
	if err := pgClose(i, name); err != nil {
		return errors.Join(err, pgReopen(i, name))
	}
	if err := pgRun(i, "postgres", "DROP DATABASE "+pgIdentifier(name)); err != nil {
		return errors.Join(err, pgReopen(i, name))
	}
	if !strings.HasPrefix(owner, ownerPrefix) {
		return nil
	}
	for _, other := range owners {
		if other == owner {
			return nil
		}
	}
	return pgRun(i, "postgres", "DROP ROLE "+pgIdentifier(owner))
}

// ------------------------------------------------------------------ utenti

// pgJoin: entrando in quel database l'utente prende il ruolo del proprietario,
// così ciò che crea è di tutti quelli che vi accedono.
func pgJoin(name, database, owner string) []string {
	return []string{
		"GRANT " + pgIdentifier(owner) + " TO " + pgIdentifier(name),
		"ALTER ROLE " + pgIdentifier(name) + " IN DATABASE " + pgIdentifier(database) + " SET role = " + pgLiteral(owner),
	}
}

func pgSetAccess(i stack.Instance, name string, added, removed []string) error {
	owners, err := pgOwners(i)
	if err != nil {
		return err
	}
	statements := []string{}
	for _, database := range added {
		if !strings.HasPrefix(owners[database], ownerPrefix) {
			return fmt.Errorf("il database %s non è stato creato da Nyra: in PostgreSQL l'accesso va dato dalla riga di comando", database)
		}
		statements = append(statements, pgJoin(name, database, owners[database])...)
	}
	for _, database := range removed {
		owner, exists := owners[database]
		if !exists { // appena eliminato, con i suoi accessi
			continue
		}
		if owner == name {
			return fmt.Errorf("%s è il proprietario del database %s: il suo accesso si può togliere solo dalla riga di comando", name, database)
		}
		statements = append(statements, "REVOKE ALL ON DATABASE "+pgIdentifier(database)+" FROM "+pgIdentifier(name))
		if !strings.HasPrefix(owner, ownerPrefix) {
			continue
		}
		statements = append(statements, "REVOKE "+pgIdentifier(owner)+" FROM "+pgIdentifier(name),
			"ALTER ROLE "+pgIdentifier(name)+" IN DATABASE "+pgIdentifier(database)+" RESET role")
	}
	return pgTogether(i, "postgres", statements...)
}

// pgDropUser: un utente che possiede ancora qualcosa non si può eliminare. Nei
// database di Nyra passa tutto al proprietario; altrove i dati non si toccano, e
// PostgreSQL dice che cosa resta.
func pgDropUser(i stack.Instance, name string) error {
	owners, err := pgOwners(i)
	if err != nil {
		return err
	}
	for database, owner := range owners {
		if owner == name {
			return fmt.Errorf("%s è il proprietario del database %s: prima cambialo dalla riga di comando", name, database)
		}
	}
	for database, owner := range owners {
		if !strings.HasPrefix(owner, ownerPrefix) {
			continue
		}
		if err := pgTogether(i, database, "REASSIGN OWNED BY "+pgIdentifier(name)+" TO "+pgIdentifier(owner),
			"DROP OWNED BY "+pgIdentifier(name)); err != nil {
			return err
		}
	}
	return pgRun(i, "postgres", "DROP ROLE "+pgIdentifier(name))
}

// -------------------------------------------------------------- ripristino

// PostgresRestore è il ripristino di un database. I dati entrano in uno nuovo,
// che prende il posto dell'altro solo alla fine. Li carica un utente
// temporaneo senza privilegi: un backup contiene funzioni scritte da chi usa il
// database, e come postgres potrebbero prendersi il server.
type PostgresRestore struct {
	i           stack.Instance
	name, owner string

	Password string
}

// NewPostgresRestore va chiuso con Commit o Abort.
func NewPostgresRestore(i stack.Instance, name string) (*PostgresRestore, error) {
	changes.Lock()
	defer changes.Unlock()
	r := &PostgresRestore{i: i, name: name, Password: rand.Text()}
	if err := r.clean(); err != nil { // di un ripristino interrotto
		return nil, err
	}
	owner, err := pgCreate(i, restoring, name)
	if err != nil {
		return nil, err
	}
	r.owner = owner
	if err := pgTogether(i, "postgres", append([]string{"CREATE ROLE " + pgIdentifier(restoring) + " LOGIN PASSWORD " + pgLiteral(r.Password)},
		pgJoin(restoring, restoring, owner)...)...); err != nil {
		return nil, errors.Join(err, r.clean())
	}
	return r, nil
}

// Admin e User sono le due connessioni al database da riempire.
func (r *PostgresRestore) Admin() string { return r.i.PostgresAccess("postgres", restoring) }
func (r *PostgresRestore) User() string  { return r.i.PostgresAccess(restoring, restoring) }

// OwnSchemas va chiamata dopo aver creato gli schemi come amministratore.
func (r *PostgresRestore) OwnSchemas() error { return pgOwnSchemas(r.i, restoring, r.owner) }

// clean elimina ciò che è servito al ripristino. replaced c'è ancora solo se ci
// si è interrotti dopo lo scambio: i dati nuovi sono già al loro posto.
func (r *PostgresRestore) clean() error {
	owners, err := pgOwners(r.i)
	if err != nil {
		return err
	}
	for _, name := range []string{restoring, replaced} {
		if _, exists := owners[name]; exists {
			err = errors.Join(err, pgDrop(r.i, name))
		}
	}
	return errors.Join(err, pgRun(r.i, "postgres", "DROP ROLE IF EXISTS "+pgIdentifier(restoring)))
}

func (r *PostgresRestore) Abort() error {
	changes.Lock()
	defer changes.Unlock()
	return r.clean()
}

// Commit mette il database nuovo al posto di quello di prima, con gli stessi
// utenti. Se non riesce resta quello di prima.
func (r *PostgresRestore) Commit() error {
	changes.Lock()
	defer changes.Unlock()
	owners, err := pgOwners(r.i)
	if err != nil {
		return errors.Join(err, r.clean())
	}
	users, err := pgUsers(r.i)
	if err != nil {
		return errors.Join(err, r.clean())
	}
	_, exists := owners[r.name]
	statements := []string{"DROP ROLE " + pgIdentifier(restoring)}
	if exists {
		statements = append(statements, "ALTER DATABASE "+pgIdentifier(r.name)+" RENAME TO "+pgIdentifier(replaced))
	}
	statements = append(statements, "ALTER DATABASE "+pgIdentifier(restoring)+" RENAME TO "+pgIdentifier(r.name))
	for _, u := range users {
		if slices.Contains(u.Databases, r.name) {
			statements = append(statements, pgJoin(u.Name, r.name, r.owner)...)
		}
	}
	if exists {
		err = pgClose(r.i, r.name)
	}
	if err == nil {
		err = pgTogether(r.i, "postgres", statements...)
	}
	if err != nil {
		if exists {
			err = errors.Join(err, pgReopen(r.i, r.name))
		}
		return errors.Join(err, r.clean())
	}
	return r.clean()
}
