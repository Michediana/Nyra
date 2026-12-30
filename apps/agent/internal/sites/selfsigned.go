package sites

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"nyra/agent/internal/protocol"
	"nyra/agent/internal/system"
)

const (
	// oltre 825 giorni i dispositivi Apple lo rifiutano anche se la CA è attendibile
	selfSignedDays  = 825
	selfSignedRenew = 30 * 24 * time.Hour
	// la CA va reinstallata su ogni dispositivo quando cambia: deve durare
	authorityDays = 20 * 365
)

// newCertificate completa il modello e lo firma con parent, o da sé se è nil.
// Restituisce certificato e chiave in PEM.
func newCertificate(template *x509.Certificate, days int, parent *tls.Certificate) (certificate, key []byte, err error) {
	private, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	if template.SerialNumber, err = rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120)); err != nil {
		return nil, nil, err
	}
	template.NotBefore = time.Now().Add(-time.Hour) // gli orologi dei client possono essere un po' indietro
	template.NotAfter = template.NotBefore.AddDate(0, 0, days)
	template.BasicConstraintsValid = true
	issuer, signer := template, any(private)
	if parent != nil {
		issuer, signer = parent.Leaf, parent.PrivateKey
	}
	content, err := x509.CreateCertificate(rand.Reader, template, issuer, &private.PublicKey, signer)
	if err != nil {
		return nil, nil, err
	}
	secret, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		return nil, nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: content}),
		pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: secret}), nil
}

// serverCertificate è il modello di un certificato per un server TLS.
func serverCertificate(name string, domains []string) *x509.Certificate {
	return &x509.Certificate{Subject: pkix.Name{CommonName: name[:min(64, len(name))]}, DNSNames: domains,
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
}

func authorityFile() string { return filepath.Join(system.Home(), "panel", "ca.pem") }

// authority è la CA di questo server, creata la prima volta che serve. Firma i
// certificati autofirmati dei siti: chi la installa si fida di tutti, anche dopo
// i rinnovi. Un file illeggibile è un errore e non viene rifatto: i dispositivi
// smetterebbero di fidarsi senza che nessuno lo sappia. Va chiamata con mu preso.
func authority(now time.Time) (*tls.Certificate, error) {
	content, err := os.ReadFile(authorityFile())
	if err == nil {
		pair, err := tls.X509KeyPair(content, content)
		if err != nil {
			return nil, fmt.Errorf("la CA di Nyra non è leggibile (%s): %w", authorityFile(), err)
		}
		// i certificati che firma non devono durare più di lei
		if pair.Leaf.NotAfter.Sub(now) > selfSignedDays*24*time.Hour+selfSignedRenew {
			return &pair, nil
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	host, _ := os.Hostname()
	name := strings.TrimSpace("Nyra CA " + host)
	certificate, key, err := newCertificate(&x509.Certificate{Subject: pkix.Name{CommonName: name[:min(64, len(name))]},
		IsCA: true, MaxPathLenZero: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign}, authorityDays, nil)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(authorityFile()), 0o755); err != nil {
		return nil, err
	}
	content = append(certificate, key...)
	if err := system.WriteAtomic(authorityFile(), content, 0o600); err != nil {
		return nil, err
	}
	pair, err := tls.X509KeyPair(content, content)
	return &pair, err
}

// Authority restituisce il certificato della CA, da installare sui dispositivi. La
// chiave non esce mai da qui.
func Authority(*protocol.Request) (any, error) {
	mu.Lock()
	defer mu.Unlock()
	ca, err := authority(time.Now())
	if err != nil {
		return nil, err
	}
	return struct {
		Certificate string `json:"certificate"`
	}{string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ca.Leaf.Raw}))}, nil
}

// ensureSelfSigned crea il certificato se manca, se non copre tutti i domini, se
// sta per scadere o se la CA è cambiata. Certificato e chiave stanno in un file
// solo, che si sostituisce in un colpo: non possono mai essere spaiati.
func (r *record) ensureSelfSigned(now time.Time) error {
	if r.SSL.Mode != "selfsigned" {
		return nil
	}
	ca, err := authority(now)
	if err != nil {
		return err
	}
	path := filepath.Join(siteDir(r.Domain), "selfsigned.pem")
	r.SSL.CertPath, r.SSL.KeyPath = &path, &path
	domains := append([]string{r.Domain}, r.Aliases...)
	if current, err := r.certificate(); err == nil && current.NotAfter.Sub(now) > selfSignedRenew &&
		current.CheckSignatureFrom(ca.Leaf) == nil &&
		!slices.ContainsFunc(domains, func(domain string) bool { return !slices.Contains(current.DNSNames, domain) }) {
		return nil
	}
	certificate, key, err := newCertificate(serverCertificate(r.Domain, domains), selfSignedDays, ca)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(siteDir(r.Domain), 0o755); err != nil {
		return err
	}
	return system.WriteAtomic(path, append(certificate, key...), 0o600)
}

func renewSelfSigned(now time.Time) {
	for _, r := range records() {
		if err := r.ensureSelfSigned(now); err != nil {
			log.Printf("renewing the self-signed certificate of %s: %v", r.Domain, err)
		}
	}
}
