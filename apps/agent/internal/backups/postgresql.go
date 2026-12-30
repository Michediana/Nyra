package backups

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"nyra/agent/internal/databases"
	"nyra/agent/internal/stack"
)

// dumpPostgres usa il formato di pg_restore e non un file SQL, che andrebbe
// eseguito da psql: i suoi comandi, come "\!", aprono una shell. Comprime Nyra.
func dumpPostgres(i stack.Instance, database string, out io.Writer) error {
	return program{binary: i.Client("pg_dump"), args: []string{"--format=custom", "--compress=0", "--no-password",
		"--dbname=" + i.PostgresAccess("postgres", database)}}.run(nil, out)
}

var (
	// le righe dell'elenco sono "3; 3079 16385 EXTENSION - pgcrypto "
	tocEntry = regexp.MustCompile(`^\d+; \d+ \d+ (.+)$`)
	// ciò che va creato come amministratore: molte estensioni lo richiedono, e
	// alcune vogliono il loro schema
	tocAdmin = regexp.MustCompile(`^(EXTENSION|SCHEMA) - `)
	// solo il proprietario di un'estensione può commentarla. Lo schema public c'è
	// già, ma i backup di PostgreSQL 10 lo creano
	tocSkipped = regexp.MustCompile(`^(COMMENT - EXTENSION |SCHEMA - public \S+$)`)
)

// splitTOC divide l'elenco del contenuto di un backup tra ciò che carica
// l'amministratore e ciò che carica l'utente senza privilegi.
func splitTOC(list string) (admin, rest string) {
	for line := range strings.Lines(list) {
		match := tocEntry.FindStringSubmatch(strings.TrimRight(line, "\r\n"))
		switch {
		case match == nil || tocSkipped.MatchString(match[1]):
		case tocAdmin.MatchString(match[1]):
			admin += line
		default:
			rest += line
		}
	}
	return admin, rest
}

func loadPostgres(i stack.Instance, b *backup, logLine func(string)) (err error) {
	// ogni passaggio rilegge il backup dall'inizio
	restore := func(stdout io.Writer, env []string, args ...string) error {
		reader, closeFile, err := open(b.path)
		if err != nil {
			return err
		}
		defer closeFile()
		return program{binary: i.Client("pg_restore"), args: args, env: env}.run(reader, stdout)
	}
	var list bytes.Buffer
	if err := restore(&list, nil, "--list"); err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "nyra-backup-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	admin, rest := splitTOC(list.String())
	adminList, restList := filepath.Join(dir, "admin"), filepath.Join(dir, "rest")
	if err := errors.Join(os.WriteFile(adminList, []byte(admin), 0o600), os.WriteFile(restList, []byte(rest), 0o600)); err != nil {
		return err
	}

	target, err := databases.NewPostgresRestore(i, *b.Database)
	if err != nil {
		return err
	}
	load := func(access, list string, env ...string) error {
		return restore(io.Discard, env, "--exit-on-error", "--no-owner", "--no-privileges", "--no-tablespaces", "--no-password",
			"--use-list="+list, "--dbname="+access)
	}
	if admin != "" {
		err = load(target.Admin(), adminList)
		if err == nil {
			err = target.OwnSchemas()
		}
	}
	if err == nil && rest != "" {
		err = load(target.User(), restList, "PGPASSWORD="+target.Password)
	}
	if err != nil {
		return errors.Join(err, target.Abort())
	}
	logLine("dati caricati: sostituisco il database")
	return target.Commit()
}
