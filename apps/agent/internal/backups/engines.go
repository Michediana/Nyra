package backups

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"nyra/agent/internal/sites"
	"nyra/agent/internal/stack"
	"nyra/agent/internal/system"
)

// minFree resta sempre libero: un disco pieno fermerebbe anche i database.
const minFree = 512 << 20

// program è uno strumento dell'istanza da lanciare.
type program struct {
	binary string
	args   []string
	env    []string
}

func (p program) command() *exec.Cmd {
	cmd := exec.Command(p.binary, p.args...)
	cmd.Dir = "/"
	cmd.Env = append(append(os.Environ(), "LC_ALL=C.UTF-8", "HOME=/nonexistent"), p.env...)
	return cmd
}

// run esegue il programma; l'errore riporta la fine di ciò che ha scritto.
func (p program) run(stdin io.Reader, stdout io.Writer) error {
	cmd, stderr := p.command(), &tail{limit: 4096}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, stderr
	err := cmd.Run()
	if err == nil {
		return nil
	}
	if text := strings.TrimSpace(string(stderr.data)); text != "" {
		return fmt.Errorf("%s: %s", filepath.Base(p.binary), text)
	}
	return fmt.Errorf("%s: %w", filepath.Base(p.binary), err)
}

// tail tiene gli ultimi limit byte.
type tail struct {
	limit int
	data  []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.data = append(t.data, p...)
	if excess := len(t.data) - t.limit; excess > 0 {
		t.data = append([]byte(nil), t.data[excess:]...)
	}
	return len(p), nil
}

// freeSpace conta i dati scritti sul disco di path e dà errore prima di riempirlo.
type freeSpace struct {
	path    string
	pending int64
}

func (f *freeSpace) Write(p []byte) (int, error) {
	if f.pending -= int64(len(p)); f.pending < 0 {
		if err := checkFree(f.path, 0); err != nil {
			return 0, err
		}
		f.pending = 64 << 20
	}
	return len(p), nil
}

// cautious scrive un file fermandosi prima di riempire il disco.
type cautious struct {
	file  *os.File
	space freeSpace
}

func (c *cautious) Write(p []byte) (int, error) {
	c.space.path = c.file.Name()
	if _, err := c.space.Write(p); err != nil {
		return 0, err
	}
	return c.file.Write(p)
}

func checkFree(path string, needed int64) error {
	free, err := system.FreeBytes(path)
	if err != nil {
		return err
	}
	if free-needed < minFree {
		return errors.New("spazio su disco insufficiente: ne resterebbero meno di 512 MB")
	}
	return nil
}

// dump scrive la copia compressa di un database in path. database è vuoto per
// Redis, che si copia tutto insieme.
func dump(i stack.Instance, database, path string) (err error) {
	partial := path + ".partial"
	file, err := os.OpenFile(partial, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		file.Close()
		if err != nil {
			os.Remove(partial)
		}
	}()
	if err := checkFree(partial, 0); err != nil {
		return err
	}
	output := &cautious{file: file}
	level := gzip.DefaultCompression
	if i.App == siteFiles {
		level = gzip.BestSpeed // soprattutto immagini, già compresse
	}
	compressed, err := gzip.NewWriterLevel(output, level)
	if err != nil {
		return err
	}
	end := &tail{limit: 512}
	if err := extract(i, database, partial, io.MultiWriter(compressed, end)); err != nil {
		// il programma riferisce solo che la scrittura si è interrotta
		return errors.Join(checkFree(partial, 0), err)
	}
	if err := complete(i.App, end.data); err != nil {
		return err
	}
	if err := errors.Join(compressed.Close(), file.Sync(), file.Close()); err != nil {
		return err
	}
	return os.Rename(partial, path)
}

func extract(i stack.Instance, database, partial string, out io.Writer) error {
	if i.App == siteFiles {
		return sites.Archive(i.Series, out)
	}
	if stack.Simulated() {
		_, err := fmt.Fprintf(out, "-- backup simulato di %s\n-- Dump completed\n", database)
		return err
	}
	switch i.App {
	case "mariadb":
		return program{binary: i.Client("mariadb-dump"), args: append(sqlAccess(i), append(sqlDump, "--databases", "--", database)...)}.run(nil, out)
	case "mysql":
		args := append(sqlAccess(i), append(sqlDump, "--set-gtid-purged=OFF", "--databases", "--", database)...)
		return program{binary: i.Client("mysqldump"), args: args}.run(nil, out)
	case "postgresql":
		return dumpPostgres(i, database, out)
	case "mongodb":
		return withMongo(i, func(access []string) error {
			return program{binary: i.Client("mongodump"), args: append(access, "--quiet", "--db="+database, "--archive")}.run(nil, out)
		})
	}
	return dumpRedis(i, partial, out)
}

// complete verifica che la copia arrivi fino in fondo: i programmi la chiudono
// con una riga riconoscibile.
func complete(engine string, end []byte) error {
	if extensions[engine] == "sql" && !bytes.Contains(end, []byte("-- Dump completed")) {
		return errors.New("la copia è incompleta")
	}
	// un archivio tar finisce con blocchi di zeri: senza, sembrerebbe solo più corto
	if engine == siteFiles && (len(end) == 0 || len(bytes.Trim(end, "\x00")) > 0) {
		return errors.New("la copia è incompleta")
	}
	return nil
}

func sqlAccess(i stack.Instance) []string {
	return []string{"--no-defaults", "--socket=" + i.Socket(), "--user=root", "--default-character-set=utf8mb4", "--max-allowed-packet=1G"}
}

// sqlDump: con --single-transaction il sito continua a scrivere e la copia è
// comunque coerente (solo per le tabelle InnoDB). --databases salva anche il set
// di caratteri del database.
var sqlDump = []string{"--single-transaction", "--quick", "--routines", "--events", "--triggers", "--hex-blob", "--no-tablespaces"}

// withMongo passa la password in un file: tra gli argomenti la vedrebbero tutti
// gli utenti del sistema.
func withMongo(i stack.Instance, use func(access []string) error) error {
	if _, err := os.Stat(i.Client("mongodump")); err != nil {
		return fmt.Errorf("%s è stato installato prima che Nyra includesse gli strumenti di backup: aggiornalo, "+
			"oppure rimuovilo conservando i dati e reinstallalo", i.Name)
	}
	password, err := os.ReadFile(i.MongoPasswordFile())
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "nyra-backup-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	value, err := json.Marshal(strings.TrimSpace(string(password))) // una stringa JSON è anche YAML
	if err != nil {
		return err
	}
	config := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(config, append([]byte("password: "), value...), 0o600); err != nil {
		return err
	}
	return use([]string{"--config=" + config, "--host=127.0.0.1", "--port=" + strconv.Itoa(i.Port),
		"--username=admin", "--authenticationDatabase=admin"})
}

func redisCli(i stack.Instance, args ...string) (program, error) {
	password, err := i.RedisPassword()
	if err != nil {
		return program{}, err
	}
	if plain, err := strconv.Unquote(password); err == nil && strings.HasPrefix(password, `"`) {
		password = plain
	}
	p := program{binary: i.Client("redis-cli"), args: append([]string{"-s", i.Socket(), "--no-auth-warning"}, args...)}
	if password != "" {
		p.env = []string{"REDISCLI_AUTH=" + password}
	}
	return p, nil
}

// dumpRedis passa da un file: su stdout redis-cli lascerebbe in coda il
// segnale di fine della trasmissione.
func dumpRedis(i stack.Instance, partial string, out io.Writer) error {
	raw := strings.TrimSuffix(partial, ".partial") + ".rdb.partial"
	defer os.Remove(raw)
	cli, err := redisCli(i, "--rdb", raw)
	if err != nil {
		return err
	}
	if err := cli.run(nil, io.Discard); err != nil {
		return err
	}
	file, err := os.Open(raw)
	if err != nil {
		return err
	}
	defer file.Close()
	header := make([]byte, 5)
	if _, err := io.ReadFull(file, header); err != nil || string(header) != "REDIS" {
		return errors.New("Redis non ha restituito una copia valida")
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	_, err = io.Copy(out, file)
	return err
}

// open legge un backup decomprimendolo.
func open(path string) (io.Reader, func() error, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	reader, err := gzip.NewReader(file)
	if err != nil {
		file.Close()
		return nil, nil, fmt.Errorf("il file del backup è danneggiato: %w", err)
	}
	return reader, file.Close, nil
}

// verify legge tutto il backup, prima di toccare i dati attuali. gzip contiene
// un codice di controllo.
func verify(b *backup) error {
	reader, closeFile, err := open(b.path)
	if err != nil {
		return err
	}
	defer closeFile()
	end := &tail{limit: 512}
	if _, err := io.Copy(end, reader); err != nil {
		return fmt.Errorf("il file del backup è danneggiato: %w", err)
	}
	return complete(b.Engine, end.data)
}

// load sostituisce il database con il contenuto del backup.
func load(i stack.Instance, b *backup, logLine func(string)) error {
	if stack.Simulated() && i.App != siteFiles {
		return nil
	}
	if i.App == "postgresql" {
		return loadPostgres(i, b, logLine)
	}
	reader, closeFile, err := open(b.path)
	if err != nil {
		return err
	}
	defer closeFile()
	switch i.App {
	case siteFiles:
		// l'archivio si estrae accanto ai file attuali
		return sites.RestoreFiles(i.Series, io.TeeReader(reader, &freeSpace{path: system.WWWRoot()}), logLine)
	case "mariadb", "mysql":
		// binary-mode spegne i comandi del client, come "\!" che apre una shell: nel
		// backup ci sono nomi scelti da chi usa il database, e qui si è root
		client := program{binary: i.Client(i.App), args: append(sqlAccess(i), "--binary-mode", "--batch", "--skip-column-names")}
		script, err := withoutSandbox(reader)
		if err != nil {
			return err
		}
		// una riga che il server ha accettato, scritta come testo, può superare il
		// suo limite. Vale per le connessioni nuove, quindi va alzato prima
		var limit bytes.Buffer
		if err := client.run(strings.NewReader("SELECT @@global.max_allowed_packet;"), &limit); err != nil {
			return err
		}
		previous, err := strconv.Atoi(strings.TrimSpace(limit.String()))
		if err != nil {
			return err
		}
		setLimit := func(value int) error {
			return client.run(strings.NewReader(fmt.Sprintf("SET GLOBAL max_allowed_packet = %d;", value)), io.Discard)
		}
		if err := setLimit(1 << 30); err != nil {
			return err
		}
		restore := func() error {
			drop := "SET foreign_key_checks = 0;\nDROP DATABASE IF EXISTS `" + strings.ReplaceAll(*b.Database, "`", "``") + "`;\n"
			if err := client.run(strings.NewReader(drop), io.Discard); err != nil {
				return err
			}
			return client.run(script, io.Discard)
		}
		return errors.Join(restore(), setLimit(previous))
	case "mongodb":
		name, err := json.Marshal(*b.Database)
		if err != nil {
			return err
		}
		return withMongo(i, func(access []string) error {
			login, err := i.MongoLogin()
			if err != nil {
				return err
			}
			shell := program{binary: i.Client("mongosh"), args: []string{"--quiet", "--nodb", "--eval",
				login + "db.getSiblingDB(" + string(name) + ").dropDatabase()"}}
			if err := shell.run(nil, io.Discard); err != nil {
				return err
			}
			return program{binary: i.Client("mongorestore"), args: append(access, "--quiet", "--stopOnError", "--archive")}.run(reader, io.Discard)
		})
	}
	return loadRedis(i, reader, logLine)
}

// secondo la versione, con o senza la M
var sandboxMarker = regexp.MustCompile(`^/\*M?!999999\\- `)

// withoutSandbox salta la prima riga delle copie di MariaDB, che vieta i comandi
// del client con un comando del client: --binary-mode li vieta già, compreso quello.
func withoutSandbox(reader io.Reader) (io.Reader, error) {
	script := bufio.NewReader(reader)
	start, _ := script.Peek(16)
	if sandboxMarker.Match(start) {
		if _, err := script.ReadString('\n'); err != nil {
			return nil, err
		}
	}
	return script, nil
}

// loadRedis sostituisce il file che Redis legge all'avvio. Se Redis non riparte
// torna quello di prima.
func loadRedis(i stack.Instance, reader io.Reader, logLine func(string)) error {
	settings := map[string]string{}
	for _, name := range []string{"dir", "dbfilename", "appendonly"} {
		cli, err := redisCli(i, "CONFIG", "GET", name)
		if err != nil {
			return err
		}
		var out bytes.Buffer
		if err := cli.run(nil, &out); err != nil {
			return err
		}
		lines := strings.Split(strings.TrimSpace(out.String()), "\n")
		if len(lines) != 2 {
			return fmt.Errorf("risposta inattesa da Redis: %s", strings.TrimSpace(out.String()))
		}
		settings[name] = lines[1]
	}
	if settings["appendonly"] == "yes" {
		return errors.New("con «appendonly yes» Redis ignora il file del backup: disattivalo in " + i.Config("redis.conf") + ", riavvia Redis e riprova")
	}
	// si lavora nella cartella dei dati di Redis, che appartiene a lui: dentro
	// os.Root un suo symlink non porta a scrivere altrove
	folder, err := os.OpenRoot(settings["dir"])
	if err != nil {
		return err
	}
	defer folder.Close()
	info, err := folder.Stat(".")
	if err != nil {
		return err
	}
	const fresh, before = "nyra-restore.rdb", "nyra-before.rdb"
	if err := folder.Remove(fresh); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	defer folder.Remove(fresh)
	file, err := folder.OpenFile(fresh, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(&cautious{file: file}, reader)
	if err == nil {
		if uid, gid, ok := system.Owner(info); ok {
			err = file.Chown(uid, gid)
		}
	}
	if err := errors.Join(err, file.Close()); err != nil {
		return err
	}

	logLine("fermo Redis e sostituisco i dati")
	if err := i.Service("stop"); err != nil {
		return err
	}
	current := settings["dbfilename"]
	err = folder.Rename(current, before)
	existed := err == nil
	if errors.Is(err, os.ErrNotExist) { // vuoto, o mai salvato su disco
		err = nil
	}
	if err == nil {
		err = folder.Rename(fresh, current)
	}
	if err == nil {
		err = i.Service("start")
	}
	if err != nil {
		i.Service("stop")
		undo := folder.Remove(current)
		if existed {
			undo = folder.Rename(before, current)
		}
		if errors.Is(undo, os.ErrNotExist) {
			undo = nil
		}
		return errors.Join(fmt.Errorf("Redis non accetta il backup, tornano i dati di prima: %w", err), undo, i.Service("start"))
	}
	if existed {
		folder.Remove(before)
	}
	return nil
}
