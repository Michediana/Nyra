// Package listen fa rispondere il pannello in HTTPS e in HTTP sulla stessa
// porta: il primo byte di una connessione dice quale dei due sta arrivando.
package listen

import (
	"bufio"
	"crypto/tls"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// firstByteTimeout: chi si collega e tace non deve occupare una connessione.
const firstByteTimeout = 10 * time.Second

// tlsHandshake è il primo byte di ogni connessione TLS.
const tlsHandshake = 0x16

type listener struct {
	net.Listener
	config  *tls.Config
	ready   chan net.Conn
	closed  chan struct{}
	failure error
	once    sync.Once
}

// TLS distingue le connessioni cifrate da quelle in chiaro che arrivano a inner.
func TLS(inner net.Listener, certificates *Certificates) net.Listener {
	l := &listener{
		Listener: inner,
		// niente HTTP/2: il terminale prende il controllo della connessione
		config: &tls.Config{GetCertificate: certificates.choose, NextProtos: []string{"http/1.1"}, MinVersion: tls.VersionTLS12},
		ready:  make(chan net.Conn), closed: make(chan struct{}),
	}
	go l.accept()
	return l
}

func (l *listener) accept() {
	wait := 5 * time.Millisecond
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			// per esempio troppi file aperti: passa da sé
			if temporary, ok := err.(net.Error); ok && temporary.Temporary() {
				time.Sleep(wait)
				wait = min(2*wait, time.Second)
				continue
			}
			l.stop(err)
			return
		}
		wait = 5 * time.Millisecond
		go l.sort(conn)
	}
}

func (l *listener) sort(conn net.Conn) {
	conn.SetReadDeadline(time.Now().Add(firstByteTimeout))
	reader := bufio.NewReaderSize(conn, 16)
	first, err := reader.Peek(1)
	if err != nil {
		conn.Close()
		return
	}
	conn.SetReadDeadline(time.Time{})
	var out net.Conn = &peeked{conn, reader}
	if first[0] == tlsHandshake {
		out = tls.Server(out, l.config)
	}
	select {
	case l.ready <- out:
	case <-l.closed:
		conn.Close()
	}
}

func (l *listener) stop(err error) {
	l.once.Do(func() {
		l.failure = err
		close(l.closed)
	})
}

func (l *listener) Accept() (net.Conn, error) {
	select {
	case conn := <-l.ready:
		return conn, nil
	case <-l.closed:
		return nil, l.failure
	}
}

func (l *listener) Close() error {
	l.stop(net.ErrClosed)
	return l.Listener.Close()
}

// peeked rilegge il byte già guardato.
type peeked struct {
	net.Conn
	reader *bufio.Reader
}

func (p *peeked) Read(b []byte) (int, error) { return p.reader.Read(b) }

// RequireTLS manda su HTTPS chi arriva in chiaro da un'altra macchina. Da questa
// passano i reverse proxy, che cifrano loro. I webhook di Git restano validi
// anche in HTTP: chi li manda rifiuta un certificato che non riconosce.
func RequireTLS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		if r.TLS != nil || net.ParseIP(host).IsLoopback() || strings.HasPrefix(r.URL.Path, "/api/git/webhook/") {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != http.MethodGet && r.Method != http.MethodHead || r.Host == "" {
			// i dati sono già passati in chiaro: ripeterli non servirebbe
			http.Error(w, "usa https://", http.StatusForbidden)
			return
		}
		http.Redirect(w, r, "https://"+r.Host+r.URL.RequestURI(), http.StatusTemporaryRedirect)
	})
}
