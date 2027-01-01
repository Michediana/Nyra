package sites

import (
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"nyra/agent/internal/system"
)

// Certbot rinnova i certificati ma non avvisa nginx, che continuerebbe a usare
// quelli vecchi fino alla scadenza. Qui Nyra li rinnova quando serve e ricarica
// nginx ogni volta che cambiano, anche se li ha rinnovati il timer di certbot o
// se un certificato manuale è stato sostituito.

const (
	watchEvery = time.Hour
	renewRetry = 12 * time.Hour // Let's Encrypt limita i tentativi falliti
)

// Watch non ritorna mai.
func Watch() {
	dropOldChallenge()
	cleanRestores()
	cleanApps()
	refreshConfs()
	for {
		watchOnce()
		time.Sleep(watchEvery)
	}
}

// refreshConfs porta nei siti la configurazione di una versione nuova di Nyra, per
// esempio le regole del WAF: tutti insieme, o uno per volta se qualcuno non la accetta.
func refreshConfs() {
	mu.Lock()
	defer mu.Unlock()
	outdated := []*record{}
	for _, r := range records() {
		previous, err := os.ReadFile(confFile(r.Domain))
		if err != nil {
			continue
		}
		if current, err := r.nginxConf(); err == nil && current != string(previous) {
			outdated = append(outdated, r)
		}
	}
	if len(outdated) == 0 || refreshConf(outdated...) == nil {
		return
	}
	for _, r := range outdated {
		if err := refreshConf(r); err != nil {
			log.Printf("configuration of %s: %v", r.Domain, err)
		}
	}
}

func refreshConf(sites ...*record) error {
	previous, reload := map[string][]byte{}, false
	var err error
	for _, r := range sites {
		content, readErr := os.ReadFile(confFile(r.Domain))
		conf, confErr := r.nginxConf()
		if err = errors.Join(readErr, confErr); err != nil {
			break
		}
		previous[r.Domain] = content
		if err = system.WriteAtomic(confFile(r.Domain), []byte(conf), 0o644); err != nil {
			break
		}
		reload = reload || isEnabled(r.Domain)
	}
	if err == nil && reload {
		_, err = testAndReload()
	}
	if err == nil {
		return nil
	}
	restored := []error{}
	for domain, content := range previous {
		restored = append(restored, system.WriteAtomic(confFile(domain), content, 0o644))
	}
	return rollback(err, restored...)
}

func watchOnce() {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("panic while checking sites: %v\n%s", r, debug.Stack())
		}
	}()
	cleanDiscarded()
	cleanDraftKeys()
	mu.Lock()
	defer mu.Unlock()
	renewSelfSigned(time.Now())
	reloadCertificates()
	renewCertificates(time.Now())
	if exists(ftpsUnit) {
		if err := syncFTPS(); err != nil {
			log.Printf("ftps: %v", err)
		}
	}
	for _, r := range records() {
		if err := r.syncCLI(); err != nil { // possono essere cambiate le app installate
			log.Printf("ssh tools of %s: %v", r.Domain, err)
		}
		if r.Laravel.active() { // la versione di PHP può essere cambiata
			if err := r.syncLaravel(); err != nil {
				log.Printf("laravel services of %s: %v", r.Domain, err)
			}
		}
		if r.hasCron() {
			if err := r.syncCron(); err != nil {
				log.Printf("cron of %s: %v", r.Domain, err)
			}
		}
	}
}

// cleanDiscarded finisce le eliminazioni interrotte da un riavvio.
func cleanDiscarded() {
	leftovers, _ := filepath.Glob(filepath.Join(system.WWWRoot(), discarded+"*"))
	for _, name := range leftovers {
		if err := os.RemoveAll(name); err != nil {
			log.Printf("cannot delete %s: %v", name, err)
		}
	}
}

// certificate è quello del sito, il primo del file.
func (r *record) certificate() (*x509.Certificate, error) {
	content, err := os.ReadFile(*r.SSL.CertPath)
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(content)
	if block == nil {
		return nil, errors.New("certificato non leggibile")
	}
	return x509.ParseCertificate(block.Bytes)
}

// loaded sono i certificati che nginx ha letto l'ultima volta, "" se non si sa.
var loaded string

func reloadCertificates() {
	var current strings.Builder
	nginx := currentFrontend()
	for _, r := range records() {
		// i sospesi anche senza certificato: dopo un aggiornamento di Nyra può
		// mancare la loro pagina
		if nginx.dir != "" && !exists(enabledLink(nginx.dir, r.Domain)) {
			fmt.Fprintf(&current, "%s suspended\n", r.Domain)
		}
		if !r.certificateReady() {
			continue
		}
		if certificate, err := r.certificate(); err == nil {
			fmt.Fprintf(&current, "%s %s %x\n", r.Domain, certificate.Issuer, certificate.SerialNumber)
		}
	}
	// all'avvio dell'agent non si sa cosa stia usando nginx: ricaricarlo non
	// interrompe niente
	if current.String() == loaded {
		return
	}
	warning, err := testAndReload()
	if err != nil {
		log.Printf("cannot reload certificates: %v", err)
		return // si riprova al prossimo giro
	}
	if warning != "" {
		log.Printf("reloading certificates: %s", warning)
	}
	loaded = current.String()
}

// renewDue: resta meno di un terzo della durata, come consiglia Let's Encrypt.
func renewDue(certificate *x509.Certificate, now time.Time) bool {
	lifetime := certificate.NotAfter.Sub(certificate.NotBefore)
	return certificate.NotAfter.Sub(now) < lifetime/3
}

type attempt struct {
	at      time.Time
	failure string // "" se è riuscito
}

type attempts struct {
	mu   sync.Mutex
	last map[string]attempt // per dominio
}

var renewals = attempts{last: map[string]attempt{}}

func (a *attempts) failure(domain string) *string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if last := a.last[domain]; last.failure != "" {
		return &last.failure
	}
	return nil
}

func (a *attempts) recent(domain string, now time.Time) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	last, ok := a.last[domain]
	return ok && now.Sub(last.at) < renewRetry
}

func (a *attempts) record(domain string, err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	next := attempt{at: time.Now()}
	if err != nil {
		next.failure = strings.TrimSpace(err.Error())
		log.Printf("renewing the certificate of %s: %v", domain, err)
	}
	a.last[domain] = next
}

// renewCertificates avvia i rinnovi necessari, uno dopo l'altro.
func renewCertificates(now time.Time) {
	if currentFrontend().pending { // nessuno risponderebbe alla verifica
		return
	}
	for _, r := range records() {
		if r.SSL.Mode != "letsencrypt" || !isEnabled(r.Domain) || !r.certificateReady() || renewals.recent(r.Domain, now) {
			continue
		}
		certificate, err := r.certificate()
		if err != nil || !renewDue(certificate, now) {
			continue
		}
		certbot := certbotBinary()
		if certbot == "" {
			renewals.record(r.Domain, errors.New("certbot non trovato"))
			continue
		}
		if err := os.MkdirAll(r.acmeRoot(currentFrontend()), 0o755); err != nil {
			renewals.record(r.Domain, err)
			continue
		}
		// se un altro job è in corso si riprova al prossimo giro
		r.requestCertificate(certbot, r.SSL.LetsencryptEmail, func(err error) {
			renewals.record(r.Domain, err)
			if err == nil {
				go renewNext()
			}
		})
		return
	}
}

// renewNext passa al prossimo sito senza aspettare un'ora.
func renewNext() {
	time.Sleep(time.Second) // il job precedente deve prima risultare finito
	mu.Lock()
	defer mu.Unlock()
	renewCertificates(time.Now())
}
