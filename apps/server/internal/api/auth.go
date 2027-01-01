package api

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"strconv"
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
	if utf8.RuneCountInString(body["password"]) < minPassword {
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
	if err := s.trustDevice(w, r, id); err != nil {
		internalError(w, r, err)
		return
	}
	s.startSession(w, r, &store.User{ID: id, Username: body["username"], Role: "admin"})
}

// login risponde allo stesso modo, e nello stesso tempo, se lo username non
// esiste e se la password è sbagliata.
func (s *server) login(w http.ResponseWriter, r *http.Request) {
	object, ok := readObject(w, r, 16<<10)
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
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		internalError(w, r, err)
		return
	}
	hash := auth.NoUserHash
	if user != nil {
		hash = user.PasswordHash
	}
	// chi è già entrato da questo browser ha il suo conteggio: gli errori degli
	// altri non lo chiudono fuori. Con l'hash nella chiave, una password nuova fa
	// ripartire i conteggi: dopo nyra reset-password si entra subito
	client := key(perClient, "client", username, hash, network(clientIP(r)))
	keys := []attemptKey{client, key(perAccount, "account", username, hash)}
	known := false
	if cookie, err := r.Cookie(deviceCookie); err == nil && user != nil {
		if known, err = s.store.DeviceTrusted(r.Context(), user.ID, cookie.Value); err != nil {
			internalError(w, r, err)
			return
		}
		if known {
			client = key(perClient, "device", username, hash, cookie.Value)
			keys = []attemptKey{client}
		}
	}
	if wait := s.guard.take(keys...); wait > 0 {
		s.recordLogin(r, user, store.LoginBlocked)
		tooManyAttempts(w, wait)
		return
	}

	valid, err := auth.VerifyPassword(hash, password)
	if err != nil {
		internalError(w, r, err)
		return
	}
	if user == nil || !valid {
		outcome := store.LoginPassword
		if user == nil {
			outcome = store.LoginUnknownUser
		}
		s.recordLogin(r, user, outcome)
		fail(w, http.StatusUnauthorized, "username o password non corretti")
		return
	}

	if user.TOTPEnabled {
		if code == "" {
			s.guard.refund(keys...) // la password è giusta: manca solo il secondo passo
			replyStatus(w, http.StatusUnauthorized, map[string]any{"error": "", "totpRequired": true})
			return
		}
		valid := auth.VerifyTOTP(user.TOTPSecret, code, time.Now())
		if !valid {
			if valid, err = s.store.UseRecoveryCode(r.Context(), user.ID, code); err != nil {
				internalError(w, r, err)
				return
			}
		}
		if !valid {
			s.recordLogin(r, user, store.LoginCode)
			replyStatus(w, http.StatusUnauthorized, map[string]any{"error": "codice non valido", "totpRequired": true})
			return
		}
	}

	s.guard.refund(keys...)
	s.guard.reset(client)
	if !known {
		if err := s.trustDevice(w, r, user.ID); err != nil {
			internalError(w, r, err)
			return
		}
	}
	s.startSession(w, r, user)
}

func tooManyAttempts(w http.ResponseWriter, wait time.Duration) {
	minutes := int(wait/time.Minute) + 1
	w.Header().Set("Retry-After", strconv.Itoa(int(wait/time.Second)+1))
	text := "troppi tentativi sbagliati: riprova tra un minuto"
	if minutes > 1 {
		text = fmt.Sprintf("troppi tentativi sbagliati: riprova tra %d minuti", minutes)
	}
	fail(w, http.StatusTooManyRequests, text)
}

// recordLogin: un errore nel registro non deve impedire di entrare.
func (s *server) recordLogin(r *http.Request, user *store.User, outcome string) {
	err := s.store.RecordLogin(context.WithoutCancel(r.Context()), user, store.Login{IP: clientIP(r), UserAgent: r.UserAgent(), Outcome: outcome})
	if err != nil {
		log.Printf("registro degli accessi: %v", err)
	}
	if outcome != store.LoginOK {
		log.Printf("accesso rifiutato da %s (%s)", clientIP(r), outcome)
	}
}

// trustDevice ricorda il browser da cui si è entrati.
func (s *server) trustDevice(w http.ResponseWriter, r *http.Request, userID string) error {
	token, err := s.store.TrustDevice(r.Context(), userID)
	if err == nil {
		setCookie(w, r, deviceCookie, token, store.DeviceLifetime)
	}
	return err
}

func (s *server) startSession(w http.ResponseWriter, r *http.Request, user *store.User) {
	token, err := s.store.CreateSession(r.Context(), user.ID, clientIP(r), r.UserAgent())
	if err != nil {
		internalError(w, r, err)
		return
	}
	entry, err := s.store.Entry(r.Context())
	if err != nil {
		internalError(w, r, err)
		return
	}
	s.recordLogin(r, user, store.LoginOK)
	setSessionCookie(w, r, token)
	setEntryCookie(w, r, entry) // i 30 giorni ripartono
	reply(w, userReply{user.ID, user.Username, user.Role})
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
	// chi è entrato prima che i browser si ricordassero
	if _, err := r.Cookie(deviceCookie); err != nil {
		if err := s.trustDevice(w, r, user.ID); err != nil {
			internalError(w, r, err)
			return
		}
	}
	reply(w, struct {
		userReply
		TOTPEnabled bool `json:"totpEnabled"`
	}{userReply{user.ID, user.Username, user.Role}, user.TOTPEnabled})
}

func (s *server) totpSetup(w http.ResponseWriter, r *http.Request) {
	body, ok := readStrings(w, r, "password")
	if !ok {
		return
	}
	user := currentUser(r)
	if user.TOTPEnabled {
		fail(w, http.StatusConflict, "la verifica in due passaggi è già attiva")
		return
	}
	if !s.confirmPassword(w, r, body["password"]) {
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
	if user.TOTPSecret == "" || user.TOTPEnabled {
		fail(w, http.StatusConflict, "ricomincia l'attivazione")
		return
	}
	if !auth.VerifyTOTP(user.TOTPSecret, body["code"], time.Now()) {
		fail(w, http.StatusUnauthorized, "codice non valido")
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
	if !s.confirmPassword(w, r, body["password"]) {
		return
	}
	if err := s.store.DisableTOTP(r.Context(), currentUser(r).ID); err != nil {
		internalError(w, r, err)
		return
	}
	reply(w, map[string]bool{"ok": true})
}
