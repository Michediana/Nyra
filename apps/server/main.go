// Server di Nyra: API e webapp. Non è privilegiato, le operazioni di sistema
// le chiede all'agent.
package main

import (
	"cmp"
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"syscall"
	"time"

	"nyra/server/internal/api"
	"nyra/server/internal/listen"
	"nyra/server/internal/store"
)

func main() {
	log.SetPrefix("[server] ")
	if os.Getenv("GOGC") == "" {
		// Il carico è minimo: si raccoglie più spesso per occupare meno memoria.
		debug.SetGCPercent(50)
	}

	dbPath := cmp.Or(os.Getenv("NYRA_DB_PATH"), "./data/nyra.db")
	db, err := store.Open(dbPath)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()

	host, port := cmp.Or(os.Getenv("NYRA_HOST"), "0.0.0.0"), cmp.Or(os.Getenv("PORT"), "4000")
	panelPorts, err := api.PanelPorts(host, port)
	if err != nil {
		log.Fatal(err)
	}

	// accanto al database, l'unica cartella in cui il server può scrivere
	setupFile := filepath.Join(filepath.Dir(dbPath), "setup-code")
	setupCode, err := api.SetupCode(context.Background(), db, setupFile)
	if err != nil {
		log.Fatal(err)
	}
	if setupCode != "" {
		log.Printf("manca il primo admin: il codice per crearlo è in %s", setupFile)
	}
	certificates, err := listen.OpenCertificates(filepath.Join(filepath.Dir(dbPath), "panel.pem"))
	if err != nil {
		log.Fatal(err)
	}

	server := &http.Server{
		Addr: net.JoinHostPort(host, port),
		Handler: listen.RequireTLS(api.New(db, cmp.Or(os.Getenv("NYRA_WEB_DIR"), "../web/build/client"),
			panelPorts, setupCode, setupFile)),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       time.Minute,
		MaxHeaderBytes:    32 << 10,
	}

	listener, err := net.Listen("tcp", server.Addr)
	if err != nil {
		log.Fatal(err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		<-ctx.Done()
		grace, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		server.Shutdown(grace)
	}()

	go api.ProtectPanel(ctx, panelPorts)
	go api.WatchResources(ctx, db)
	log.Printf("in ascolto su https://%s, impronta del certificato %s", server.Addr, certificates.Fingerprint())
	if err := server.Serve(listen.TLS(listener, certificates)); !errors.Is(err, http.ErrServerClosed) {
		log.Print(err)
		db.Close()
		os.Exit(1)
	}
	<-stopped
}
