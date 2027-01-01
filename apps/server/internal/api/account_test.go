package api

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"nyra/server/internal/auth"
	"nyra/server/internal/store"
)

const wrongPassword = `{"username":"admin","password":"sbagliata"}`

// from finge un client diverso, visto dal proxy locale.
func from(ip string) []string { return []string{"X-Forwarded-For", ip} }

func TestBlockStopsOnlyWhoFails(t *testing.T) {
	c, _ := start(t)
	c.expect(200, "POST", "/api/setup", credentials, from("198.51.100.1")...)
	attacker := newClient(t, c.base)
	for _, name := range []string{"admin", "nessuno"} {
		body := strings.Replace(wrongPassword, "admin", name, 1)
		ip := map[string]string{"admin": "203.0.113.1", "nessuno": "203.0.113.2"}[name]
		for range perClient {
			if got := attacker.expect(401, "POST", "/api/auth/login", body, from(ip)...); got["error"] != "username o password non corretti" {
				t.Errorf("%s: la risposta non deve dire se l'utente esiste: %v", name, got)
			}
		}
		attacker.expect(429, "POST", "/api/auth/login", body, from(ip)...)
	}
	// anche la password giusta, da lì
	attacker.expect(429, "POST", "/api/auth/login", credentials, from("203.0.113.1")...)
	// da un altro indirizzo si entra, e chi è già entrato può farlo anche dallo stesso
	newClient(t, c.base).expect(200, "POST", "/api/auth/login", credentials, from("198.51.100.7")...)
	c.expect(200, "POST", "/api/auth/login", credentials, from("203.0.113.1")...)
}

func TestOpenSessionBecomesKnownBrowser(t *testing.T) {
	c, st := start(t)
	id := c.expect(200, "POST", "/api/setup", credentials)["id"].(string)
	token, err := st.CreateSession(t.Context(), id, "", "") // come quelle di prima della 0.1.2
	if err != nil {
		t.Fatal(err)
	}
	old := newClient(t, c.base)
	_, _, response := old.do("GET", "/api/auth/me", "", "Cookie", cookieName+"="+token)
	if len(response.Cookies()) != 1 || response.Cookies()[0].Name != deviceCookie {
		t.Fatalf("cookie: %v", response.Cookies())
	}
	for range perClient {
		newClient(t, c.base).expect(401, "POST", "/api/auth/login", wrongPassword)
	}
	old.expect(200, "POST", "/api/auth/login", credentials)
}

func TestNewPasswordClearsBlock(t *testing.T) {
	c, st := start(t)
	id := c.expect(200, "POST", "/api/setup", credentials)["id"].(string)
	visitor := newClient(t, c.base)
	for range perClient {
		visitor.expect(401, "POST", "/api/auth/login", wrongPassword)
	}
	visitor.expect(429, "POST", "/api/auth/login", credentials)
	if err := st.SetPassword(t.Context(), id, auth.HashPassword("dal-server-1"), ""); err != nil {
		t.Fatal(err)
	}
	visitor.expect(200, "POST", "/api/auth/login", `{"username":"admin","password":"dal-server-1"}`)
}

func TestManyAddressesDoNotLockOutKnownBrowsers(t *testing.T) {
	c, _ := start(t)
	c.expect(200, "POST", "/api/setup", credentials)
	attacker := newClient(t, c.base)
	for i := range perAccount {
		attacker.expect(401, "POST", "/api/auth/login", wrongPassword, from(fmt.Sprintf("203.0.113.%d", i+1))...)
	}
	attacker.expect(429, "POST", "/api/auth/login", credentials, from("203.0.113.200")...)
	c.expect(200, "POST", "/api/auth/login", credentials)
	// anche un browser conosciuto ha un limite
	for range perClient {
		c.expect(401, "POST", "/api/auth/login", wrongPassword, from("198.51.100.9")...)
	}
	c.expect(429, "POST", "/api/auth/login", credentials, from("198.51.100.9")...)
}

func TestRateLimit(t *testing.T) {
	c, _ := start(t)
	c.expect(200, "POST", "/api/setup", credentials)
	for range 10 {
		c.expect(200, "POST", "/api/auth/login", credentials, from("2001:db8::1")...)
	}
	// con IPv6 chi cambia indirizzo nella sua rete resta lo stesso client
	c.expect(429, "POST", "/api/auth/login", credentials, from("2001:db8::ffff:2")...)
	c.expect(200, "POST", "/api/auth/login", credentials, from("2001:db8:0:1::1")...)
}

func TestGuard(t *testing.T) {
	var g guard
	k := key(2, "a", "b")
	if g.take(k) > 0 || g.take(k) > 0 || g.take(k) <= 0 {
		t.Fatal("dopo due tentativi il terzo va fermato")
	}
	g.refund(k)
	if g.take(k) > 0 {
		t.Error("un tentativo restituito non deve contare")
	}
	entry := g.entries[k.id]
	entry.until = time.Now().Add(-time.Second)
	g.entries[k.id] = entry
	if g.take(k) > 0 || g.entries[k.id].count != 1 {
		t.Error("passato il blocco si ricomincia da capo")
	}
	if key(2, "a", "b").id == key(2, "ab", "").id {
		t.Error("parti diverse non devono dare la stessa chiave")
	}
}

func TestChangePasswordClosesOtherSessions(t *testing.T) {
	c, _ := start(t)
	c.expect(200, "POST", "/api/setup", credentials)
	other := newClient(t, c.base)
	other.expect(200, "POST", "/api/auth/login", credentials)
	c.expect(401, "POST", "/api/auth/password", `{"current":"sbagliata","password":"un-altra-password"}`)
	c.expect(400, "POST", "/api/auth/password", `{"current":"password-lunga","password":"corta"}`)
	other.expect(200, "GET", "/api/auth/me", "")
	c.expect(200, "POST", "/api/auth/password", `{"current":"password-lunga","password":"un-altra-password"}`)
	c.expect(200, "GET", "/api/auth/me", "")
	other.expect(401, "GET", "/api/auth/me", "")
	other.expect(401, "POST", "/api/auth/login", credentials)
	other.expect(200, "POST", "/api/auth/login", `{"username":"admin","password":"un-altra-password"}`)
	// chi ha rubato una sessione non può provare password all'infinito
	for range perClient {
		c.expect(401, "POST", "/api/auth/password", `{"current":"sbagliata","password":"un-altra-password"}`)
	}
	c.expect(429, "POST", "/api/auth/totp/setup", `{"password":"un-altra-password"}`)
}

func TestSessionsAndLogins(t *testing.T) {
	c, st := start(t)
	c.expect(200, "POST", "/api/setup", credentials, "User-Agent", "Uno")
	other := newClient(t, c.base)
	other.expect(401, "POST", "/api/auth/login", `{"username":"password-per-sbaglio","password":"x"}`)
	other.expect(401, "POST", "/api/auth/login", wrongPassword)
	other.expect(200, "POST", "/api/auth/login", credentials, "User-Agent", "Due")

	list := c.expect(200, "GET", "/api/auth/sessions", "")["sessions"].([]any)
	if len(list) != 2 {
		t.Fatalf("sessioni: %v", list)
	}
	for _, item := range list {
		session := item.(map[string]any)
		if session["current"] != (session["userAgent"] == "Uno") || session["ip"] != "127.0.0.1" {
			t.Errorf("sessione inattesa: %v", session)
		}
		if session["current"] == false {
			c.expect(200, "POST", "/api/auth/sessions/revoke", fmt.Sprintf(`{"id":%q}`, session["id"]))
		}
	}
	other.expect(401, "GET", "/api/auth/me", "")
	other.expect(200, "POST", "/api/auth/login", credentials)
	c.expect(200, "POST", "/api/auth/sessions/revoke", `{"id":""}`)
	other.expect(401, "GET", "/api/auth/me", "")
	c.expect(200, "GET", "/api/auth/me", "")

	outcomes := ""
	for _, item := range c.expect(200, "GET", "/api/auth/logins", "")["logins"].([]any) {
		login := item.(map[string]any)
		outcomes += login["outcome"].(string) + ":" + login["username"].(string) + " "
	}
	if outcomes != "ok:admin ok:admin password:admin unknown: ok:admin " {
		t.Errorf("accessi: %s", outcomes)
	}
	if err := st.RecordLogin(t.Context(), nil, store.Login{Outcome: store.LoginUnknownUser, UserAgent: strings.Repeat("è", 400)}); err != nil {
		t.Error(err)
	}
}

func TestRevokedSessionClosesTerminal(t *testing.T) {
	previous := sessionCheck
	sessionCheck = 20 * time.Millisecond
	listener := listenAgent(t)
	defer listener.Close()
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		var request agentRequest
		json.Unmarshal(readFrame(conn), &request)
		out, _ := json.Marshal(map[string]any{"id": request.ID, "ok": true, "result": nil})
		binary.Write(conn, binary.BigEndian, uint32(len(out)))
		conn.Write(append(out, "pronto"...))
		for readFrame(conn) != nil { // finché il server non chiude
		}
		conn.Close()
	}()
	c, _ := start(t)
	t.Cleanup(func() { sessionCheck = previous })
	c.expect(200, "POST", "/api/setup", credentials)
	socket, _, err := websocket.Dial(t.Context(), c.base+"/api/terminal/ws?domain=a.test", &websocket.DialOptions{HTTPClient: c.http})
	if err != nil {
		t.Fatal(err)
	}
	defer socket.CloseNow()
	if _, _, err := socket.Read(t.Context()); err != nil {
		t.Fatal(err)
	}
	other := newClient(t, c.base)
	other.expect(200, "POST", "/api/auth/login", credentials)
	other.expect(200, "POST", "/api/auth/sessions/revoke", `{"id":""}`)
	done := make(chan error, 1)
	go func() {
		_, _, err := socket.Read(t.Context())
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Error("arrivato altro output")
		}
	case <-time.After(5 * time.Second):
		t.Error("il terminale è rimasto aperto")
	}
}

func TestEntry(t *testing.T) {
	c, st := start(t)
	c.expect(200, "POST", "/api/setup", credentials)
	for _, wrong := range []string{"corto", "con spazi dentro", "../../../etc", "Database", strings.Repeat("a", 65)} {
		c.expect(400, "PUT", "/api/panel/entry", fmt.Sprintf(`{"entry":%q}`, wrong))
	}
	c.expect(400, "PUT", "/api/panel/entry", `{}`)
	c.expect(200, "PUT", "/api/panel/entry", `{"entry":"Segreto-123"}`)

	visitor := newClient(t, c.base)
	hidden := func(v *client) {
		t.Helper()
		for _, path := range []string{"/", "/login", "/assets/a.js", "/api/setup/status", "/api/auth/me", "/segreto-123", "/Segreto-1234", "/api/git/webhook"} {
			v.expect(404, "GET", path, "")
		}
		v.expect(404, "POST", "/api/auth/login", credentials)
		v.expect(404, "POST", "/Segreto-123", "")
	}
	hidden(visitor)
	visitor.expect(200, "GET", "/health", "") // dalla stessa macchina
	if status, _, _ := visitor.do("POST", "/api/git/webhook/inesistente", ""); status == 200 {
		t.Error("webhook inesistente accettato")
	}
	status, _, response := visitor.do("GET", "/Segreto-123", "")
	if status != 200 || response.Request.URL.Path != "/login" {
		t.Errorf("l'indirizzo giusto deve portare al login: %d %s", status, response.Request.URL)
	}
	visitor.expect(200, "POST", "/api/auth/login", credentials)
	visitor.expect(200, "POST", "/api/auth/logout", "")
	visitor.expect(200, "GET", "/login", "")

	// cambiandolo il vecchio cookie non vale più, ma chi è dentro ci resta
	entry := c.expect(200, "PUT", "/api/panel/entry", `{"entry":null}`)["entry"].(string)
	if !store.ValidEntry(entry) || c.expect(200, "GET", "/api/panel/entry", "")["entry"] != entry {
		t.Errorf("indirizzo generato: %q", entry)
	}
	hidden(visitor)
	c.expect(200, "GET", "/api/auth/me", "")

	guesser := newClient(t, c.base)
	for range 60 {
		guesser.expect(404, "GET", "/prova", "", from("203.0.113.5")...)
	}
	guesser.expect(404, "GET", "/"+entry, "", from("203.0.113.5")...)
	guesser.expect(200, "GET", "/"+entry, "", from("203.0.113.6")...)

	if err := st.SetEntry(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
	newClient(t, c.base).expect(200, "GET", "/login", "")
}
