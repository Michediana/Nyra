package api

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strings"
	"time"

	"nyra/server/internal/store"
)

const (
	entryCookie   = "nyra_entry"
	entryLifetime = 30 * 24 * time.Hour
)

// hideBehindEntry risponde 404 a chi non conosce l'indirizzo segreto del
// pannello. Aprirlo lascia un cookie, che vale finché l'indirizzo non cambia.
func (s *server) hideBehindEntry(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// i webhook hanno il loro codice segreto; /health serve all'installazione
		if strings.HasPrefix(r.URL.Path, "/api/git/webhook/") || r.URL.Path == "/health" && fromThisMachine(r) {
			next.ServeHTTP(w, r)
			return
		}
		entry, err := s.store.Entry(r.Context())
		if err != nil {
			internalError(w, r, err)
			return
		}
		if entry == "" {
			next.ServeHTTP(w, r)
			return
		}
		if cookie, err := r.Cookie(entryCookie); err == nil && same(cookie.Value, entryValue(entry)) || s.hasSession(r) {
			if r.URL.Path == "/"+entry {
				http.Redirect(w, r, "/login", http.StatusSeeOther)
				return
			}
			next.ServeHTTP(w, r)
			return
		}
		// superato il limite anche l'indirizzo giusto sembra sbagliato
		if s.entries.allow(network(clientIP(r))) && r.Method == http.MethodGet &&
			same(strings.Trim(r.URL.Path, "/"), entry) {
			setEntryCookie(w, r, entry)
			w.Header().Set("Cache-Control", "no-store")
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			fail(w, http.StatusNotFound, "not found")
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		http.NotFound(w, r)
	})
}

// fromThisMachine vale anche quando il pannello ascolta solo su un indirizzo di rete.
func fromThisMachine(r *http.Request) bool {
	local, _ := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	if local == nil {
		return fromLocalProxy(r)
	}
	here, _, _ := net.SplitHostPort(local.String())
	remote, _, _ := net.SplitHostPort(r.RemoteAddr)
	return fromLocalProxy(r) || here == remote
}

func same(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

func entryValue(entry string) string {
	sum := sha256.Sum256([]byte("nyra entry " + entry))
	return hex.EncodeToString(sum[:])
}

func setEntryCookie(w http.ResponseWriter, r *http.Request, entry string) {
	if entry == "" {
		return
	}
	setCookie(w, r, entryCookie, entryValue(entry), entryLifetime)
}

func (s *server) entry(w http.ResponseWriter, r *http.Request) {
	entry, err := s.store.Entry(r.Context())
	if err != nil {
		internalError(w, r, err)
		return
	}
	reply(w, map[string]string{"entry": entry})
}

// setEntry: un valore vuoto toglie l'indirizzo segreto, null ne crea uno nuovo.
func (s *server) setEntry(w http.ResponseWriter, r *http.Request) {
	object, ok := readObject(w, r, defaultBodyLimit)
	if !ok {
		return
	}
	var wanted *string
	if raw, sent := object["entry"]; !sent || json.Unmarshal(raw, &wanted) != nil {
		fail(w, http.StatusBadRequest, "campo mancante o non valido: entry")
		return
	}
	entry := store.NewEntry()
	if wanted != nil {
		entry = *wanted
	}
	if entry != "" && !store.ValidEntry(entry) {
		fail(w, http.StatusBadRequest,
			"servono da 8 a 64 caratteri tra lettere, numeri, _ e -, diversi dal nome di una pagina del pannello")
		return
	}
	if err := s.store.SetEntry(r.Context(), entry); err != nil {
		internalError(w, r, err)
		return
	}
	setEntryCookie(w, r, entry)
	reply(w, map[string]string{"entry": entry})
}

// health dice se il server funziona, database compreso.
func (s *server) health(w http.ResponseWriter, r *http.Request) {
	if _, err := s.store.HasUsers(r.Context()); err != nil {
		internalError(w, r, errors.Join(errors.New("database"), err))
		return
	}
	reply(w, map[string]string{"status": "ok"})
}
