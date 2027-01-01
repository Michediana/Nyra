package main

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"nyra/server/internal/api"
	"nyra/server/internal/auth"
	"nyra/server/internal/domain"
	"nyra/server/internal/listen"
	"nyra/server/internal/store"
)

const usage = `Comandi:
  nyra info                        indirizzo del pannello e codice di primo accesso
  nyra address new                 crea un nuovo indirizzo segreto
  nyra address PERCORSO            usa quello indicato (8-64 caratteri: lettere, numeri, _ e -)
  nyra address off                 toglie l'indirizzo segreto
  nyra domain NOME                 apre il pannello da un dominio, con un certificato Let's Encrypt
  nyra domain off                  toglie il dominio
  nyra reset-password [USERNAME]   crea una nuova password e chiude tutte le sessioni
  nyra disable-2fa [USERNAME]      disattiva la verifica in due passaggi`

// command esegue un comando dato da chi amministra la macchina. Il server può
// essere acceso: legge queste impostazioni dal database a ogni richiesta.
func command(ctx context.Context, db *store.Store, panel *domain.Panel, host, port string, args []string) error {
	argument := ""
	if len(args) == 2 {
		argument = args[1]
	}
	switch {
	case args[0] == "help":
		fmt.Println(usage)
		return nil

	case len(args) == 1 && args[0] == "info":
		return info(ctx, db, panel, host, port)

	case len(args) == 1 && args[0] == "init-address": // lo usa setup.sh alla prima installazione
		exists, err := db.HasUsers(ctx)
		if err != nil || exists {
			return err
		}
		if entry, err := db.Entry(ctx); err != nil || entry != "" {
			return err
		}
		return db.SetEntry(ctx, store.NewEntry())

	case len(args) == 2 && args[0] == "address":
		entry := argument
		switch argument {
		case "new":
			entry = store.NewEntry()
		case "off":
			entry = ""
		}
		if entry != "" && !store.ValidEntry(entry) {
			return errors.New("servono da 8 a 64 caratteri tra lettere, numeri, _ e -, diversi dal nome di una pagina del pannello")
		}
		if err := db.SetEntry(ctx, entry); err != nil {
			return err
		}
		return printAddress(ctx, db, host, port)

	case len(args) == 2 && args[0] == "domain":
		if argument == "off" {
			if err := panel.Remove(ctx); err != nil {
				return err
			}
			fmt.Println("Dominio tolto: il pannello si apre dall'indirizzo IP.")
			return nil
		}
		fmt.Println("Chiedo il certificato a Let's Encrypt, può volerci un minuto…")
		if err := panel.Set(ctx, argument); err != nil {
			return err
		}
		return printAddress(ctx, db, host, port)

	case len(args) <= 2 && args[0] == "reset-password":
		user, err := pickUser(ctx, db, argument)
		if err != nil {
			return err
		}
		password := strings.ToLower(rand.Text()[:20])
		if err := db.SetPassword(ctx, user.ID, auth.HashPassword(password), ""); err != nil {
			return err
		}
		fmt.Printf("Username:        %s\nNuova password:  %s\n", user.Username, password)
		fmt.Println("Le sessioni aperte sono state chiuse. Cambiala dalla pagina Account.")
		if user.TOTPEnabled {
			fmt.Println("La verifica in due passaggi resta attiva: per toglierla c'è nyra disable-2fa.")
		}
		return nil

	case len(args) <= 2 && args[0] == "disable-2fa":
		user, err := pickUser(ctx, db, argument)
		if err != nil {
			return err
		}
		if err := db.DisableTOTP(ctx, user.ID); err != nil {
			return err
		}
		fmt.Printf("Verifica in due passaggi disattivata per %s.\n", user.Username)
		return nil
	}
	return errors.New(usage)
}

// pickUser: senza un nome va bene l'unico utente che c'è.
func pickUser(ctx context.Context, db *store.Store, username string) (*store.User, error) {
	names, err := db.Usernames(ctx)
	if err != nil {
		return nil, err
	}
	if len(names) == 0 {
		return nil, errors.New("non c'è ancora nessun utente: crealo dal pannello (vedi nyra info)")
	}
	if username == "" && len(names) == 1 {
		username = names[0]
	}
	if !slices.Contains(names, username) {
		return nil, errors.New("indica uno di questi utenti: " + strings.Join(names, ", "))
	}
	return db.UserByName(ctx, username)
}

func printAddress(ctx context.Context, db *store.Store, host, port string) error {
	entry, err := db.Entry(ctx)
	if err != nil {
		return err
	}
	name, _, err := db.PanelDomain(ctx)
	if err != nil {
		return err
	}
	fmt.Println("Pannello:  " + panelURL(cmp.Or(name, host), port, entry))
	return nil
}

func info(ctx context.Context, db *store.Store, panel *domain.Panel, host, port string) error {
	entry, err := db.Entry(ctx)
	if err != nil {
		return err
	}
	certificates, err := listen.OpenCertificates(filepath.Join(panel.Dir, "panel.pem"))
	if err != nil {
		return err
	}
	code, err := api.SetupCode(ctx, db, filepath.Join(panel.Dir, api.SetupCodeFile))
	if err != nil {
		return err
	}
	name, _, err := db.PanelDomain(ctx)
	if err != nil {
		return err
	}
	fmt.Println("Pannello:                 " + panelURL(cmp.Or(name, host), port, entry))
	if entry != "" {
		fmt.Println("                          Conserva l'indirizzo completo: senza l'ultima parte il pannello non risponde.")
	}
	if code != "" {
		fmt.Println("Codice di primo accesso:  " + code)
		fmt.Println("                          Serve una volta sola, per creare il primo amministratore.")
	}
	if name != "" {
		fmt.Println("Anche dall'indirizzo IP:  " + panelURL(host, port, entry))
	}
	fmt.Println("Certificato (SHA-256):    " + certificates.Fingerprint())
	fmt.Println("                          Dall'indirizzo IP il browser avvisa che non è riconosciuto: lo ha creato Nyra.")
	if name == "" {
		fmt.Println("Facoltativo:              con un dominio l'avviso sparisce: sudo nyra domain pannello.example.com")
	}
	return nil
}

func panelURL(host, port, entry string) string {
	if ip := net.ParseIP(host); ip != nil && ip.IsUnspecified() {
		// non manda nulla: chiede al sistema da quale indirizzo uscirebbe
		if conn, err := net.Dial("udp", "1.1.1.1:53"); err == nil {
			host = conn.LocalAddr().(*net.UDPAddr).IP.String()
			conn.Close()
		} else if host, err = os.Hostname(); err != nil {
			host = "INDIRIZZO-DEL-SERVER"
		}
	}
	return "https://" + net.JoinHostPort(host, port) + "/" + entry
}
