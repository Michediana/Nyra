package listen

import (
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"
)

func TestHTTPAndHTTPSOnOnePort(t *testing.T) {
	file := filepath.Join(t.TempDir(), "panel.pem")
	certificates, err := OpenCertificates(file)
	if err != nil {
		t.Fatal(err)
	}
	again, err := OpenCertificates(file)
	if err != nil || again.Fingerprint() != certificates.Fingerprint() {
		t.Errorf("un riavvio non deve cambiare il certificato: %v", err)
	}
	inner, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS != nil {
			io.WriteString(w, "cifrata")
		} else {
			io.WriteString(w, "in chiaro")
		}
	})}
	done := make(chan error, 1)
	go func() { done <- server.Serve(TLS(inner, certificates)) }()

	silent, err := net.Dial("tcp", inner.Addr().String()) // non deve bloccare gli altri
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	client := &http.Client{Timeout: 5 * time.Second,
		Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	for scheme, want := range map[string]string{"http": "in chiaro", "https": "cifrata"} {
		response, err := client.Get(scheme + "://" + inner.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(response.Body)
		response.Body.Close()
		if string(body) != want {
			t.Errorf("%s: %s", scheme, body)
		}
	}
	server.Close()
	select {
	case err := <-done:
		if err != http.ErrServerClosed {
			t.Error(err)
		}
	case <-time.After(5 * time.Second):
		t.Error("il server non si è fermato")
	}
}

func TestRequireTLS(t *testing.T) {
	handler := RequireTLS(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }))
	for _, c := range []struct {
		method, from, path string
		secure             bool
		status             int
	}{
		{"GET", "203.0.113.9:1", "/login?a=b", false, 307},
		{"POST", "203.0.113.9:1", "/api/auth/login", false, 403},
		{"POST", "203.0.113.9:1", "/api/git/webhook/abc", false, 204},
		{"POST", "203.0.113.9:1", "/api/auth/login", true, 204},
		{"POST", "127.0.0.1:1", "/api/auth/login", false, 204},
		{"GET", "[::1]:1", "/", false, 204},
	} {
		r := httptest.NewRequest(c.method, "http://panel.test:4000"+c.path, nil)
		r.RemoteAddr = c.from
		if c.secure {
			r.TLS = &tls.ConnectionState{}
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != c.status {
			t.Errorf("%+v: %d", c, w.Code)
		}
		if c.status == 307 && w.Header().Get("Location") != "https://panel.test:4000/login?a=b" {
			t.Errorf("rinvio a %s", w.Header().Get("Location"))
		}
	}
}
