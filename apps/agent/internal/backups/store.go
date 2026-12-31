// Package backups salva e ripristina i database delle istanze sotto /nyra e i
// file dei siti.
//
//	/nyra/backups/<app>/<serie>/<data>_<origine>_<database>.sql.gz
//	/nyra/backups/files/<dominio>/<data>_<origine>.tar.gz
//
// L'elenco si ricava dai nomi dei file: non c'è un indice che possa perdersi o
// non corrispondere. La cartella è leggibile solo da root.
package backups

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"nyra/agent/internal/system"
)

const timeFormat = "20060102T150405Z"

const (
	manual    = "manual"
	scheduled = "scheduled"
	// beforeRestore è la copia di sicurezza fatta prima di un ripristino
	beforeRestore = "restore"
	// beforeDelete è quella fatta prima di eliminare il database
	beforeDelete = "delete"
	// beforeUpdate è un punto di ripristino di WordPress
	beforeUpdate = "wordpress"
)

// siteFiles sta al posto del motore nei backup dei file di un sito, che al posto
// della serie hanno il dominio: /nyra/backups/files/example.com/….tar.gz
const siteFiles = "files"

var extensions = map[string]string{"mariadb": "sql", "mysql": "sql", "postgresql": "dump", "mongodb": "archive", "redis": "rdb", siteFiles: "tar"}

type backup struct {
	ID         string  `json:"id"`
	InstanceID string  `json:"instanceId"`
	Engine     string  `json:"engine"`
	Series     string  `json:"series"`
	Database   *string `json:"database"` // nil: tutta l'istanza (Redis) o tutti i file
	SizeBytes  int64   `json:"sizeBytes"`
	CreatedAt  string  `json:"createdAt"`
	Origin     string  `json:"origin"`
	Local      bool    `json:"local"`  // è su questo server
	Remote     bool    `json:"remote"` // ce n'è una copia fuori, secondo l'ultimo elenco letto

	path string
}

func root() string { return filepath.Join(system.Home(), "backups") }

var fileName = regexp.MustCompile(`^(\d{8}T\d{6}Z)_(manual|scheduled|restore|delete|wordpress)(?:_(.+))?\.(?:sql|dump|archive|rdb|tar)\.gz$`)

// parse ricava un backup dal nome del file, nil se non è uno dei nostri.
func parse(engine, series, name string, size int64) *backup {
	match := fileName.FindStringSubmatch(name)
	if match == nil {
		return nil
	}
	created, err := time.Parse(timeFormat, match[1])
	if err != nil {
		return nil
	}
	out := &backup{
		InstanceID: engine + "@" + series, Engine: engine, Series: series, SizeBytes: size,
		CreatedAt: created.Format(time.RFC3339), Origin: match[2], path: filepath.Join(root(), engine, series, name),
	}
	out.ID = out.InstanceID + "/" + name
	if match[3] != "" {
		database, err := url.PathUnescape(match[3])
		if err != nil {
			return nil
		}
		out.Database = &database
	}
	return out
}

func sortBackups(list []backup) {
	slices.SortFunc(list, func(a, b backup) int {
		return cmp.Or(strings.Compare(b.CreatedAt, a.CreatedAt), strings.Compare(a.ID, b.ID))
	})
}

// all elenca i backup su questo server, dal più recente.
func all() ([]backup, error) {
	files, err := filepath.Glob(filepath.Join(root(), "*", "*", "*.gz"))
	if err != nil {
		return nil, err
	}
	out := []backup{}
	for _, file := range files {
		name, folder := filepath.Base(file), filepath.Dir(file)
		info, err := os.Lstat(file)
		if errors.Is(err, fs.ErrNotExist) { // eliminato nel frattempo
			continue
		}
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			continue
		}
		if item := parse(filepath.Base(filepath.Dir(folder)), filepath.Base(folder), name, info.Size()); item != nil {
			item.Local = true
			out = append(out, *item)
		}
	}
	sortBackups(out)
	return out, nil
}

// lookup cerca un backup tra quelli esistenti, qui o fuori: l'id ricevuto non diventa mai
// un percorso.
func lookup(id string) (*backup, error) {
	list, err := everywhere()
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].ID == id {
			return &list[i], nil
		}
	}
	return nil, errors.New("backup non trovato: potrebbe essere stato eliminato")
}

// place crea la cartella dell'istanza e restituisce il percorso del nuovo file.
func place(engine, series, origin, database string) (string, error) {
	folder := filepath.Join(root(), engine, series)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return "", err
	}
	name := time.Now().UTC().Format(timeFormat) + "_" + origin
	if database != "" {
		name += "_" + escape(database)
	}
	path := filepath.Join(folder, name+"."+extensions[engine]+".gz")
	if _, err := os.Lstat(path); err == nil {
		return "", fmt.Errorf("esiste già un backup con questo nome: %s", path)
	}
	return path, nil
}

// escape lascia leggibili le lettere accentate: codificarle tutte porterebbe un
// nome lungo oltre il massimo per un file.
func escape(database string) string {
	var out strings.Builder
	for _, c := range []byte(database) {
		if c < ' ' || c == 0x7f || strings.IndexByte(`%/\:*?"<>|`, c) >= 0 {
			fmt.Fprintf(&out, "%%%02X", c)
		} else {
			out.WriteByte(c)
		}
	}
	return out.String()
}

// removePartial elimina ciò che resta di un backup interrotto dal riavvio
// dell'agent.
func removePartial() {
	files, _ := filepath.Glob(filepath.Join(root(), "*", "*", "*.partial"))
	for _, file := range files {
		os.Remove(file)
	}
}

// prune tiene gli ultimi keep backup pianificati di ogni database. Quelli
// manuali non si toccano, né quelli dei database che non esistono più.
func prune(instanceID string, databases []string, keep int) (removed []string, err error) {
	list, err := all()
	if err != nil {
		return nil, err
	}
	kept := map[string]int{}
	for _, item := range list {
		database := ""
		if item.Database != nil {
			database = *item.Database
		}
		if item.InstanceID != instanceID || item.Origin != scheduled || !slices.Contains(databases, database) {
			continue
		}
		if kept[database]++; kept[database] > keep {
			if err := os.Remove(item.path); err != nil {
				return removed, err
			}
			removed = append(removed, filepath.Base(item.path))
		}
	}
	return removed, nil
}
