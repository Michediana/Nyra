package files

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"nyra/agent/internal/jobs"
	"nyra/agent/internal/protocol"
	"nyra/agent/internal/system"
)

const (
	extractPrefix = ".nyra-extract-"
	// shownConflicts: quanti file da sostituire elencare per nome
	shownConflicts = 5
	progressEvery  = 2 * time.Second
)

// Due code: un'eliminazione non deve aspettare un archivio grande.
var (
	archives  = jobs.NewRunner[*fileJob]("un altro archivio è in lavorazione: attendi che finisca")
	deletions = jobs.NewRunner[*fileJob]("un'altra eliminazione è già in corso: attendi che finisca")
)

// fileJob è l'esito di un job oltre allo stato: i file già esistenti che hanno
// impedito di estrarre.
type fileJob struct {
	mu        sync.Mutex
	conflicts []string
	count     int
}

func Job(request *protocol.Request) (any, error) {
	id := request.Operation.Payload.String("jobId")
	status, job, err := archives.Get(id)
	if err != nil {
		status, job, err = deletions.Get(id)
	}
	if err != nil {
		status, job, err = permissionJobs.Get(id)
	}
	if err != nil {
		return nil, err
	}
	job.mu.Lock()
	defer job.mu.Unlock()
	return struct {
		jobs.Status
		Conflicts     []string `json:"conflicts"`
		ConflictCount int      `json:"conflictCount"`
	}{status, append([]string{}, job.conflicts...), job.count}, nil
}

type extraction struct {
	job     *fileJob
	archive *os.File
	name    string // dell'archivio
	size    int64
	replace bool

	root    *os.Root // la cartella di destinazione: nessun percorso può uscirne
	real    string
	entries []extractEntry
	files   int
	bytes   int64
	skipped int    // collegamenti
	partial string // nome del file in scrittura
	made    map[string]bool
	owners  map[string]*ownership // per cartella
	buffer  []byte
}

type extractEntry struct {
	raw       string
	name      string // relativo alla cartella di destinazione
	directory bool
	size      int64
}

// Extract estrae un archivio nella cartella in cui si trova. Prima di scrivere
// lo legge tutto: percorsi non validi, file già esistenti e spazio
// insufficiente si scoprono senza aver toccato nulla.
func Extract(request *protocol.Request) (any, error) {
	virtual := request.Operation.Payload.String("path")
	if _, ok := parseVolumePath(virtual); ok {
		return nil, errVolumeArchive
	}
	a, err := open(request)
	if err != nil {
		return nil, describe(err)
	}
	defer a.Close()
	name, err := a.resolveEntry(virtual)
	if err != nil {
		return nil, err
	}
	archive, info, err := openRegular(a, name)
	if err != nil {
		return nil, describe(err)
	}
	root, err := a.openRoot(filepath.Dir(name))
	if err != nil {
		archive.Close()
		return nil, describe(err)
	}
	x := &extraction{job: &fileJob{}, archive: archive, name: path.Base(virtual), size: info.Size(),
		replace: request.Operation.Payload.Bool("overwrite", false),
		root:    root, real: filepath.Join(a.real, filepath.Dir(name)), partial: extractPrefix + rand.Text(),
		made: map[string]bool{".": true}, owners: map[string]*ownership{}, buffer: make([]byte, 256<<10)}
	closeAll := func(error) {
		archive.Close()
		root.Close()
	}
	started, err := archives.Start(x.job, []jobs.Step{
		{Label: "Controllo " + x.name, Run: func(func(string)) error { return x.check() }},
		{Label: "Estrazione", Run: x.run},
	}, closeAll)
	if err != nil {
		closeAll(nil)
		return nil, err
	}
	return started, nil
}

// openRoot apre una sottocartella come radice a sé. Anche per gli admin, che di
// solito seguono i symlink: qui i percorsi li decide l'archivio.
func (a *access) openRoot(name string) (*os.Root, error) {
	if root, ok := a.tree.(*os.Root); ok {
		return root.OpenRoot(name)
	}
	return os.OpenRoot(filepath.Join(a.real, name))
}

func (x *extraction) check() error {
	free, err := system.FreeBytes(x.real)
	if err != nil {
		return describe(err)
	}
	err = walkArchive(x.archive, x.size, x.name, func(m member) error {
		if m.kind == memberLink {
			x.skipped++
			return nil
		}
		name, err := memberName(m.name)
		if err != nil {
			return err
		}
		// metadati che il Mac aggiunge agli zip
		if name == "." || name == "__MACOSX" || strings.HasPrefix(name, "__MACOSX"+string(filepath.Separator)) {
			return nil
		}
		entry := extractEntry{raw: m.name, name: name, directory: m.kind == memberDirectory}
		if !entry.directory {
			if entry.size = m.size; entry.size < 0 {
				if entry.size, err = x.measure(m, free); err != nil {
					return err
				}
			}
			x.files++
			if x.bytes += entry.size; x.bytes > free || x.bytes < 0 {
				return fmt.Errorf("spazio insufficiente: l'archivio contiene più dei %d MB liberi", free>>20)
			}
		}
		x.entries = append(x.entries, entry)
		return nil
	})
	if err != nil {
		return err
	}
	return x.findConflicts()
}

// measure legge un file di cui l'archivio non dice la dimensione.
func (x *extraction) measure(m member, limit int64) (int64, error) {
	content, err := m.open()
	if err != nil {
		return 0, archiveError(err)
	}
	defer content.Close()
	size, err := io.CopyBuffer(struct{ io.Writer }{io.Discard}, io.LimitReader(content, min(limit, math.MaxInt64-1)+1), x.buffer)
	if err != nil {
		return 0, archiveError(err)
	}
	return size, nil
}

func memberName(raw string) (string, error) {
	name, err := filepath.Localize(path.Clean(raw))
	if err != nil {
		return "", fmt.Errorf("l'archivio contiene un percorso non valido: %q", raw)
	}
	return name, nil
}

// findConflicts cerca i file che verrebbero sostituiti.
func (x *extraction) findConflicts() error {
	missing := map[string]bool{} // se manca la prima cartella manca anche il contenuto
	var conflicts []string
	count := 0
	for _, e := range x.entries {
		if top, _, nested := strings.Cut(e.name, string(filepath.Separator)); nested {
			gone, known := missing[top]
			if !known {
				_, err := x.root.Lstat(top)
				gone = errors.Is(err, fs.ErrNotExist)
				missing[top] = gone
			}
			if gone {
				continue
			}
		}
		info, err := x.root.Lstat(e.name)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			continue
		case err != nil:
			return fmt.Errorf("%s: %w", e.name, describe(err))
		case e.directory:
			if info.Mode()&fs.ModeSymlink != 0 {
				info, err = x.root.Stat(e.name)
			}
			if err != nil || !info.IsDir() {
				return fmt.Errorf("%s è una cartella nell'archivio, ma qui è già un file", e.name)
			}
			continue
		case info.IsDir():
			return fmt.Errorf("%s è un file nell'archivio, ma qui è già una cartella", e.name)
		}
		if count++; count <= shownConflicts {
			conflicts = append(conflicts, filepath.ToSlash(e.name))
		}
	}
	if !x.replace {
		x.job.mu.Lock()
		x.job.conflicts, x.job.count = conflicts, count
		x.job.mu.Unlock()
	}
	return nil
}

func (x *extraction) run(logLine func(string)) error {
	if x.job.count > 0 {
		logLine(fmt.Sprintf("Non ho estratto nulla: file già esistenti: %d.", x.job.count))
		return nil
	}
	next, done, bytes, last := 0, 0, int64(0), time.Now()
	err := walkArchive(x.archive, x.size, x.name, func(m member) error {
		// check ha saltato alcune voci: le altre sono nello stesso ordine
		if m.kind == memberLink || next == len(x.entries) || x.entries[next].raw != m.name {
			return nil
		}
		e := x.entries[next]
		next++
		var err error
		if e.directory {
			err = x.directory(e.name)
		} else {
			err = x.extract(m, e)
		}
		if err != nil {
			return fmt.Errorf("%s: %w (file già estratti: %d su %d)", e.name, describe(err), done, x.files)
		}
		if e.directory {
			return nil
		}
		done++
		bytes += e.size
		if time.Since(last) > progressEvery {
			last = time.Now()
			logLine(fmt.Sprintf("%d%%, %d file su %d", bytes*100/max(x.bytes, 1), done, x.files))
		}
		return nil
	})
	if err != nil {
		return err
	}
	if next != len(x.entries) {
		return errors.New("l'archivio è cambiato durante l'estrazione")
	}
	if x.skipped > 0 {
		logLine(fmt.Sprintf("Collegamenti saltati: %d", x.skipped))
	}
	logLine(fmt.Sprintf("File estratti: %d", done))
	return nil
}

// directory crea una cartella e quelle che la contengono, se mancano.
func (x *extraction) directory(name string) error {
	if x.made[name] {
		return nil
	}
	if err := x.directory(filepath.Dir(name)); err != nil {
		return err
	}
	err := x.root.Mkdir(name, 0o755)
	if errors.Is(err, fs.ErrExist) {
		info, err := x.root.Stat(name)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return errNotDirectory
		}
	} else if err != nil {
		return err
	} else if owner, err := x.owner(name); err != nil {
		return err
	} else if owner != nil {
		if err := x.root.Lchown(name, owner.uid, owner.gid); err != nil {
			return err
		}
	}
	x.made[name] = true
	return nil
}

func (x *extraction) owner(name string) (*ownership, error) {
	directory := filepath.Dir(name)
	owner, known := x.owners[directory]
	if !known {
		var err error
		if owner, err = siteOwner(filepath.Join(x.real, name)); err != nil {
			return nil, err
		}
		x.owners[directory] = owner
	}
	return owner, nil
}

// extract scrive un file con un nome provvisorio: quello vecchio resta intatto
// finché il nuovo non è completo.
func (x *extraction) extract(m member, e extractEntry) error {
	directory := filepath.Dir(e.name)
	if err := x.directory(directory); err != nil {
		return err
	}
	existing, err := x.root.Lstat(e.name)
	if errors.Is(err, fs.ErrNotExist) {
		existing = nil
	} else if err != nil {
		return err
	} else if existing.IsDir() {
		return errors.New("target is a directory")
	}
	// dell'archivio conta solo se il file è eseguibile: i permessi di un altro
	// computer potrebbero renderlo illeggibile al web server
	mode := fs.FileMode(0o644)
	if m.executable {
		mode = 0o755
	}
	partial := filepath.Join(directory, x.partial)
	file, err := x.root.OpenFile(partial, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	err = x.write(file, m, e, existing)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = x.root.Rename(partial, e.name)
	}
	if err != nil {
		x.root.Remove(partial)
	}
	return err
}

// source distingue un archivio danneggiato da un errore del disco.
type source struct {
	io.Reader
	err error
}

func (s *source) Read(p []byte) (int, error) {
	n, err := s.Reader.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		s.err = err
	}
	return n, err
}

func (x *extraction) write(file *os.File, m member, e extractEntry, existing fs.FileInfo) error {
	content, err := m.open()
	if err != nil {
		return archiveError(err)
	}
	defer content.Close()
	// un file può essere più grande di quanto l'archivio dichiara: lo spazio è
	// stato controllato su quella dimensione
	from := &source{Reader: io.LimitReader(content, e.size+1)}
	// senza ReaderFrom: ogni file allocherebbe un buffer suo
	written, err := io.CopyBuffer(struct{ io.Writer }{file}, from, x.buffer)
	if from.err != nil {
		return archiveError(from.err)
	}
	if err != nil {
		return err
	}
	if written != e.size {
		return errDamagedArchive
	}
	if existing != nil && existing.Mode().IsRegular() {
		return inherit(file, existing)
	}
	owner, err := x.owner(e.name)
	if err != nil || owner == nil {
		return err
	}
	return file.Chown(owner.uid, owner.gid)
}
