// Package sites gestisce i siti nginx creati dal pannello. Ogni sito ha una
// cartella con site.json, il vhost generato (nginx.conf) e i log; è abilitato
// quando il suo nginx.conf è collegato nella cartella dei vhost attivi.
package sites

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"nyra/agent/internal/files"
	"nyra/agent/internal/jobs"
	"nyra/agent/internal/protocol"
	"nyra/agent/internal/system"
)

const nginxMissing = "directory dei vhost nginx non trovata: installa nginx dall'App Store"

var errNotFound = errors.New("sito non trovato")

// mu serializza le modifiche: nginx -t valida l'insieme di tutti i siti, e due
// modifiche insieme potrebbero annullarsi a vicenda nel ripristino.
var mu sync.Mutex

type site struct {
	*record
	CertificateReady bool    `json:"certificateReady"`
	CertificateEnd   *string `json:"certificateExpiresAt"`
	CertificateError *string `json:"certificateError"` // dell'ultimo rinnovo automatico
	Enabled          bool    `json:"enabled"`
	AppState         *string `json:"appState"`  // solo per i siti Node.js abilitati
	FilesPath        *string `json:"filesPath"` // la document root nel file manager
}

type listResult struct {
	Supported bool `json:"supported"`
	// nginx non c'è ancora: i siti si preparano ma non rispondono
	NginxPending bool    `json:"nginxPending"`
	Message      *string `json:"message"`
	Sites        []site  `json:"sites"`
	// ciò che un sito può usare: versioni di PHP e Node.js, web server dietro nginx
	PHPVersions []string `json:"phpVersions"`
	// quelle dei siti con OpenLiteSpeed, che usa un PHP suo
	LSPHPVersions      []string `json:"lsphpVersions"`
	FrankenPHPVersions []string `json:"frankenphpVersions"`
	NodeVersions       []string `json:"nodeVersions"`
	Engines            []string `json:"engines"`
}

type mutateResult struct {
	Warning *string `json:"warning"`
}

func result(warning string) mutateResult {
	if warning == "" {
		return mutateResult{}
	}
	return mutateResult{&warning}
}

func List(*protocol.Request) (any, error) {
	mu.Lock()
	defer mu.Unlock()
	if _, err := os.ReadDir(system.SitesRoot()); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	nginx := currentFrontend()
	out := listResult{Supported: nginx.dir != "", NginxPending: nginx.pending, Sites: []site{}}
	var err error
	if out.PHPVersions, err = nginx.phpVersions(); err != nil {
		return nil, err
	}
	if out.LSPHPVersions, err = nginx.serviceVersions("lsphp"); err != nil {
		return nil, err
	}
	if out.FrankenPHPVersions, err = nginx.serviceVersions("frankenphp"); err != nil {
		return nil, err
	}
	if out.NodeVersions, err = nginx.nodeVersions(); err != nil {
		return nil, err
	}
	if out.Engines, err = nginx.engines(); err != nil {
		return nil, err
	}
	if !out.Supported {
		message := nginxMissing
		out.Message = &message
	}
	apps, owners := []string{}, []int{}
	for i, r := range records() {
		// li danno site.app.status, site.ssh.get, site.sftp.list, site.php.read, site.waf.read, site.cache.read e site.laravel.get
		service := r.service() // dipende da r.App
		r.SSHKeys, r.SFTP, r.PHP, r.WAF, r.Cache, r.BrowserCache, r.CacheRules, r.App, r.Laravel, r.WordPress = nil, nil, nil, nil, false, false, nil, nil, nil, nil
		item := site{record: r, CertificateReady: r.certificateReady(), Enabled: isEnabled(r.Domain), FilesPath: files.VirtualPath(r.Root)}
		if item.CertificateReady {
			if certificate, err := r.certificate(); err == nil {
				end := certificate.NotAfter.UTC().Format("2006-01-02T15:04:05.000Z")
				item.CertificateEnd = &end
			}
			item.CertificateError = renewals.failure(r.Domain)
		}
		out.Sites = append(out.Sites, item)
		if r.Kind == "node" && out.Sites[i].Enabled {
			apps, owners = append(apps, service), append(owners, i)
		}
	}
	for i, state := range appStates(apps) {
		out.Sites[owners[i]].AppState = &state
	}
	return out, nil
}

func Create(request *protocol.Request) (any, error) {
	mu.Lock()
	defer mu.Unlock()
	dir := enabledDir()
	if dir == "" {
		return nil, errors.New(nginxMissing)
	}
	r, err := parseSettings(request.Operation.Payload)
	if err != nil {
		return nil, err
	}
	if exists(siteFile(r.Domain)) {
		return nil, errors.New("esiste già un sito con questo dominio")
	}
	nginx := currentFrontend()
	if err := r.checkRequirements(nginx); err != nil {
		return nil, err
	}
	if err := r.assignPort(nil); err != nil {
		return nil, err
	}
	r.Root = filepath.Join(system.WWWRoot(), r.Domain)
	r.CreatedAt = time.Now().UTC().Format("2006-01-02T15:04:05.000Z")

	if err := r.prepareRoot(); err != nil {
		return nil, err
	}
	if err := r.checkPublicDir(); err != nil {
		return nil, err
	}
	if err := r.isolate(nginx); err != nil {
		return nil, err
	}
	link := enabledLink(dir, r.Domain)
	var warning string
	if err = r.save(); err == nil {
		if err = replaceLink(link, r.Domain); err == nil {
			warning, err = testAndReload()
		}
	}
	if err != nil {
		// il vhost rotto non deve restare attivo né in elenco; la document root
		// resta, perché può contenere file dell'utente
		return nil, rollback(err, remove(link), os.RemoveAll(siteDir(r.Domain)))
	}
	return result(strings.TrimSpace(warning + "\n" + r.workerProblem())), nil
}

// prepareRoot crea la cartella del sito, con quella pubblica, e vi mette una pagina segnaposto se è
// vuota. Passa da os.Root perché la cartella dei siti è scrivibile da altri: se la cartella
// è un symlink che esce, non ci scrive dentro.
func (r *record) prepareRoot() error {
	domain := r.Domain
	if err := os.MkdirAll(system.WWWRoot(), 0o755); err != nil {
		return err
	}
	www, err := os.OpenRoot(system.WWWRoot())
	if err != nil {
		return err
	}
	defer www.Close()
	if err := www.Mkdir(domain, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	info, err := www.Stat(domain)
	if err != nil {
		// un symlink verso l'esterno messo da un admin è legittimo: resta com'è
		if link, linkErr := www.Lstat(domain); linkErr == nil && link.Mode()&fs.ModeSymlink != 0 {
			return nil
		}
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s esiste e non è una cartella", filepath.Join(system.WWWRoot(), domain))
	}
	target := filepath.Join(domain, filepath.FromSlash(r.PublicDir))
	if r.PublicDir != "" && r.checkPublicDir() != nil {
		if err := www.MkdirAll(target, 0o755); err != nil {
			return fmt.Errorf("la cartella pubblica %q non si può creare: %w", r.PublicDir, err)
		}
	}
	directory, err := www.Open(target)
	if err != nil {
		return err
	}
	defer directory.Close()
	if _, err := directory.Readdirnames(1); !errors.Is(err, io.EOF) {
		return err
	}
	name, content := "index.html", fmt.Sprintf(placeholder, domain, domain)
	if r.Kind == "node" {
		name, content = "server.js", nodePlaceholder(content)
	}
	page, err := www.OpenFile(filepath.Join(target, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, err = page.WriteString(content)
	return errors.Join(err, page.Close())
}

const placeholder = `<!doctype html>
<html lang="it">
<head><meta charset="utf-8"><title>%s</title></head>
<body style="font-family: system-ui; margin: 4rem auto; max-width: 40rem">
<h1>%s</h1>
<p>Il sito è attivo. Questa pagina è stata creata da Nyra: sostituiscila
caricando i tuoi file nella document root.</p>
</body>
</html>
`

func Update(request *protocol.Request) (any, error) {
	out, err := update(request)
	if saved, ok := out.(mutateResult); ok && err == nil {
		return saved.withRestart(request.Operation.Payload.String("domain")), nil
	}
	return out, err
}

func update(request *protocol.Request) (any, error) {
	mu.Lock()
	defer mu.Unlock()
	previous := readRecord(request.Operation.Payload.String("domain"))
	if previous == nil {
		return nil, errNotFound
	}
	r, err := parseSettings(request.Operation.Payload)
	if err != nil {
		return nil, err
	}
	nginx := currentFrontend()
	if err := r.checkRequirements(nginx); err != nil {
		return nil, err
	}
	if err := r.assignPort(previous); err != nil {
		return nil, err
	}
	r.Root, r.CreatedAt, r.User = previous.Root, previous.CreatedAt, previous.User
	r.Databases, r.SSHKeys, r.SFTP, r.PHP, r.WAF, r.Cache, r.BrowserCache, r.CacheRules, r.App, r.Laravel, r.WordPress = previous.Databases, previous.SSHKeys, previous.SFTP, previous.PHP, previous.WAF, previous.Cache, previous.BrowserCache, previous.CacheRules, previous.App, previous.Laravel, previous.WordPress
	if err := r.checkPublicDir(); err != nil {
		return nil, err
	}
	if err := r.isolate(nginx); err != nil {
		return nil, err
	}
	if r.SSL.Mode == "letsencrypt" && previous.SSL.Mode == "letsencrypt" {
		r.SSL.CertPath, r.SSL.KeyPath = previous.SSL.CertPath, previous.SSL.KeyPath
	}
	if err := r.save(); err != nil {
		return nil, errors.Join(err, previous.save())
	}
	if readFTPSSettings().Certificate == r.Domain { // può averlo appena perso
		defer func() {
			if err := syncFTPS(); err != nil {
				log.Printf("ftps: %v", err)
			}
		}()
	}
	// anche se è sospeso: domini e certificato servono alla pagina di sospensione
	warning, err := testAndReload()
	if err != nil {
		return nil, rollback(err, previous.save())
	}
	if err := r.syncCLI(); err != nil { // la versione di PHP o Node.js può essere cambiata
		warning = strings.TrimSpace(warning + "\nAccesso SSH: " + err.Error())
	}
	return result(strings.TrimSpace(warning + "\n" + r.workerProblem())), nil
}

// Toggle sospende o riattiva un sito: vedi suspended.go.
func Toggle(request *protocol.Request) (any, error) {
	mu.Lock()
	defer mu.Unlock()
	domain := request.Operation.Payload.String("domain")
	r := readRecord(domain)
	if r == nil {
		return nil, errNotFound
	}
	nginx := currentFrontend()
	if nginx.dir == "" {
		return nil, errors.New(nginxMissing)
	}
	link := enabledLink(nginx.dir, domain)
	var err error
	if request.Operation.Payload.Bool("enabled", false) {
		if err := errors.Join(r.checkRequirements(nginx), r.checkPublicDir()); err != nil {
			return nil, err
		}
		if err := r.isolate(nginx); err != nil {
			return nil, err
		}
		// rigenerato: nel frattempo nginx, porte o PHP possono essere cambiati
		if err = r.save(); err == nil {
			err = replaceLink(link, domain)
		}
	} else {
		err = remove(link)
	}
	if err != nil {
		return nil, err
	}
	warning, err := testAndReload()
	if err != nil {
		return nil, rollback(err, remove(link))
	}
	if request.Operation.Payload.Bool("enabled", false) {
		go renewNext() // da sospeso il certificato non si rinnova: può essere scaduto
	}
	return result(warning), nil
}

// Delete toglie il sito dal pannello e, se richiesto, anche i suoi file.
func Delete(request *protocol.Request) (any, error) {
	domain := request.Operation.Payload.String("domain")
	// prima del lock, che un deploy prende per riavviare l'app
	if err := deploys.drop(domain, ""); err != nil {
		return nil, err
	}
	stopComposer(domain)
	laravelJobs.stop(domain)
	wpJobs.stop(domain)
	defer refreshPushes()
	mu.Lock()
	defer mu.Unlock()
	r := readRecord(domain)
	if r == nil {
		return nil, errNotFound
	}
	// per primo: con una sessione aperta si continuerebbe a scrivere nei file
	if err := errors.Join(r.disableSSH(), r.removeSFTP()); err != nil {
		return nil, err
	}
	deleting = domain
	defer func() { deleting = "" }()
	if dir := enabledDir(); dir != "" {
		if err := remove(enabledLink(dir, domain)); err != nil {
			return nil, err
		}
	}
	// prima il reload: nginx non deve più usare i log che stanno per sparire
	warning, err := testAndReload()
	if err != nil {
		warning = strings.TrimSpace(err.Error() + "\n" + syncApps()) // il sito è già stato tolto
	}
	if request.Operation.Payload.Bool("deleteFiles", false) {
		// se non riesce il sito resta in elenco e si può riprovare
		if err := discardRoot(r.Root); err != nil {
			return nil, err
		}
	}
	if err := removeSiteDir(domain); err != nil {
		return nil, err
	}
	if readFTPSSettings().Certificate == domain {
		if err := errors.Join(remove(ftpsFile("settings.json")), syncFTPS()); err != nil {
			warning = strings.TrimSpace(warning + "\nFTPS: " + err.Error())
		}
	}
	restarts.forget(domain)
	if r.User != "" { // sessioni e file temporanei
		if err := os.RemoveAll(siteData(siteUser(domain))); err != nil {
			return nil, err
		}
		// solo ora: finché il sito era in elenco, le sue sessioni servivano
		if _, err := prepareSessions(); err != nil {
			log.Printf("cleaning old sessions: %v", err)
		}
		logDropSessions()
	}
	return result(warning), nil
}

const discarded = ".nyra-deleted-"

// discardRoot sposta via la document root e la elimina in background: con tanti
// file il pannello smetterebbe di aspettare. Di un symlink messo da un admin
// toglie solo il collegamento.
func discardRoot(root string) error {
	name := filepath.Join(filepath.Dir(root), discarded+rand.Text())
	if err := os.Rename(root, name); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("i file del sito non sono stati eliminati: %w", err)
	}
	go func() {
		if err := os.RemoveAll(name); err != nil {
			log.Printf("cannot delete %s: %v", name, err)
		}
	}()
	return nil
}

// removeSiteDir riprova: un reload chiesto poco prima e ancora in corso può
// ricreare i log mentre la cartella viene cancellata.
func removeSiteDir(domain string) (err error) {
	for range 20 {
		if err = os.RemoveAll(siteDir(domain)); err == nil {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return err
}

func replaceLink(link, domain string) error {
	// la cartella non c'è ancora se nginx non è installato
	if err := errors.Join(os.MkdirAll(filepath.Dir(link), 0o755), remove(link)); err != nil {
		return err
	}
	return os.Symlink(confFile(domain), link)
}

func remove(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// jobMeta identifica un job nel formato del protocollo.
type jobMeta struct {
	Kind   string `json:"kind"`
	Domain string `json:"domain"`
}

var runner = jobs.NewRunner[jobMeta]("un'altra operazione sui siti è già in corso: attendi che finisca")

func Job(request *protocol.Request) (any, error) {
	status, meta, err := runner.Get(request.Operation.Payload.String("jobId"))
	if err != nil {
		return nil, err
	}
	return struct {
		jobs.Status
		jobMeta
	}{status, meta}, nil
}

// IssueCertificate chiede un certificato Let's Encrypt con certbot (webroot).
func IssueCertificate(request *protocol.Request) (any, error) {
	mu.Lock()
	defer mu.Unlock()
	domain := request.Operation.Payload.String("domain")
	r := readRecord(domain)
	if r == nil {
		return nil, errNotFound
	}
	if !isEnabled(domain) {
		return nil, errors.New("il sito è sospeso: riattivalo, perché certbot valida il dominio via HTTP sulla porta 80")
	}
	if currentFrontend().pending {
		return nil, errors.New("nginx non è ancora installato: Let's Encrypt verifica il dominio sulla porta 80, chiedi il certificato dopo averlo installato dall'App Store")
	}
	certbot := certbotBinary()
	if certbot == "" {
		return nil, errors.New("certbot non trovato: installalo (è nel pacchetto certbot; su RHEL, AlmaLinux e Rocky Linux nel repository EPEL)")
	}
	email := request.Operation.Payload.OptionalString("email")
	if email == nil {
		email = r.SSL.LetsencryptEmail
	}

	if err := os.MkdirAll(r.acmeRoot(currentFrontend()), 0o755); err != nil {
		return nil, err
	}
	return start(r.requestCertificate(certbot, email, nil))
}

// requestCertificate avvia il job che chiede o rinnova il certificato. Se non è
// ancora da rinnovare, certbot tiene quello che c'è.
func (r *record) requestCertificate(certbot string, email *string, finally func(error)) (jobs.StartResult, error) {
	domain, directory := r.Domain, letsencryptDir()
	args := []string{"certonly", "--webroot", "--webroot-path", r.acmeRoot(currentFrontend()), "--cert-name", domain, "-d", domain}
	for _, alias := range r.Aliases {
		args = append(args, "-d", alias)
	}
	args = append(args, "--non-interactive", "--agree-tos")
	if email != nil {
		args = append(args, "--email="+*email) // con "=" non può sembrare un'opzione
	} else {
		args = append(args, "--register-unsafely-without-email")
	}
	args = append(args, "--config-dir", directory,
		"--work-dir", filepath.Join(directory, "work"), "--logs-dir", filepath.Join(directory, "logs"))

	return runner.Start(jobMeta{"ssl.issue", domain}, []jobs.Step{
		{Label: fmt.Sprintf("certbot certonly (%s)", domain), Binary: certbot, Args: args},
		{Label: "attivazione del certificato sul vhost", Run: func(logLine func(string)) error {
			return activateCertificate(domain, email, logLine)
		}},
	}, finally)
}

// start evita di restituire un risultato vuoto insieme a un errore.
func start(started jobs.StartResult, err error) (any, error) {
	if err != nil {
		return nil, err
	}
	return started, nil
}

func activateCertificate(domain string, email *string, logLine func(string)) error {
	mu.Lock()
	defer mu.Unlock()
	previous, r := readRecord(domain), readRecord(domain)
	if previous == nil || r == nil {
		return errors.New("sito non trovato dopo l'emissione")
	}
	certificate := filepath.Join(letsencryptDir(), "live", domain, "fullchain.pem")
	key := filepath.Join(letsencryptDir(), "live", domain, "privkey.pem")
	r.SSL.Mode, r.SSL.CertPath, r.SSL.KeyPath, r.SSL.LetsencryptEmail = "letsencrypt", &certificate, &key, email
	if err := r.save(); err != nil {
		return errors.Join(err, previous.save())
	}
	logLine("vhost rigenerato con listen 443 e redirect secondo impostazioni")
	warning, err := testAndReload()
	if err != nil {
		return rollback(err, previous.save())
	}
	if warning != "" {
		logLine(warning)
		return nil
	}
	logLine("nginx ricaricato: il sito è servito in HTTPS")
	return nil
}
