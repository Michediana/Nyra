package api

import (
	"context"
	"errors"
	"net/http"
	"time"
	"unicode/utf8"

	"nyra/server/internal/auth"
	"nyra/server/internal/store"
)

const minPassword = 8

func sessionToken(r *http.Request) string {
	if cookie, err := r.Cookie(cookieName); err == nil {
		return cookie.Value
	}
	return ""
}

// confirmPassword richiede la password a chi è già dentro: una sessione rubata
// non deve bastare per cambiare come si entra, né per provare password.
func (s *server) confirmPassword(w http.ResponseWriter, r *http.Request, password string) bool {
	user := currentUser(r)
	k := key(perClient, "confirm", user.ID)
	if wait := s.guard.take(k); wait > 0 {
		tooManyAttempts(w, wait)
		return false
	}
	valid, err := auth.VerifyPassword(user.PasswordHash, password)
	if err != nil {
		internalError(w, r, err)
		return false
	}
	if !valid {
		fail(w, http.StatusUnauthorized, "la password attuale non è corretta")
		return false
	}
	s.guard.reset(k)
	return true
}

func (s *server) changePassword(w http.ResponseWriter, r *http.Request) {
	body, ok := readStrings(w, r, "current", "password")
	if !ok {
		return
	}
	if utf8.RuneCountInString(body["password"]) < minPassword {
		fail(w, http.StatusBadRequest, "la password deve avere almeno 8 caratteri")
		return
	}
	if !s.confirmPassword(w, r, body["current"]) {
		return
	}
	user := currentUser(r)
	if err := s.store.SetPassword(r.Context(), user.ID, auth.HashPassword(body["password"]), sessionToken(r)); err != nil {
		internalError(w, r, err)
		return
	}
	if err := s.trustDevice(w, r, user.ID); err != nil {
		internalError(w, r, err)
		return
	}
	reply(w, map[string]bool{"ok": true})
}

func (s *server) sessions(w http.ResponseWriter, r *http.Request) {
	sessions, err := s.store.Sessions(r.Context(), currentUser(r).ID, sessionToken(r))
	if err != nil {
		internalError(w, r, err)
		return
	}
	reply(w, map[string]any{"sessions": sessions})
}

// revokeSession con un id vuoto chiude tutte le sessioni tranne questa.
func (s *server) revokeSession(w http.ResponseWriter, r *http.Request) {
	body, ok := readStrings(w, r, "id")
	if !ok {
		return
	}
	var err error
	if user := currentUser(r); body["id"] == "" {
		err = s.store.RevokeOtherSessions(r.Context(), user.ID, sessionToken(r))
	} else {
		err = s.store.RevokeSession(r.Context(), user.ID, body["id"])
	}
	if err != nil {
		internalError(w, r, err)
		return
	}
	reply(w, map[string]bool{"ok": true})
}

// loginHistory: gli admin vedono gli accessi di tutti, compresi quelli tentati
// con username che non esistono.
func (s *server) loginHistory(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r)
	only := user.ID
	if user.Role == "admin" {
		only = ""
	}
	logins, err := s.store.Logins(r.Context(), only)
	if err != nil {
		internalError(w, r, err)
		return
	}
	reply(w, map[string]any{"logins": logins})
}

// sessionCheck è ogni quanto si controlla la sessione di un terminale aperto.
var sessionCheck = 5 * time.Second

// whileSignedIn annulla il contesto quando la sessione viene chiusa: un
// terminale già aperto non farebbe altre richieste da rifiutare.
func (s *server) whileSignedIn(r *http.Request) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(r.Context())
	token := sessionToken(r)
	go func() {
		ticker := time.NewTicker(sessionCheck)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if _, _, err := s.store.UserBySession(ctx, token); errors.Is(err, store.ErrNotFound) {
					cancel()
					return
				}
			}
		}
	}()
	return ctx, cancel
}
