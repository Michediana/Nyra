package api

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"nyra/server/internal/store"
)

type client struct {
	t    *testing.T
	base string
	http *http.Client
}

func start(t *testing.T) (*client, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "con spazi", "nyra.db"))
	if err != nil {
		t.Fatal(err)
	}
	web := t.TempDir()
	os.Mkdir(filepath.Join(web, "assets"), 0o755)
	os.WriteFile(filepath.Join(web, "index.html"), []byte("<html>spa</html>"), 0o644)
	os.WriteFile(filepath.Join(web, "assets", "a.js"), []byte("js"), 0o644)
	os.WriteFile(filepath.Join(filepath.Dir(web), "segreto"), []byte("no"), 0o644)
	server := httptest.NewServer(New(st, web, []int{4000}, "ABCD-EFGH-IJKL-MNOP", filepath.Join(web, "setup-code")))
	t.Cleanup(func() { server.Close(); st.Close() })
	return newClient(t, server.URL), st
}

func newClient(t *testing.T, base string) *client {
	jar, _ := cookiejar.New(nil)
	return &client{t, base, &http.Client{Jar: jar}}
}

func (c *client) do(method, path, body string, headers ...string) (int, map[string]any, *http.Response) {
	c.t.Helper()
	request, _ := http.NewRequest(method, c.base+path, strings.NewReader(body))
	for i := 0; i < len(headers); i += 2 {
		request.Header.Set(headers[i], headers[i+1])
	}
	response, err := c.http.Do(request)
	if err != nil {
		c.t.Fatal(err)
	}
	defer response.Body.Close()
	raw, _ := io.ReadAll(response.Body)
	var parsed map[string]any
	json.Unmarshal(raw, &parsed)
	if parsed == nil {
		parsed = map[string]any{"raw": string(raw)}
	}
	return response.StatusCode, parsed, response
}

func (c *client) expect(status int, method, path, body string, headers ...string) map[string]any {
	c.t.Helper()
	got, parsed, _ := c.do(method, path, body, headers...)
	if got != status {
		c.t.Fatalf("%s %s: stato %d invece di %d: %v", method, path, got, status, parsed)
	}
	return parsed
}

// il login ignora setupCode
const credentials = `{"username":"admin","password":"password-lunga","setupCode":"abcdefghijklmnop"}`

func TestSetupAndSession(t *testing.T) {
	c, _ := start(t)
	if c.expect(200, "GET", "/api/setup/status", "")["needsSetup"] != true {
		t.Error("un database vuoto deve chiedere il setup")
	}
	c.expect(401, "GET", "/api/auth/me", "")
	c.expect(400, "POST", "/api/setup", `{"username":"admin","password":"password-lunga"}`)
	c.expect(403, "POST", "/api/setup", `{"username":"admin","password":"password-lunga","setupCode":"sbagliato"}`)
	c.expect(400, "POST", "/api/setup", `{"username":"a","password":"password-lunga","setupCode":"abcdefghijklmnop"}`)
	c.expect(400, "POST", "/api/setup", `{"username":"admin","password":"corta","setupCode":"abcdefghijklmnop"}`)
	c.expect(200, "POST", "/api/setup", credentials)
	c.expect(403, "POST", "/api/setup", credentials)
	me := c.expect(200, "GET", "/api/auth/me", "")
	if me["username"] != "admin" || me["role"] != "admin" || me["totpEnabled"] != false {
		t.Errorf("utente inatteso: %v", me)
	}
	c.expect(200, "POST", "/api/auth/logout", "")
	c.expect(401, "GET", "/api/auth/me", "")
	c.expect(200, "POST", "/api/auth/login", credentials)
	c.expect(200, "GET", "/api/auth/me", "")
}

func TestCookieIsSecureOnlyBehindHTTPS(t *testing.T) {
	c, _ := start(t)
	_, _, response := c.do("POST", "/api/setup", credentials)
	cookie := response.Cookies()[0]
	if cookie.Secure || !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode {
		t.Errorf("cookie inatteso: %v", cookie)
	}
	_, _, response = c.do("POST", "/api/auth/login", credentials, "X-Forwarded-Proto", "https")
	if !response.Cookies()[0].Secure {
		t.Error("dietro un proxy HTTPS il cookie deve essere Secure")
	}
}

func TestLockoutAndRateLimit(t *testing.T) {
	c, _ := start(t)
	c.expect(200, "POST", "/api/setup", credentials)
	for range 5 {
		c.expect(401, "POST", "/api/auth/login", `{"username":"admin","password":"sbagliata"}`)
	}
	c.expect(423, "POST", "/api/auth/login", credentials)
	for range 4 {
		c.expect(423, "POST", "/api/auth/login", credentials)
	}
	c.expect(429, "POST", "/api/auth/login", credentials)
	// un altro client, visto dal proxy locale, ha il suo conteggio
	c.expect(423, "POST", "/api/auth/login", credentials, "X-Forwarded-For", "1.1.1.1, 203.0.113.9")
}

func TestRecoveryCodesWorkOnce(t *testing.T) {
	c, st := start(t)
	id := c.expect(200, "POST", "/api/setup", credentials)["id"].(string)
	setup := c.expect(200, "POST", "/api/auth/totp/setup", "")
	if !strings.HasPrefix(setup["qrCodeDataUrl"].(string), "data:image/png;base64,") {
		t.Error("QR mancante")
	}
	c.expect(401, "POST", "/api/auth/totp/enable", `{"code":"abc"}`)
	if err := st.EnableTOTP(t.Context(), id, []string{"aaaaa-bbbbb"}); err != nil {
		t.Fatal(err)
	}
	if c.expect(401, "POST", "/api/auth/login", credentials)["totpRequired"] != true {
		t.Error("il codice 2FA deve essere richiesto")
	}
	withCode := `{"username":"admin","password":"password-lunga","totpCode":"aaaaa-bbbbb"}`
	c.expect(200, "POST", "/api/auth/login", withCode)
	c.expect(401, "POST", "/api/auth/login", withCode)
	c.expect(401, "POST", "/api/auth/totp/disable", `{"password":"sbagliata"}`)
	c.expect(200, "POST", "/api/auth/totp/disable", `{"password":"password-lunga"}`)
	c.expect(200, "POST", "/api/auth/login", credentials)
}

func TestCrossOriginIsRejected(t *testing.T) {
	c, _ := start(t)
	c.expect(403, "POST", "/api/setup", credentials, "Origin", "https://evil.example")
	c.expect(200, "POST", "/api/setup", credentials)
	c.expect(403, "POST", "/api/auth/logout", "", "Sec-Fetch-Site", "cross-site")
	status, _, _ := c.do("GET", "/api/terminal/ws", "", "Origin", "https://evil.example",
		"Connection", "Upgrade", "Upgrade", "websocket", "Sec-WebSocket-Version", "13",
		"Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
	if status != 403 {
		t.Errorf("terminale aperto da un'altra origine: %d", status)
	}
}

func TestSystemEndpoints(t *testing.T) {
	c, _ := start(t)
	c.expect(401, "GET", "/api/system/processes", "")
	c.expect(200, "POST", "/api/setup", credentials)
	metrics := c.expect(200, "GET", "/api/system/metrics", "")
	if metrics["memory"].(map[string]any)["usedBytes"].(float64) <= 0 ||
		metrics["cpu"].(map[string]any)["cores"].(float64) < 1 || metrics["disks"] == nil {
		t.Errorf("metriche incomplete: %v", metrics)
	}
	found := false
	for _, item := range c.expect(200, "GET", "/api/system/processes", "")["processes"].([]any) {
		process := item.(map[string]any)
		if int(process["pid"].(float64)) == os.Getpid() {
			found = process["memoryBytes"].(float64) > 0 && process["name"] != ""
		}
	}
	if !found {
		t.Error("il processo del test non compare nell'elenco")
	}
}

func TestWebApp(t *testing.T) {
	c, _ := start(t)
	for path, want := range map[string]string{"/": "spa", "/docker/images": "spa", "/assets/a.js": "js", "/%2e%2e/segreto": "spa", "/..%5csegreto": "spa"} {
		status, body, _ := c.do("GET", path, "")
		if status != 200 || !strings.Contains(fmt.Sprint(body["raw"]), want) {
			t.Errorf("%s: %d %v", path, status, body)
		}
	}
	c.expect(404, "GET", "/assets/vecchio.js", "")
	c.expect(404, "GET", "/api/inesistente", "")
}

// agentRequest è ciò che l'agent finto riceve.
type agentRequest struct {
	ID        string
	Identity  struct{ Username, Role string }
	Operation struct {
		Type    string
		Payload map[string]any
	}
}

func fakeAgent(t *testing.T, handle func(agentRequest) map[string]any) {
	listener := listenAgent(t)
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				var length uint32
				if binary.Read(conn, binary.BigEndian, &length) != nil {
					return
				}
				raw := make([]byte, length)
				io.ReadFull(conn, raw)
				var request agentRequest
				json.Unmarshal(raw, &request)
				if request.Operation.Type == "fs.upload" {
					binary.Read(conn, binary.BigEndian, &length)
					content := make([]byte, length)
					io.ReadFull(conn, content)
					request.Operation.Payload["content"] = string(content)
				}
				response := handle(request)
				if response["id"] == nil {
					response["id"] = request.ID
				}
				out, _ := json.Marshal(response)
				binary.Write(conn, binary.BigEndian, uint32(len(out)))
				conn.Write(out)
			}()
		}
	}()
}

func TestAgentRoutes(t *testing.T) {
	var last agentRequest
	fakeAgent(t, func(r agentRequest) map[string]any {
		last = r
		switch r.Operation.Type {
		case "fs.read":
			// il file cresce durante il download
			offset := int(r.Operation.Payload["offset"].(float64))
			return map[string]any{"ok": true, "result": map[string]any{"name": "è +.txt", "sizeBytes": 4 + offset,
				"contentBase64": base64.StdEncoding.EncodeToString([]byte("ciao!!!!")[offset : offset+3])}}
		case "db.backup.read":
			if r.Operation.Payload["id"] == "x" {
				return map[string]any{"ok": false, "error": "backup non trovato"}
			}
			offset := int(r.Operation.Payload["offset"].(float64))
			return map[string]any{"ok": true, "result": map[string]any{
				"sizeBytes": 10, "contentBase64": []byte("ciao mondo"[offset:min(10, offset+4)])}}
		case "fs.delete":
			return map[string]any{"ok": false, "error": "non puoi"}
		case "fs.rename":
			return map[string]any{"id": "unknown", "ok": false, "error": "invalid request"}
		}
		return map[string]any{"ok": true, "result": map[string]any{"supported": true}}
	})
	c, _ := start(t)
	c.expect(401, "GET", "/api/docker", "")
	c.expect(200, "POST", "/api/setup", credentials)

	c.expect(200, "GET", "/api/docker/containers/logs?id=abc&tail=500&altro=1", "")
	if p := last.Operation.Payload; last.Operation.Type != "docker.container.logs" || last.Identity.Role != "admin" ||
		p["id"] != "abc" || p["tail"] != 500.0 || len(p) != 2 {
		t.Errorf("richiesta inattesa: %+v", last)
	}
	if c.expect(200, "POST", "/api/stack/check", `{}`)["ok"] != true || last.Operation.Type != "stack.check" {
		t.Errorf("richiesta inattesa: %+v", last)
	}
	c.expect(200, "GET", "/api/sites/job/j1", "")
	if last.Operation.Payload["jobId"] != "j1" {
		t.Errorf("jobId non inoltrato: %+v", last)
	}
	c.expect(200, "POST", "/api/sites/create", `{"domain":"a.test","kind":"node","nodeVersion":"24","startCommand":"npm start","publicDir":"public","rewrite":"spa","root":"/etc"}`)
	if p := last.Operation.Payload; p["nodeVersion"] != "24" || p["startCommand"] != "npm start" || p["publicDir"] != "public" || p["rewrite"] != "spa" || len(p) != 6 {
		t.Errorf("campi inattesi: %v", p)
	}
	c.expect(200, "POST", "/api/sites/databases/link", `{"domain":"a.test","instanceId":"mysql@8.4","name":"x","username":"u"}`)
	if p := last.Operation.Payload; last.Operation.Type != "site.database.link" || p["instanceId"] != "mysql@8.4" || len(p) != 3 {
		t.Errorf("campi inattesi: %+v", last)
	}
	c.expect(200, "GET", "/api/sites/web-logs?domain=a.test&source=error&tail=50", "")
	if p := last.Operation.Payload; last.Operation.Type != "site.logs" || p["source"] != "error" || p["tail"] != 50.0 || len(p) != 3 {
		t.Errorf("campi inattesi: %+v", last)
	}
	c.expect(200, "POST", "/api/sites/delete", `{"domain":"a.test","deleteFiles":true}`)
	if last.Operation.Payload["deleteFiles"] != true {
		t.Errorf("deleteFiles non inoltrato: %+v", last)
	}
	c.expect(200, "GET", "/api/sites/ssh?domain=a.test", "")
	if last.Operation.Type != "site.ssh.get" {
		t.Errorf("richiesta inattesa: %+v", last)
	}
	c.expect(200, "POST", "/api/sites/ssh/key-add", `{"domain":"a.test","name":"io","publicKey":"ssh-ed25519 A","x":1}`)
	if p := last.Operation.Payload; last.Operation.Type != "site.ssh.key.add" || p["publicKey"] != "ssh-ed25519 A" || len(p) != 3 {
		t.Errorf("campi inattesi: %+v", last)
	}
	c.expect(200, "POST", "/api/sites/ssh/key-remove", `{"domain":"a.test","fingerprint":"SHA256:x"}`)
	if p := last.Operation.Payload; last.Operation.Type != "site.ssh.key.remove" || p["fingerprint"] != "SHA256:x" {
		t.Errorf("campi inattesi: %+v", last)
	}
	// i campi sconosciuti, o con maiuscole diverse, non passano
	if c.expect(200, "POST", "/api/files/mkdir", `{"path":"/a","name":"b","Path":"/c","x":1}`)["ok"] != true {
		t.Error("manca ok")
	}
	if p := last.Operation.Payload; p["path"] != "/a" || len(p) != 2 {
		t.Errorf("campi inattesi: %v", p)
	}
	if c.expect(400, "POST", "/api/files/delete", `{"path":"/a"}`)["error"] != "non puoi" {
		t.Error("il messaggio dell'agent deve arrivare al client")
	}
	c.expect(400, "POST", "/api/files/rename", `{}`)
	c.expect(400, "POST", "/api/files/mkdir", `[]`)
	c.expect(413, "POST", "/api/files/mkdir", `{"path":"`+strings.Repeat("a", 2<<20)+`"}`)
	c.expect(200, "POST", "/api/files/upload", `{"path":"/","name":"a","contentBase64":"`+strings.Repeat("A", 6<<20)+`"}`)

	status, body, response := c.do("GET", "/api/files/download?path=/x", "")
	if status != 200 || body["raw"] != "ciao" ||
		response.Header.Get("Content-Disposition") != "attachment; filename*=UTF-8''%C3%A8%20%2B.txt" {
		t.Errorf("download: %d %v %v", status, body, response.Header)
	}
	// il corpo di un blocco arriva così com'è, e i blocchi non hanno un limite al minuto
	block := "/api/files/upload?path=/a&folder=b/c&name=x%2B.zip&id=abc&offset=5242880&size=9000000000"
	for range 700 {
		c.expect(200, "PUT", block, "\x00\xffz")
	}
	if p := last.Operation.Payload; last.Operation.Type != "fs.upload" || p["path"] != "/a" || p["name"] != "x+.zip" ||
		fmt.Sprint(p["folder"]) != "[b c]" || p["uploadId"] != "abc" || p["offset"] != 5242880.0 || p["sizeBytes"] != 9e9 ||
		p["content"] != "\x00\xffz" {
		t.Errorf("blocco: %+v", last)
	}
	c.expect(200, "PUT", block, strings.Repeat("x", 5<<20))
	c.expect(413, "PUT", block, strings.Repeat("x", 5<<20+1))
	c.expect(400, "PUT", "/api/files/upload?path=/a&name=x&id=abc&size=1", "x")
	c.expect(200, "DELETE", "/api/files/upload?path=/a&id=abc", "")
	if p := last.Operation.Payload; last.Operation.Type != "fs.upload.cancel" || len(p) != 2 {
		t.Errorf("annullamento: %+v", last)
	}
	c.expect(200, "POST", "/api/db/users/create", `{"instanceId":"mysql@8.4","username":"a","password":"segretissima","databases":["x"],"host":"%"}`)
	if p := last.Operation.Payload; p["password"] != "segretissima" || len(p) != 4 {
		t.Errorf("campi inattesi: %v", p)
	}
	// un backup arriva un pezzo alla volta
	status, body, response = c.do("GET", "/api/db/backups/download?id=mysql@8.4/a.sql.gz", "")
	if status != 200 || body["raw"] != "ciao mondo" || response.Header.Get("Content-Length") != "10" ||
		response.Header.Get("Content-Disposition") != "attachment; filename*=UTF-8''mysql-8.4_a.sql.gz" {
		t.Errorf("backup: %d %v %v", status, body, response.Header)
	}
	c.expect(400, "GET", "/api/db/backups/download?id=x", "")
	c.expect(200, "POST", "/api/db/backups/schedule", `{"instanceId":"mysql@8.4","enabled":true,"hour":3,"keep":7}`)
	if p := last.Operation.Payload; p["enabled"] != true || p["hour"] != 3.0 || len(p) != 4 {
		t.Errorf("campi inattesi: %v", p)
	}
	c.expect(200, "POST", "/api/db/backups/remote", `{"kind":"sftp","folder":"a","keep":0,"host":"h","port":22,"username":"u","auth":"password","password":"p","hostKey":"k","saved":true}`)
	if p := last.Operation.Payload; last.Operation.Type != "db.backup.remote.set" || p["hostKey"] != "k" || p["keep"] != 0.0 || len(p) != 9 {
		t.Errorf("campi inattesi: %v", p)
	}
	c.expect(200, "POST", "/api/db/backups/delete", `{"id":"x","remote":true}`)
	if last.Operation.Payload["remote"] != true {
		t.Errorf("campi inattesi: %+v", last)
	}
	apps := c.expect(200, "GET", "/api/apps", "")
	if len(apps["catalog"].([]any)) == 0 || apps["supported"] != true {
		t.Errorf("catalogo mancante: %v", apps)
	}
}

func TestAgentDown(t *testing.T) {
	t.Setenv("NYRA_AGENT_SOCKET_PATH", missingAgent(t))
	c, _ := start(t)
	c.expect(200, "POST", "/api/setup", credentials)
	c.expect(502, "GET", "/api/docker", "")
}
