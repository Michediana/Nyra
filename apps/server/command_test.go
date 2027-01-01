package main

import (
	"path/filepath"
	"testing"

	"nyra/server/internal/auth"
	"nyra/server/internal/domain"
	"nyra/server/internal/store"
)

func TestCommands(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "nyra.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := t.Context()
	run := func(ok bool, args ...string) {
		t.Helper()
		if err := command(ctx, db, domain.New(db, dir), "127.0.0.1", "4000", args); (err == nil) != ok {
			t.Errorf("%v: %v", args, err)
		}
	}
	entry := func() string { value, _ := db.Entry(ctx); return value }

	run(false, "reset-password")
	run(true, "init-address")
	first := entry()
	run(true, "init-address")
	if !store.ValidEntry(first) || entry() != first {
		t.Errorf("una seconda installazione non deve cambiare l'indirizzo: %q %q", first, entry())
	}
	run(true, "info")
	run(true, "address", "off")
	if _, err := db.CreateFirstAdmin(ctx, "1", "mario", auth.HashPassword("vecchia-password")); err != nil {
		t.Fatal(err)
	}
	if run(true, "init-address"); entry() != "" {
		t.Error("con un utente l'indirizzo non va attivato da solo")
	}
	run(false, "address", "firewall")
	run(true, "address", "mio-indirizzo")
	if entry() != "mio-indirizzo" {
		t.Error("indirizzo non salvato")
	}
	token, _ := db.CreateSession(ctx, "1", "", "")
	run(false, "reset-password", "luigi")
	run(true, "reset-password")
	user, _ := db.UserByName(ctx, "mario")
	if ok, _ := auth.VerifyPassword(user.PasswordHash, "vecchia-password"); ok {
		t.Error("la vecchia password vale ancora")
	}
	if _, _, err := db.UserBySession(ctx, token); err == nil {
		t.Error("la sessione doveva chiudersi")
	}
	db.EnableTOTP(ctx, "1", []string{"a"})
	run(true, "disable-2fa", "mario")
	if user, _ := db.UserByName(ctx, "mario"); user.TOTPEnabled {
		t.Error("2FA ancora attiva")
	}
	run(false, "domain", "10.0.0.1")
	run(true, "domain", "off")
	run(false, "boh")
	run(true, "help")
}
