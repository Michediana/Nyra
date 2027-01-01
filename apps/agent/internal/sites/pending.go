package sites

import (
	"errors"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"nyra/agent/internal/stack"
	"nyra/agent/internal/system"
)

// I siti si possono preparare prima di installare nginx, per esempio mentre un altro
// pannello occupa ancora le porte 80 e 443. Tutto è già come con l'nginx di Nyra
// (utenti, PHP, app, cartella dei vhost attivi): manca solo chi risponde.

// waitsForNginx: system è ciò che si è trovato fuori da /nyra.
func waitsForNginx(system frontend) bool {
	return runtime.GOOS == "linux" && os.Getenv("NYRA_NGINX_BIN") == "" && os.Getenv("NYRA_NGINX_SITES_DIR") == "" &&
		!stack.Simulated() && (system.dir == "" || len(system.command) == 0)
}

// ofAnotherPanel: aaPanel mette un collegamento al suo nginx in /usr/bin. Nyra non
// deve ricaricarlo né scriverci i suoi siti.
func ofAnotherPanel(binary string) bool {
	target, err := filepath.EvalSymlinks(binary)
	return err == nil && strings.HasPrefix(target, "/www/server/")
}

func init() { stack.FirstStart = firstStart }

// firstStart prepara i siti per il primo avvio di nginx. Uno solo con la
// configurazione sbagliata impedirebbe l'avvio: resta sospeso e lo dice nel log.
func firstStart(server stack.Instance, logLine func(string)) {
	mu.Lock()
	defer mu.Unlock()
	nginx := ownFrontend(server)
	if err := os.MkdirAll(server.Data(cacheFolder), 0o755); err != nil {
		log.Printf("preparing the cache: %v", err)
	}
	// alla fine: qui si cercano i problemi dei siti attivi
	if err := remove(suspendedFile(nginx.dir)); err != nil {
		logLine(err.Error())
	}
	ready, dropped := []*record{}, false
	off := func(r *record, cause error) {
		dropped = true
		logLine(r.Domain + ": resta sospeso, riattivalo dopo aver corretto il problema. " + cause.Error())
		if err := remove(enabledLink(nginx.dir, r.Domain)); err != nil {
			logLine(err.Error())
		}
	}
	for _, r := range records() {
		if !exists(enabledLink(nginx.dir, r.Domain)) {
			continue
		}
		conf, err := r.nginxConf()
		if err == nil {
			err = system.WriteAtomic(confFile(r.Domain), []byte(conf), 0o644)
		}
		if err != nil {
			off(r, err)
			continue
		}
		ready = append(ready, r)
	}
	test := func() error {
		if stderr, err := nginx.run("-t"); err != nil {
			return errors.New(detail(stderr, err))
		}
		return nil
	}
	if len(ready) > 0 && test() != nil {
		for _, r := range ready {
			if err := remove(enabledLink(nginx.dir, r.Domain)); err != nil {
				logLine(err.Error())
			}
		}
		// se non va nemmeno senza siti il problema è altrove: lo dirà l'avvio
		broken := test() != nil
		for _, r := range ready {
			if err := replaceLink(enabledLink(nginx.dir, r.Domain), r.Domain); err != nil {
				off(r, err)
			} else if broken {
				continue
			} else if err := test(); err != nil {
				off(r, err)
			}
		}
	}
	for _, r := range ready {
		if exists(enabledLink(nginx.dir, r.Domain)) {
			logLine("sito pronto: " + r.Domain)
		}
	}
	if dropped { // anche PHP e le app dei siti rimasti spenti
		if _, err := syncEngines(); err != nil {
			logLine(err.Error())
		}
		syncApps()
	}
	if err := syncSuspended(nginx); err != nil {
		logLine(err.Error())
	} else if exists(suspendedFile(nginx.dir)) && test() != nil {
		// meglio senza la pagina di sospensione che senza nginx
		if err := remove(suspendedFile(nginx.dir)); err != nil {
			logLine(err.Error())
		}
	}
}
