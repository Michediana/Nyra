package files

import (
	"cmp"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"

	"nyra/agent/internal/jobs"
	"nyra/agent/internal/protocol"
	"nyra/agent/internal/system"
)

// Il cestino è una cartella leggibile solo da root. Ogni elemento sta in
// <id>/item, con ciò che serve a ripristinarlo in <id>/info.json: vi entra e ne
// esce con un rename, immediato anche per le cartelle grandi.
const (
	trashedItem      = "item"
	trashInfo        = "info.json"
	purgePrefix      = ".purge-"
	defaultTrashDays = 30
	// shownTrash: quanti elementi entrano in una risposta
	shownTrash = 2000
	// trashSizeBudget: oltre, le dimensioni mancanti restano per la volta dopo
	trashSizeBudget = 4 * time.Second
)

var errNoTrash = errors.New("qui il cestino non è disponibile: si può solo eliminare definitivamente")

// trashMu protegge gli spostamenti dentro e fuori dal cestino.
var trashMu sync.Mutex

type trashEntry struct {
	ID        string `json:"id"`
	Path      string `json:"path"` // da dove viene
	Type      string `json:"type"`
	Size      *int64 `json:"size"`
	DeletedAt string `json:"deletedAt"`
	DeletedBy string `json:"deletedBy"`
}

type trashRecord struct {
	trashEntry
	// InSites: gli altri ruoli vedono solo ciò che era davvero nella cartella dei siti
	InSites bool `json:"inSites"`
	// SiteUID è l'utente del sito da cui viene: se cambia, i file passano a quello nuovo
	SiteUID int `json:"siteUid"`
}

func trashRoot() string             { return filepath.Join(system.Home(), "panel", "trash") }
func trashSettings() string         { return filepath.Join(system.Home(), "panel", "trash.json") }
func trashFolder(id string) string  { return filepath.Join(trashRoot(), id) }
func (r *trashRecord) save() error  { return writeJSON(filepath.Join(trashFolder(r.ID), trashInfo), r) }
func (r *trashRecord) item() string { return filepath.Join(trashFolder(r.ID), trashedItem) }

func writeJSON(name string, value any) error {
	content, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return system.WriteAtomic(name, content, 0o600)
}

// readTrashed restituisce ErrNotExist se l'elemento non è (più) nel cestino.
func readTrashed(id string) (*trashRecord, error) {
	content, err := os.ReadFile(filepath.Join(trashFolder(id), trashInfo))
	if err != nil {
		return nil, err
	}
	var record trashRecord
	if err := json.Unmarshal(content, &record); err != nil {
		return nil, err
	}
	record.ID = id
	_, err = os.Lstat(record.item())
	return &record, err
}

// canTrash dice se da una cartella si può spostare nel cestino: un rename non
// attraversa i dischi, e copiare tutto prima di eliminare sarebbe lento.
func (a *access) canTrash(name string) bool {
	folder := filepath.Join(a.real, name)
	info, err := os.Stat(folder)
	if err != nil || insideTrash(resolved(folder)) {
		return false
	}
	for target := trashRoot(); ; target = filepath.Dir(target) {
		trash, err := os.Stat(target)
		if err == nil {
			return device(info) == device(trash)
		}
		if !errors.Is(err, fs.ErrNotExist) || filepath.Dir(target) == target {
			return false
		}
	}
}

func insideTrash(folder string) bool {
	root := resolved(trashRoot())
	return folder == root || within(root, folder)
}

// Trash sposta un file o una cartella nel cestino.
func Trash(request *protocol.Request) (any, error) {
	target := request.Operation.Payload.String("path")
	if _, ok := parseVolumePath(target); ok {
		return nil, errNoTrash
	}
	a, err := open(request)
	if err != nil {
		return nil, describe(err)
	}
	defer a.Close()
	name, err := a.resolveEntry(target)
	if err != nil {
		return nil, err
	}
	trashMu.Lock()
	defer trashMu.Unlock()
	return nil, describe(a.trash(name, target, request.Identity.Username))
}

// trash va chiamata con trashMu.
func (a *access) trash(name, virtual, username string) error {
	info, err := a.Lstat(name)
	if err != nil {
		return err
	}
	real := filepath.Join(a.real, name)
	if info.IsDir() || info.Mode()&fs.ModeSymlink != 0 {
		if err := checkDeletable(real); err != nil {
			return err
		}
	}
	origin := resolved(filepath.Dir(real))
	if insideTrash(origin) {
		return errors.New("è già nel cestino: usa la pagina Cestino")
	}
	described := describeEntry(path.Base(virtual), info)
	record := trashRecord{
		trashEntry: trashEntry{ID: rand.Text(), Path: virtual, Type: described.Type, Size: described.Size,
			DeletedAt: isoTime(time.Now()), DeletedBy: username},
		InSites: within(resolved(system.WWWRoot()), filepath.Join(origin, filepath.Base(real))),
	}
	owner, err := siteOwner(real)
	if err != nil {
		return err
	}
	if owner != nil {
		record.SiteUID = owner.uid
	}

	if err := os.MkdirAll(filepath.Dir(trashRoot()), 0o755); err != nil {
		return err
	}
	if err := os.Mkdir(trashRoot(), 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	folder := trashFolder(record.ID)
	if err := os.Mkdir(folder, 0o700); err != nil {
		return err
	}
	// prima le informazioni: se l'agent si ferma a metà il file non resta senza origine
	err = record.save()
	if err == nil {
		err = a.moveEntry(name, folder, false)
	}
	if err != nil {
		// Remove e non RemoveAll: se il file fosse già dentro deve restarci
		os.Remove(filepath.Join(folder, trashInfo))
		os.Remove(folder)
		if isCrossDevice(err) {
			return errNoTrash
		}
	}
	return err
}

// moveEntry sposta name nella cartella folder del cestino, o al contrario con
// restore. Passa dalle cartelle già aperte: il codice di un sito non può
// scambiarle nel frattempo con un symlink.
func (a *access) moveEntry(name, folder string, restore bool) error {
	outside, err := a.OpenFile(filepath.Dir(name), os.O_RDONLY|nonBlocking, 0)
	if err != nil {
		return err
	}
	defer outside.Close()
	inside, err := os.Open(folder)
	if err != nil {
		return err
	}
	defer inside.Close()
	real, trashed := filepath.Join(a.real, name), filepath.Join(folder, trashedItem)
	if restore {
		return renameBetween(inside, trashed, outside, real)
	}
	return renameBetween(outside, real, inside, trashed)
}

func visibleTo(request *protocol.Request, record *trashRecord) bool {
	return isAdmin(request) || record.InSites
}

// trashed legge tutto il cestino, dal più recente.
func trashed() ([]*trashRecord, error) {
	folders, err := os.ReadDir(trashRoot())
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var records []*trashRecord
	for _, folder := range folders {
		if strings.HasPrefix(folder.Name(), ".") {
			continue
		}
		if record, err := readTrashed(folder.Name()); err == nil {
			records = append(records, record)
		} else if !errors.Is(err, fs.ErrNotExist) {
			log.Printf("trash: %s: %v", folder.Name(), err)
		}
	}
	slices.SortFunc(records, func(a, b *trashRecord) int {
		return cmp.Or(cmp.Compare(b.DeletedAt, a.DeletedAt), cmp.Compare(a.Path, b.Path))
	})
	return records, nil
}

func TrashList(request *protocol.Request) (any, error) {
	records, err := trashed()
	if err != nil {
		return nil, describe(err)
	}
	result := struct {
		Items     []trashEntry `json:"items"`
		Count     int          `json:"count"`
		SizeBytes int64        `json:"sizeBytes"`
		Days      int          `json:"days"`
	}{Items: []trashEntry{}, Days: trashDays()}
	deadline := time.Now().Add(trashSizeBudget)
	for _, record := range records {
		if !visibleTo(request, record) {
			continue
		}
		// le cartelle si misurano la prima volta che si apre il cestino
		if record.Size == nil && record.Type == "directory" && time.Now().Before(deadline) {
			record.measure(deadline)
		}
		result.Count++
		if record.Size != nil {
			result.SizeBytes += *record.Size
		}
		if len(result.Items) < shownTrash {
			result.Items = append(result.Items, record.trashEntry)
		}
	}
	return result, nil
}

func (r *trashRecord) measure(deadline time.Time) {
	root, err := os.OpenRoot(r.item())
	if err != nil {
		return
	}
	size, complete := treeSize(root, deadline)
	root.Close()
	if !complete {
		return
	}
	r.Size = &size
	trashMu.Lock()
	defer trashMu.Unlock()
	if _, err := os.Lstat(r.item()); err == nil {
		if err := r.save(); err != nil {
			log.Printf("trash: %v", err)
		}
	}
}

type restoreResult struct {
	Path *string `json:"path"` // nil: il nome è già occupato e non è stato fatto nulla
}

// TrashRestore rimette un elemento dov'era, con permessi e proprietario di prima.
func TrashRestore(request *protocol.Request) (any, error) {
	id := request.Operation.Payload.String("id")
	trashMu.Lock()
	defer trashMu.Unlock()
	record, err := readTrashed(id)
	if errors.Is(err, fs.ErrNotExist) || err == nil && !visibleTo(request, record) {
		return nil, errors.New("non è più nel cestino")
	}
	if err != nil {
		return nil, describe(err)
	}
	a, err := open(request)
	if err != nil {
		return nil, describe(err)
	}
	defer a.Close()
	target := record.Path
	name, err := a.resolveEntry(target)
	if err != nil {
		return nil, err
	}
	switch _, err := a.Lstat(name); {
	case errors.Is(err, fs.ErrNotExist):
		if err := a.makeFolders(filepath.Dir(name)); err != nil {
			return nil, describe(err)
		}
	case err != nil:
		return nil, describe(err)
	default:
		switch request.Operation.Payload.String("onConflict") {
		case "ask":
			return restoreResult{}, nil
		case "replace": // anche quello che c'è adesso resta recuperabile
			if err := a.trash(name, target, request.Identity.Username); err != nil {
				return nil, describe(err)
			}
		case "rename":
			if target, name, err = a.freeName(target); err != nil {
				return nil, describe(err)
			}
		}
	}
	folder := trashFolder(id)
	if err := a.moveEntry(name, folder, true); err != nil {
		if isCrossDevice(err) {
			err = errors.New("la cartella di origine ora è su un altro disco: non si può ripristinare lì")
		}
		return nil, describe(err)
	}
	if err := os.RemoveAll(folder); err != nil { // ormai c'è solo info.json
		log.Printf("trash: %v", err)
	}
	// se il sito è stato ricreato ha un utente diverso da quello di prima
	owner, err := siteOwner(filepath.Join(a.real, name))
	if err == nil && owner != nil && owner.uid != record.SiteUID {
		err = a.adopt(name)
	}
	if err != nil {
		return nil, fmt.Errorf("ripristinato, ma non è stato possibile assegnarlo al sito: %w", describe(err))
	}
	return restoreResult{&target}, nil
}

// makeFolders ricrea le cartelle eliminate dopo l'elemento da ripristinare.
func (a *access) makeFolders(name string) error {
	first, current := "", "."
	if name == "." {
		return nil
	}
	for _, segment := range strings.Split(name, string(filepath.Separator)) {
		current = filepath.Join(current, segment)
		switch err := a.Mkdir(current, 0o755); {
		case err == nil && first == "":
			first = current
		case err != nil && !errors.Is(err, fs.ErrExist):
			return err
		}
	}
	if first == "" {
		return nil
	}
	return a.adopt(first)
}

// freeName aggiunge " (ripristinato)" prima dell'estensione.
func (a *access) freeName(virtual string) (target, name string, err error) {
	directory, base := path.Split(virtual)
	extension := path.Ext(base)
	if extension == base { // .htaccess
		extension = ""
	}
	stem := strings.TrimSuffix(base, extension)
	for i := 1; i <= 1000; i++ {
		suffix := " (ripristinato)"
		if i > 1 {
			suffix = fmt.Sprintf(" (ripristinato %d)", i)
		}
		target = path.Join(directory, stem+suffix+extension)
		if name, err = a.resolve(target); err != nil {
			return "", "", err
		}
		if err = a.ensureFree(name); !errors.Is(err, errExists) {
			return target, name, err
		}
	}
	return "", "", errExists
}

// TrashDelete elimina definitivamente, in background. Gli elementi che nel
// frattempo non ci sono più vengono ignorati.
func TrashDelete(request *protocol.Request) (any, error) {
	ids := request.Operation.Payload.Strings("ids")
	job, err := deletions.Start(&fileJob{}, []jobs.Step{{Label: "Elimino dal cestino", Run: func(func(string)) error {
		var failure error
		for _, id := range ids {
			if err := purge(id, func(r *trashRecord) bool { return visibleTo(request, r) }); err != nil {
				failure = err // gli altri si possono eliminare comunque
			}
		}
		return describe(failure)
	}}}, nil)
	if err != nil {
		return nil, err
	}
	return deleteResult{&job.JobID}, nil
}

// purge toglie prima l'elemento dal cestino e poi ne cancella il contenuto: a
// metà non lo si può ripristinare, e se l'agent si ferma si finisce alla partenza.
func purge(id string, allowed func(*trashRecord) bool) error {
	doomed := filepath.Join(trashRoot(), purgePrefix+id)
	moved, err := func() (bool, error) {
		trashMu.Lock()
		defer trashMu.Unlock()
		record, err := readTrashed(id)
		if errors.Is(err, fs.ErrNotExist) || err == nil && !allowed(record) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		return true, os.Rename(trashFolder(id), doomed)
	}()
	if err != nil || !moved {
		return err
	}
	return os.RemoveAll(doomed)
}

type trashConfig struct {
	Days int `json:"days"` // 0: mai
}

func trashDays() int {
	config := trashConfig{Days: defaultTrashDays}
	content, err := os.ReadFile(trashSettings())
	if err == nil {
		err = json.Unmarshal(content, &config)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Printf("trash: %v", err)
		return 0 // nel dubbio non si elimina nulla
	}
	return config.Days
}

func SetTrash(request *protocol.Request) (any, error) {
	if err := os.MkdirAll(filepath.Dir(trashSettings()), 0o755); err != nil {
		return nil, describe(err)
	}
	return nil, describe(writeJSON(trashSettings(), trashConfig{Days: *request.Operation.Payload.OptionalInt("days")}))
}

// WatchTrash elimina ciò che è nel cestino da troppo tempo. Non ritorna mai.
func WatchTrash() {
	finishPurges()
	for {
		purgeExpired(time.Now())
		time.Sleep(time.Hour)
	}
}

// finishPurges elimina i resti di ciò che era in corso quando l'agent si è fermato.
func finishPurges() {
	folders, err := os.ReadDir(trashRoot())
	if err != nil {
		return
	}
	for _, folder := range folders {
		name := filepath.Join(trashRoot(), folder.Name())
		if strings.HasPrefix(folder.Name(), purgePrefix) {
			if err := os.RemoveAll(name); err != nil {
				log.Printf("trash: %v", err)
			}
			continue
		}
		trashMu.Lock()
		if _, err := os.Lstat(filepath.Join(name, trashedItem)); errors.Is(err, fs.ErrNotExist) {
			os.Remove(filepath.Join(name, trashInfo))
			os.Remove(name)
		}
		trashMu.Unlock()
	}
}

func purgeExpired(now time.Time) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("panic in trash: %v\n%s", r, debug.Stack())
		}
	}()
	days := trashDays()
	if days == 0 {
		return
	}
	limit := isoTime(now.AddDate(0, 0, -days))
	records, err := trashed()
	if err != nil {
		log.Printf("trash: %v", err)
		return
	}
	for _, record := range records {
		if record.DeletedAt >= limit {
			continue
		}
		if err := purge(record.ID, func(*trashRecord) bool { return true }); err != nil {
			log.Printf("trash: %v", err)
		}
	}
}
