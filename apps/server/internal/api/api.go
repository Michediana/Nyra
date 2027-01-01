// Package api espone le API REST, il terminale e i file della webapp.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"nyra/server/internal/domain"
	"nyra/server/internal/store"
)

const (
	cookieName   = "nyra_session"
	deviceCookie = "nyra_device"
	// renewAfter: la scadenza si sposta al massimo una volta al giorno, non a ogni richiesta
	renewAfter = 24 * time.Hour

	defaultBodyLimit = 1 << 20
)

// roles è in ordine crescente di permessi. L'agent ripete lo stesso controllo.
var roles = []string{"viewer", "operator", "admin"}

type server struct {
	store   *store.Store
	general *rateLimiter
	logins  *rateLimiter
	entries *rateLimiter
	guard   guard
	// panelPorts sono quelle da cui si entra nel pannello
	panelPorts []int
	// setupCode serve a creare il primo admin
	setupCode, setupFile string
	domain               *domain.Panel
}

// New crea l'handler HTTP. webDir contiene la webapp già compilata; setupCode
// viene da SetupCode e sta in setupFile.
func New(st *store.Store, webDir string, panelPorts []int, setupCode, setupFile string, panel *domain.Panel) http.Handler {
	s := &server{store: st, panelPorts: panelPorts, setupCode: setupCode, setupFile: setupFile, domain: panel,
		general: newRateLimiter(600), logins: newRateLimiter(10), entries: newRateLimiter(60)}

	api := http.NewServeMux()
	api.HandleFunc("GET /api/setup/status", s.setupStatus)
	api.HandleFunc("POST /api/setup", s.setup)
	api.HandleFunc("POST /api/auth/login", s.login)
	api.HandleFunc("POST /api/auth/logout", s.logout)
	api.HandleFunc("GET /api/auth/me", s.require("viewer", s.me))
	api.HandleFunc("POST /api/auth/totp/setup", s.require("viewer", s.totpSetup))
	api.HandleFunc("POST /api/auth/totp/enable", s.require("viewer", s.totpEnable))
	api.HandleFunc("POST /api/auth/totp/disable", s.require("viewer", s.totpDisable))
	api.HandleFunc("POST /api/auth/password", s.require("viewer", s.changePassword))
	api.HandleFunc("GET /api/auth/sessions", s.require("viewer", s.sessions))
	api.HandleFunc("POST /api/auth/sessions/revoke", s.require("viewer", s.revokeSession))
	api.HandleFunc("GET /api/auth/logins", s.require("viewer", s.loginHistory))
	api.HandleFunc("GET /api/panel/entry", s.require("admin", s.entry))
	api.HandleFunc("GET /api/panel/domain", s.require("admin", s.panelDomain))
	api.HandleFunc("PUT /api/panel/domain", s.require("admin", s.setPanelDomain))
	api.HandleFunc("PUT /api/panel/entry", s.require("admin", s.setEntry))
	api.HandleFunc("GET /api/system/metrics", s.require("viewer", s.metrics))
	api.HandleFunc("GET /api/system/history", s.require("viewer", s.resourceHistory))
	api.HandleFunc("PUT /api/system/history/retention", s.require("admin", s.setRetention))
	api.HandleFunc("GET /api/system/processes", s.require("viewer", s.processes))
	api.HandleFunc("GET /api/terminal/ws", s.require("admin", s.terminal))
	api.HandleFunc("GET /api/apps", s.require("viewer", s.apps))
	api.HandleFunc("PUT "+uploadPath, s.require("operator", s.uploadBlock))
	api.HandleFunc("DELETE "+uploadPath, s.require("operator", s.uploadCancel))
	api.HandleFunc("GET /api/files/download", s.require("viewer", s.download))
	api.HandleFunc("GET /api/files/favorites", s.require("viewer", s.favorites))
	api.HandleFunc("PUT /api/files/favorites", s.require("viewer", s.setFavorites))
	api.HandleFunc("GET /api/db/backups/download", s.require("admin", s.downloadBackup))
	api.HandleFunc("GET /api/sites/ca", s.require("viewer", s.downloadCA))
	api.HandleFunc("GET /api/docker/hub/search", s.require("viewer", s.hubSearch))
	api.HandleFunc("GET /api/docker/hub/tags", s.require("viewer", s.hubTags))
	api.HandleFunc("POST /api/git/webhook/{token}", s.gitWebhook) // senza sessione: conta il codice segreto
	for pattern, route := range agentRoutes {
		api.HandleFunc(pattern, s.require(route.role, s.forward(route)))
	}
	api.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) {
		fail(w, http.StatusNotFound, "endpoint inesistente")
	})

	// rifiuta le richieste di modifica che arrivano da pagine di altri siti
	crossOrigin := http.NewCrossOriginProtection()
	crossOrigin.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fail(w, http.StatusForbidden, "richiesta da un'altra origine")
	}))

	root := http.NewServeMux()
	root.HandleFunc("GET /health", s.health)
	root.Handle("/api/", s.limit(crossOrigin.Handler(api)))
	root.Handle("/", webApp(webDir))
	return recoverPanics(secureHeaders(s.hideBehindEntry(root)))
}

// ------------------------------------------------------------ middleware

func recoverPanics(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if value := recover(); value != nil {
				if value == http.ErrAbortHandler {
					panic(value)
				}
				log.Printf("panic su %s %s: %v\n%s", r.Method, r.URL.Path, value, debug.Stack())
				fail(w, http.StatusInternalServerError, "errore interno del server")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func secureHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

func (s *server) limit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		limiter := s.general
		if r.URL.Path == "/api/auth/login" {
			limiter = s.logins
		}
		// un caricamento sono migliaia di richieste: il limite serve contro chi non è entrato
		if r.URL.Path == uploadPath && s.hasSession(r) {
			next.ServeHTTP(w, r)
			return
		}
		if !limiter.allow(network(clientIP(r))) {
			w.Header().Set("Retry-After", "60")
			fail(w, http.StatusTooManyRequests, "troppe richieste, riprova tra un minuto")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *server) hasSession(r *http.Request) bool {
	cookie, err := r.Cookie(cookieName)
	if err != nil {
		return false
	}
	_, _, err = s.store.UserBySession(r.Context(), cookie.Value)
	return err == nil
}

type userKey struct{}

func currentUser(r *http.Request) *store.User {
	return r.Context().Value(userKey{}).(*store.User)
}

// require lascia passare solo chi ha una sessione e almeno il ruolo indicato.
func (s *server) require(role string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie(cookieName)
		if err != nil {
			fail(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		user, expires, err := s.store.UserBySession(r.Context(), cookie.Value)
		if errors.Is(err, store.ErrNotFound) {
			fail(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		if err != nil {
			internalError(w, r, err)
			return
		}
		if slices.Index(roles, user.Role) < slices.Index(roles, role) {
			fail(w, http.StatusForbidden, "forbidden")
			return
		}
		if time.Until(expires) < store.SessionLifetime-renewAfter {
			if err := s.store.RenewSession(r.Context(), cookie.Value); err != nil {
				internalError(w, r, err)
				return
			}
			setSessionCookie(w, r, cookie.Value)
		}
		next(w, r.WithContext(context.WithValue(r.Context(), userKey{}, user)))
	}
}

// -------------------------------------------------------------- richiesta

// fromLocalProxy: gli header X-Forwarded-* valgono solo se li manda un reverse
// proxy sulla stessa macchina, altrimenti chiunque potrebbe falsificarli.
func fromLocalProxy(r *http.Request) bool {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	return net.ParseIP(host).IsLoopback()
}

func clientIP(r *http.Request) string {
	if fromLocalProxy(r) {
		// l'ultimo valore è quello aggiunto dal proxy, i precedenti li sceglie il client
		forwarded := r.Header.Get("X-Forwarded-For")
		last := strings.TrimSpace(forwarded[strings.LastIndex(forwarded, ",")+1:])
		if net.ParseIP(last) != nil {
			return last
		}
	}
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	return host
}

func setSessionCookie(w http.ResponseWriter, r *http.Request, token string) {
	setCookie(w, r, cookieName, token, store.SessionLifetime)
}

// setCookie con un valore vuoto cancella il cookie.
func setCookie(w http.ResponseWriter, r *http.Request, name, value string, lifetime time.Duration) {
	cookie := &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   r.TLS != nil || fromLocalProxy(r) && r.Header.Get("X-Forwarded-Proto") == "https",
		MaxAge:   int(lifetime.Seconds()),
	}
	if value == "" {
		cookie.MaxAge = -1
	}
	http.SetCookie(w, cookie)
}

// readObject legge il corpo come oggetto JSON. I valori restano grezzi e i
// nomi dei campi distinguono maiuscole e minuscole, al contrario di una struct.
func readObject(w http.ResponseWriter, r *http.Request, limit int64) (map[string]json.RawMessage, bool) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		if tooLarge := (*http.MaxBytesError)(nil); errors.As(err, &tooLarge) {
			fail(w, http.StatusRequestEntityTooLarge, "richiesta troppo grande")
		}
		return nil, false
	}
	var object map[string]json.RawMessage
	if json.Unmarshal(body, &object) != nil || object == nil {
		fail(w, http.StatusBadRequest, "il corpo deve essere un oggetto JSON")
		return nil, false
	}
	return object, true
}

// readStrings legge un corpo in cui tutti i campi richiesti sono stringhe.
func readStrings(w http.ResponseWriter, r *http.Request, names ...string) (map[string]string, bool) {
	object, ok := readObject(w, r, defaultBodyLimit)
	if !ok {
		return nil, false
	}
	values := map[string]string{}
	for _, name := range names {
		var value *string
		if json.Unmarshal(object[name], &value) != nil || value == nil {
			fail(w, http.StatusBadRequest, "campo mancante o non valido: "+name)
			return nil, false
		}
		values[name] = *value
	}
	return values, true
}

// --------------------------------------------------------------- risposta

func reply(w http.ResponseWriter, body any) { replyStatus(w, http.StatusOK, body) }

func replyStatus(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(body)
}

func fail(w http.ResponseWriter, status int, message string) {
	replyStatus(w, status, map[string]string{"error": message})
}

func internalError(w http.ResponseWriter, r *http.Request, err error) {
	if r.Context().Err() != nil {
		return // il browser ha annullato la richiesta
	}
	log.Printf("%s %s: %v", r.Method, r.URL.Path, err)
	fail(w, http.StatusInternalServerError, "errore interno del server")
}
