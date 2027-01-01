package domain

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"math/big"
	"path/filepath"
	"testing"
	"time"

	"nyra/server/internal/store"
)

func panel(t *testing.T) *Panel {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "nyra.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return New(st, dir)
}

func TestInvalidDomains(t *testing.T) {
	p := panel(t)
	for _, name := range []string{"", "localhost", "10.0.0.1", "a_b.test", "https://a.test", "a.test/x", "-a.test", "a..test", "*.a.test"} {
		if err := p.Set(t.Context(), name); err == nil || pattern.MatchString(name) {
			t.Errorf("accettato %q", name)
		}
	}
	for _, name := range []string{"pannello.example.com", "a.it", "xn--caff-dma.test", "x.xn--p1ai"} {
		if !pattern.MatchString(name) {
			t.Errorf("rifiutato %q", name)
		}
	}
}

func save(t *testing.T, p *Panel, name string, from, to time.Time) {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	template := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{name}, NotBefore: from, NotAfter: to}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	private, _ := encodeKey(key)
	if err := p.write(CertificateFile, append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), private...)); err != nil {
		t.Fatal(err)
	}
}

func TestRenewOnlyWhenDue(t *testing.T) {
	p, now, day := panel(t), time.Now(), 24*time.Hour
	// un dominio che non si risolve: se prova a rinnovare fallisce subito, senza rete
	const name = "pannello.invalid"
	if err := p.renew(t.Context(), now); err != nil {
		t.Errorf("senza dominio non c'è niente da rinnovare: %v", err)
	}
	p.Store.SetPanelDomain(t.Context(), name, "")
	save(t, p, name, now.Add(-30*day), now.Add(60*day))
	if err := p.renew(t.Context(), now); err != nil {
		t.Errorf("rinnovato troppo presto: %v", err)
	}
	if err := p.renew(t.Context(), now.Add(31*day)); err == nil {
		t.Error("a meno di un terzo della durata va rinnovato")
	}
	status, err := p.Status(t.Context())
	if err != nil || status.Domain != name || status.Error == nil || status.ExpiresAt == nil {
		t.Errorf("dopo un rinnovo fallito restano dominio, certificato ed errore: %+v %v", status, err)
	}
	if err := p.Remove(t.Context()); err != nil {
		t.Fatal(err)
	}
	if status, _ := p.Status(t.Context()); status != (Status{}) {
		t.Errorf("dominio non tolto: %+v", status)
	}
	if err := p.Remove(t.Context()); err != nil {
		t.Errorf("toglierlo due volte: %v", err)
	}
}

func TestExplain(t *testing.T) {
	if got := explain(context.DeadlineExceeded); errors.Is(got, context.DeadlineExceeded) {
		t.Errorf("messaggio poco chiaro: %v", got)
	}
}
