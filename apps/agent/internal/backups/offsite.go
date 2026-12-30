package backups

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"

	"nyra/agent/internal/jobs"
	"nyra/agent/internal/protocol"
	"nyra/agent/internal/remote"
	"nyra/agent/internal/system"
)

// Le copie fuori dal server hanno gli stessi nomi dei file locali. A ogni giro si
// confronta ciò che c'è qui con ciò che c'è là: un giro saltato o interrotto si
// recupera da solo, senza un registro delle copie fatte.

const (
	// refreshAfter: si rilegge l'elenco anche se non c'è niente da copiare, per
	// accorgersi di una destinazione che non risponde più
	refreshAfter = 24 * time.Hour
	// checkTimeout sta nell'attesa massima del server del pannello (30 secondi)
	checkTimeout = 25 * time.Second
	checkFile    = "nyra-prova.txt"
)

// offsite è la destinazione configurata, con le credenziali.
type offsite struct {
	remote.Target
	Keep        int        `json:"keep"` // backup pianificati per database; 0: tutti
	LastSuccess *time.Time `json:"lastSuccess"`
	LastAttempt *time.Time `json:"lastAttempt"`
	LastError   *string    `json:"lastError"`
}

var (
	offsiteMu sync.Mutex
	// generation cambia con la destinazione: una copia partita prima si ferma e
	// non tocca più lo stato
	generation int
	// index sono i file presenti là; nil finché non si è letto l'elenco
	index map[string]int64
	tried time.Time

	// a parte rispetto alle installazioni: una copia può durare ore
	copies = jobs.NewRunner[struct{}]("una copia da o verso l'esterno è già in corso: attendi che finisca")
)

func offsiteFile() string { return filepath.Join(system.Home(), "panel", "backup-remote.json") }
func keyFile() string     { return filepath.Join(system.Home(), "panel", "backup-key") }

// readOffsite restituisce nil se non c'è una destinazione.
func readOffsite() (*offsite, error) {
	content, err := os.ReadFile(offsiteFile())
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := &offsite{}
	return out, json.Unmarshal(content, out)
}

func writeOffsite(o *offsite) error {
	content, err := json.MarshalIndent(o, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(offsiteFile()), 0o755); err != nil {
		return err
	}
	return system.WriteAtomic(offsiteFile(), append(content, '\n'), 0o600)
}

func connect(ctx context.Context, target remote.Target) (remote.Store, error) {
	if target.Kind == "sftp" && target.Password == "" {
		key, err := os.ReadFile(keyFile())
		if err != nil {
			return nil, err
		}
		target.PrivateKey = key
	}
	return remote.Open(ctx, target)
}

// ------------------------------------------------------------------ elenco

var (
	remoteName = regexp.MustCompile(`^([a-z]+)/([a-z0-9.-]+)/([^/\\]+)$`)
	// remoteSource: cartelle che possono diventare percorsi su questo server
	remoteSource = regexp.MustCompile(`^(?:(?:mariadb|mysql|postgresql|mongodb|redis)/\d{1,4}(?:\.\d{1,4})?|files/[a-z0-9-]+(?:\.[a-z0-9-]+)*)$`)
)

func (b *backup) remoteName() string {
	return b.Engine + "/" + b.Series + "/" + filepath.Base(b.path)
}

// remoteBackups sono i file dell'elenco che riconosciamo. path è dove andrebbero
// su questo server.
func remoteBackups(files map[string]int64) []backup {
	out := []backup{}
	for name, size := range files {
		match := remoteName.FindStringSubmatch(name)
		if match == nil || !remoteSource.MatchString(match[1]+"/"+match[2]) {
			continue
		}
		if item := parse(match[1], match[2], match[3], size); item != nil {
			item.Remote = true
			out = append(out, *item)
		}
	}
	return out
}

// everywhere unisce i backup su questo server e quelli fuori, dal più recente.
func everywhere() ([]backup, error) {
	list, err := all()
	if err != nil {
		return nil, err
	}
	offsiteMu.Lock()
	outside := remoteBackups(index)
	offsiteMu.Unlock()
	for _, item := range outside {
		position := slices.IndexFunc(list, func(b backup) bool { return b.ID == item.ID })
		if position < 0 {
			list = append(list, item)
		} else {
			list[position].Remote = true
		}
	}
	sortBackups(list)
	return list, nil
}

// reconcile decide cosa copiare e cosa eliminare fuori. Dei backup pianificati
// restano gli ultimi keep di ogni database, contando anche quelli che esistono
// solo là; gli altri si copiano e non si eliminano mai.
func reconcile(local, outside []backup, keep int) (upload, remove []backup) {
	present := map[string]int64{}
	for _, item := range outside {
		present[item.ID] = item.SizeBytes
	}
	list := slices.Clone(local)
	for _, item := range outside {
		if !slices.ContainsFunc(local, func(b backup) bool { return b.ID == item.ID }) {
			list = append(list, item)
		}
	}
	sortBackups(list)
	kept := map[string]int{}
	for _, item := range list {
		size, copied := present[item.ID]
		if item.Origin == scheduled && keep > 0 {
			database := item.InstanceID + "/"
			if item.Database != nil {
				database += *item.Database
			}
			if kept[database]++; kept[database] > keep {
				if copied {
					remove = append(remove, item)
				}
				continue
			}
		}
		if item.Local && (!copied || size != item.SizeBytes) {
			upload = append(upload, item)
		}
	}
	return upload, remove
}

// ------------------------------------------------------------------- copia

var errReplaced = errors.New("la destinazione è stata cambiata: la copia si ferma")

// updateIndex modifica l'elenco se la destinazione è ancora la stessa.
func updateIndex(current int, change func()) error {
	offsiteMu.Lock()
	defer offsiteMu.Unlock()
	if current != generation {
		return errReplaced
	}
	change()
	return nil
}

func megabytes(size int64) string { return fmt.Sprintf("%.1f MB", float64(size)/(1<<20)) }

func startSync() (jobs.StartResult, error) {
	offsiteMu.Lock()
	defer offsiteMu.Unlock()
	config, err := readOffsite()
	if err != nil {
		return jobs.StartResult{}, err
	}
	if config == nil {
		return jobs.StartResult{}, errors.New("non c'è una destinazione fuori dal server")
	}
	current := generation
	started, err := copies.Start(struct{}{}, []jobs.Step{{
		Label: "copio i backup fuori dal server",
		Run:   func(logLine func(string)) error { return synchronize(config, current, logLine) },
	}}, func(err error) { finishSync(current, err) })
	if err == nil {
		tried = time.Now()
	}
	return started, err
}

func finishSync(current int, err error) {
	if err != nil {
		log.Printf("off-site backups: %v", err)
	}
	offsiteMu.Lock()
	defer offsiteMu.Unlock()
	if current != generation {
		return
	}
	config, readErr := readOffsite()
	if readErr != nil || config == nil {
		return
	}
	finished := time.Now()
	config.LastAttempt, config.LastError = &finished, nil
	if err != nil {
		message := strings.TrimSpace(err.Error())
		config.LastError = &message
	} else {
		config.LastSuccess = &finished
	}
	if err := writeOffsite(config); err != nil {
		log.Printf("cannot save off-site backup state: %v", err)
	}
}

func synchronize(config *offsite, current int, logLine func(string)) error {
	store, err := connect(context.Background(), config.Target)
	if err != nil {
		return err
	}
	defer store.Close()
	files, err := store.List()
	if err != nil {
		return err
	}
	if err := updateIndex(current, func() { index = files }); err != nil {
		return err
	}
	// dopo List, che è la prima richiesta: con una destinazione che non risponde
	// l'errore deve essere uno solo. Non tutti i servizi o le chiavi lo permettono.
	if err := store.Clean(); err != nil {
		logLine("non riesco a eliminare i resti di copie interrotte: " + err.Error())
	}
	local, err := all()
	if err != nil {
		return err
	}
	upload, remove := reconcile(local, remoteBackups(files), config.Keep)
	if len(upload) == 0 {
		logLine("non c'è niente da copiare")
	}
	for _, item := range upload {
		// un errore interrompe il giro: quasi sempre riguarda anche gli altri file
		copied, err := put(store, item)
		if err != nil {
			return fmt.Errorf("%s: %w", filepath.Base(item.path), err)
		}
		if !copied { // eliminato nel frattempo
			continue
		}
		if err := updateIndex(current, func() { index[item.remoteName()] = item.SizeBytes }); err != nil {
			return err
		}
		logLine(fmt.Sprintf("copiato %s (%s)", item.remoteName(), megabytes(item.SizeBytes)))
	}
	for _, item := range remove {
		if err := updateIndex(current, func() {}); err != nil {
			return err
		}
		if err := store.Remove(item.remoteName()); err != nil {
			return fmt.Errorf("i backup sono stati copiati, ma non riesco a eliminare i più vecchi: %w", err)
		}
		if err := updateIndex(current, func() { delete(index, item.remoteName()) }); err != nil {
			return err
		}
		logLine("eliminato " + item.remoteName())
	}
	return nil
}

func put(store remote.Store, item backup) (bool, error) {
	file, err := os.Open(item.path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer file.Close()
	return true, store.Put(item.remoteName(), file, item.SizeBytes)
}

// syncDue: c'è un backup da copiare, o l'elenco è vecchio. Dopo un errore si
// aspetta un'ora.
func syncDue(now time.Time) bool {
	config, err := readOffsite()
	if err != nil {
		log.Printf("cannot read off-site backup settings: %v", err)
		return false
	}
	if config == nil {
		return false
	}
	offsiteMu.Lock()
	last, known, outside := tried, index != nil, remoteBackups(index)
	offsiteMu.Unlock()
	if last.IsZero() {
		return true
	}
	if !known || config.LastError != nil {
		return now.Sub(last) >= retryAfter
	}
	if now.Sub(last) >= refreshAfter {
		return true
	}
	local, err := all()
	if err != nil {
		return false
	}
	upload, _ := reconcile(local, outside, config.Keep)
	return len(upload) > 0
}

func syncIfDue(now time.Time) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("panic in off-site backups: %v\n%s", r, debug.Stack())
		}
	}()
	if syncDue(now) {
		startSync() // se è già in corso se ne riparla tra un minuto
	}
}

// download riporta il file in b.path.
func download(b *backup, logLine func(string)) (err error) {
	config, err := readOffsite()
	if err != nil {
		return err
	}
	if config == nil {
		return errors.New("non c'è più una destinazione fuori dal server")
	}
	if err := os.MkdirAll(filepath.Dir(b.path), 0o700); err != nil {
		return err
	}
	partial := b.path + ".partial"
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
	if err := checkFree(partial, b.SizeBytes); err != nil {
		return err
	}
	store, err := connect(context.Background(), config.Target)
	if err != nil {
		return err
	}
	defer store.Close()
	output := &cautious{file: file}
	if err := store.Get(b.remoteName(), output); err != nil {
		return err
	}
	if err := errors.Join(file.Sync(), file.Close()); err != nil {
		return err
	}
	copied := *b
	copied.path = partial
	if err := verify(&copied); err != nil {
		return err
	}
	logLine(fmt.Sprintf("%s (%s)", b.path, megabytes(b.SizeBytes)))
	return os.Rename(partial, b.path)
}

func downloadStep(b *backup) jobs.Step {
	return jobs.Step{Label: "riporto il backup sul server", Run: func(logLine func(string)) error { return download(b, logLine) }}
}

// ------------------------------------------------------------- operazioni

// offsiteInfo è la destinazione senza segreti.
type offsiteInfo struct {
	Kind        string     `json:"kind"`
	Folder      string     `json:"folder"`
	Keep        int        `json:"keep"`
	Endpoint    string     `json:"endpoint"`
	Region      string     `json:"region"`
	Bucket      string     `json:"bucket"`
	AccessKey   string     `json:"accessKey"`
	Host        string     `json:"host"`
	Port        int        `json:"port"`
	Username    string     `json:"username"`
	HostKey     string     `json:"hostKey"`
	Auth        string     `json:"auth"` // "password" o "key"
	Known       bool       `json:"known"`
	LastSuccess *time.Time `json:"lastSuccess"`
	LastAttempt *time.Time `json:"lastAttempt"`
	LastError   *string    `json:"lastError"`
}

func describe(role string) (*offsiteInfo, error) {
	offsiteMu.Lock()
	defer offsiteMu.Unlock()
	config, err := readOffsite()
	if config == nil || err != nil {
		return nil, err
	}
	out := &offsiteInfo{
		Kind: config.Kind, Folder: config.Folder, Keep: config.Keep, Endpoint: config.Endpoint, Region: config.Region,
		Bucket: config.Bucket, Host: config.Host, Port: config.Port, HostKey: config.HostKey, Auth: "password",
		Known: index != nil, LastSuccess: config.LastSuccess, LastAttempt: config.LastAttempt, LastError: config.LastError,
	}
	if config.Password == "" {
		out.Auth = "key"
	}
	if role == "admin" {
		out.AccessKey, out.Username = config.AccessKey, config.Username
	}
	return out, nil
}

type setResult struct {
	Saved bool `json:"saved"`
	// HostKey è da confermare: finché non torna nella richiesta non si salva
	HostKey *string `json:"hostKey"`
	JobID   *string `json:"jobId"`
}

// SetOffsite prova la destinazione e, se funziona, la salva e comincia a copiare.
func SetOffsite(request *protocol.Request) (any, error) {
	payload := request.Operation.Payload
	text := func(key string) string {
		value := payload.OptionalString(key)
		if value == nil {
			return ""
		}
		return *value
	}
	previous, err := readOffsite()
	if err != nil {
		return nil, err
	}
	if previous == nil {
		previous = &offsite{}
	}
	config := &offsite{Keep: *payload.OptionalInt("keep"), Target: remote.Target{
		Kind: text("kind"), Folder: text("folder"),
		Endpoint: strings.TrimSuffix(text("endpoint"), "/"), Region: text("region"), Bucket: text("bucket"),
		AccessKey: text("accessKey"), SecretKey: text("secretKey"),
		Host: text("host"), Username: text("username"), Password: text("password"), HostKey: text("hostKey"),
	}}
	// un segreto non scritto resta quello di prima, ma non va mai a un altro server
	if config.Kind == "s3" {
		if config.SecretKey == "" && config.Endpoint == previous.Endpoint && config.AccessKey == previous.AccessKey {
			config.SecretKey = previous.SecretKey
		}
		if config.SecretKey == "" {
			return nil, errors.New("scrivi la chiave segreta")
		}
	} else {
		config.Port = *payload.OptionalInt("port")
		if text("auth") == "key" {
			config.Password = ""
		} else {
			if config.Password == "" && config.Host == previous.Host && config.Port == previous.Port && config.Username == previous.Username {
				config.Password = previous.Password
			}
			if config.Password == "" {
				return nil, errors.New("scrivi la password")
			}
		}
	}

	files, err := try(config)
	var unknown *remote.HostKeyError
	if errors.As(err, &unknown) {
		return setResult{HostKey: &unknown.Received}, nil
	}
	if err != nil {
		return nil, err
	}

	offsiteMu.Lock()
	if err = writeOffsite(config); err == nil {
		generation++
		index = files
	}
	offsiteMu.Unlock()
	if err != nil {
		return nil, err
	}
	out := setResult{Saved: true}
	if started, err := startSync(); err == nil {
		out.JobID = &started.JobID
	}
	return out, nil
}

// try verifica di poter leggere, scrivere e, se i vecchi vanno tolti, eliminare.
func try(config *offsite) (map[string]int64, error) {
	ctx, cancel := context.WithTimeout(context.Background(), checkTimeout)
	defer cancel()
	files, err := func() (map[string]int64, error) {
		store, err := connect(ctx, config.Target)
		if err != nil {
			return nil, err
		}
		defer store.Close()
		content := "File di prova di Nyra: si può eliminare.\n"
		if err := store.Put(checkFile, strings.NewReader(content), int64(len(content))); err != nil {
			return nil, fmt.Errorf("non riesco a scrivere: %w", err)
		}
		files, err := store.List()
		if err != nil {
			return nil, fmt.Errorf("non riesco a leggere l'elenco dei file: %w", err)
		}
		if _, ok := files[checkFile]; !ok {
			return nil, errors.New("il file di prova è stato scritto, ma non compare nell'elenco")
		}
		if err := store.Remove(checkFile); err != nil && config.Keep > 0 {
			return nil, fmt.Errorf("non riesco a eliminare: serve il permesso, oppure scegli di tenere tutte le copie: %w", err)
		}
		return files, nil
	}()
	if err != nil && ctx.Err() != nil {
		return nil, errors.New("la destinazione non risponde, o è troppo lenta")
	}
	return files, err
}

// RemoveOffsite dimentica la destinazione: le copie già fatte restano dove sono.
func RemoveOffsite(*protocol.Request) (any, error) {
	offsiteMu.Lock()
	defer offsiteMu.Unlock()
	if err := os.Remove(offsiteFile()); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	generation++
	index, tried = nil, time.Time{}
	return nil, nil
}

// OffsiteKey restituisce la chiave pubblica con cui Nyra entra nei server SFTP.
func OffsiteKey(*protocol.Request) (any, error) {
	offsiteMu.Lock()
	defer offsiteMu.Unlock()
	private, err := os.ReadFile(keyFile())
	if errors.Is(err, fs.ErrNotExist) {
		if private, err = remote.NewKey(); err == nil {
			err = cmp.Or(os.MkdirAll(filepath.Dir(keyFile()), 0o755), system.WriteAtomic(keyFile(), private, 0o600))
		}
	}
	if err != nil {
		return nil, err
	}
	public, err := remote.PublicKey(private)
	return struct {
		PublicKey string `json:"publicKey"`
	}{public}, err
}

func SyncOffsite(*protocol.Request) (any, error) { return startSync() }

// Fetch riporta sul server un backup che è solo fuori.
func Fetch(request *protocol.Request) (any, error) {
	b, err := lookup(request.Operation.Payload.String("id"))
	if err != nil {
		return nil, err
	}
	if b.Local {
		return nil, errors.New("il backup è già sul server")
	}
	return copies.Start(struct{}{}, []jobs.Step{downloadStep(b)}, nil)
}

func CopyJob(request *protocol.Request) (any, error) {
	status, _, err := copies.Get(request.Operation.Payload.String("jobId"))
	return status, err
}

// removeOutside elimina la copia fuori dal server.
func removeOutside(b *backup) error {
	config, err := readOffsite()
	if err != nil {
		return err
	}
	if config == nil {
		return errors.New("non c'è più una destinazione fuori dal server")
	}
	ctx, cancel := context.WithTimeout(context.Background(), checkTimeout)
	defer cancel()
	store, err := connect(ctx, config.Target)
	if err != nil {
		return err
	}
	defer store.Close()
	if err := store.Remove(b.remoteName()); err != nil {
		return fmt.Errorf("la copia fuori dal server non si può eliminare: %w", err)
	}
	offsiteMu.Lock()
	defer offsiteMu.Unlock()
	delete(index, b.remoteName())
	return nil
}
