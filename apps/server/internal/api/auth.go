package api

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"regexp"
	"time"
	"unicode/utf8"

	"rsc.io/qr"

	"nyra/server/internal/auth"
	"nyra/server/internal/store"
)

var usernamePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{3,32}$`)

type userReply struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	Role     string `json:"role"`
}

// instance cambia a ogni avvio: così la webapp si accorge anche di un riavvio rapidissimo.
var instance = rand.Text()

func (s *server) setupStatus(w http.ResponseWriter, r *http.Request) {
	exists, err := s.store.HasUsers(r.Context())
	if err != nil {
		internalError(w, r, err)
		return
	}
	reply(w, map[string]any{"needsSetup": !exists, "instance": instance})
}

func (s *server) setup(w http.ResponseWriter, r *http.Request) {
	body, ok := readStrings(w, r, "username", "password", "setupCode")
	if !ok {
		return
	}
	// prima dell'hash, che è costoso
	exists, err := s.store.HasUsers(r.Context())
	if err != nil {
		internalError(w, r, err)
		return
	}
	if exists {
		fail(w, http.StatusForbidden, "setup already completed")
		return
	}
	if !validSetupCode(s.setupCode, body["setupCode"]) {
		fail(w, http.StatusForbidden, "codice di primo accesso non valido")
		return
	}
	if !usernamePattern.MatchString(body["username"]) {
		fail(w, http.StatusBadRequest, "lo username deve avere da 3 a 32 caratteri tra lettere, numeri, _ e -")
		return
	}
	if utf8.RuneCountInString(body["password"]) < 8 {
		fail(w, http.StatusBadRequest, "la password deve avere almeno 8 caratteri")
		return
	}

	id := rand.Text()
	created, err := s.store.CreateFirstAdmin(r.Context(), id, body["username"], auth.HashPassword(body["password"]))
	if err != nil {
		internalError(w, r, err)
		return
	}
	if !created {
		fail(w, http.StatusForbidden, "setup already completed")
		return
	}
	if err := removeSetupCode(s.setupFile); err != nil {
		log.Printf("codice di primo accesso: %v", err) // non vale più comunque
	}
	s.startSession(w, r, userReply{id, body["username"], "admin"})
}

func (s *server) login(w http.ResponseWriter, r *http.Request) {
	object, ok := readObject(w, r, defaultBodyLimit)
	if !ok {
		return
	}
	var username, password, code string
	if json.Unmarshal(object["username"], &username) != nil || json.Unmarshal(object["password"], &password) != nil ||
		object["totpCode"] != nil && json.Unmarshal(object["totpCode"], &code) != nil {
		fail(w, http.StatusBadRequest, "username e password sono obbligatori")
		return
	}

	user, err := s.store.UserByName(r.Context(), username)
	if errors.Is(err, store.ErrNotFound) {
		fail(w, http.StatusUnauthorized, "invalid credentials")
		return
	}
	if err != nil {
		internalError(w, r, err)
		return
	}
	if user.Locked() {
		fail(w, http.StatusLocked, "account locked, try again later")
		return
	}
	valid, err := auth.VerifyPassword(user.PasswordHash, password)
	if err != nil {
		internalError(w, r, err)
		return
	}
	if !valid {
		if err := s.store.RecordFailedLogin(r.Context(), user.ID); err != nil {
			internalError(w, r, err)
			return
		}
		fail(w, http.StatusUnauthorized, "invalid credentials")
		return
	}

	if user.TOTPEnabled {
		valid := false
		if code != "" {
			valid = auth.VerifyTOTP(user.TOTPSecret, code, time.Now())
			if !valid {
				valid, err = s.store.UseRecoveryCode(r.Context(), user.ID, code)
			}
			if err == nil && !valid {
				err = s.store.RecordFailedLogin(r.Context(), user.ID)
			}
			if err != nil {
				internalError(w, r, err)
				return
			}
		}
		if !valid {
			replyStatus(w, http.StatusUnauthorized,
				map[string]any{"error": "totp code required", "totpRequired": true})
			return
		}
	}

	if err := s.store.ResetFailedLogins(r.Context(), user.ID); err != nil {
		internalError(w, r, err)
		return
	}
	s.startSession(w, r, userReply{user.ID, user.Username, user.Role})
}

func (s *server) startSession(w http.ResponseWriter, r *http.Request, user userReply) {
	token, err := s.store.CreateSession(r.Context(), user.ID, clientIP(r), r.UserAgent())
	if err != nil {
		internalError(w, r, err)
		return
	}
	setSessionCookie(w, r, token)
	reply(w, user)
}

func (s *server) logout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(cookieName); err == nil {
		if err := s.store.DeleteSession(r.Context(), cookie.Value); err != nil {
			internalError(w, r, err)
			return
		}
	}
	setSessionCookie(w, r, "")
	reply(w, map[string]bool{"ok": true})
}

func (s *server) me(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r)
	reply(w, struct {
		userReply
		TOTPEnabled bool `json:"totpEnabled"`
	}{userReply{user.ID, user.Username, user.Role}, user.TOTPEnabled})
}

func (s *server) totpSetup(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r)
	if user.TOTPEnabled {
		fail(w, http.StatusConflict, "totp already enabled, disable it first")
		return
	}
	secret := auth.NewTOTPSecret()
	uri := auth.TOTPURI(user.Username, secret)
	code, err := qr.Encode(uri, qr.M)
	if err != nil {
		internalError(w, r, err)
		return
	}
	if err := s.store.SetTOTPSecret(r.Context(), user.ID, secret); err != nil {
		internalError(w, r, err)
		return
	}
	reply(w, map[string]string{
		"secret":        secret,
		"otpauthUri":    uri,
		"qrCodeDataUrl": "data:image/png;base64," + base64.StdEncoding.EncodeToString(code.PNG()),
	})
}

func (s *server) totpEnable(w http.ResponseWriter, r *http.Request) {
	body, ok := readStrings(w, r, "code")
	if !ok {
		return
	}
	user := currentUser(r)
	if user.TOTPSecret == "" {
		fail(w, http.StatusBadRequest, "totp setup not started")
		return
	}
	if !auth.VerifyTOTP(user.TOTPSecret, body["code"], time.Now()) {
		fail(w, http.StatusUnauthorized, "invalid code")
		return
	}
	codes := auth.NewRecoveryCodes()
	if err := s.store.EnableTOTP(r.Context(), user.ID, codes); err != nil {
		internalError(w, r, err)
		return
	}
	reply(w, map[string][]string{"recoveryCodes": codes})
}

func (s *server) totpDisable(w http.ResponseWriter, r *http.Request) {
	body, ok := readStrings(w, r, "password")
	if !ok {
		return
	}
	user := currentUser(r)
	valid, err := auth.VerifyPassword(user.PasswordHash, body["password"])
	if err != nil {
		internalError(w, r, err)
		return
	}
	if !valid {
		fail(w, http.StatusUnauthorized, "invalid password")
		return
	}
	if err := s.store.DisableTOTP(r.Context(), user.ID); err != nil {
		internalError(w, r, err)
		return
	}
	reply(w, map[string]bool{"ok": true})
}
