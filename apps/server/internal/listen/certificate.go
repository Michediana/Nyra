package listen

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	certificateLife = 825 * 24 * time.Hour // il massimo che i dispositivi Apple accettano
	renewBefore     = 30 * 24 * time.Hour
)

// Certificates è il certificato del pannello. Lo crea Nyra, quindi il browser
// avvisa al primo accesso: l'impronta permette di riconoscerlo. Chi arriva dal
// dominio del pannello, se c'è, riceve invece il suo.
type Certificates struct {
	file    string
	mu      sync.Mutex
	current *tls.Certificate

	domainFile string
	domain     *tls.Certificate
	domainTime time.Time
}

// UseDomain indica dove sta il certificato del dominio, che può comparire,
// cambiare e sparire mentre il server è acceso.
func (c *Certificates) UseDomain(file string) { c.domainFile = file }

func (c *Certificates) forDomain(name string) *tls.Certificate {
	if c.domainFile == "" || name == "" {
		return nil
	}
	info, err := os.Stat(c.domainFile)
	if err != nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.domain == nil || !info.ModTime().Equal(c.domainTime) {
		loaded, err := tls.LoadX509KeyPair(c.domainFile, c.domainFile)
		if err != nil {
			log.Printf("certificato del dominio: %v", err)
			return nil
		}
		c.domain, c.domainTime = &loaded, info.ModTime()
	}
	if c.domain.Leaf.VerifyHostname(name) != nil {
		return nil
	}
	return c.domain
}

// choose risponde a una connessione.
func (c *Certificates) choose(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
	if found := c.forDomain(hello.ServerName); found != nil {
		return found, nil
	}
	return c.get()
}

// OpenCertificates legge il certificato da file (chiave compresa) o lo crea.
func OpenCertificates(file string) (*Certificates, error) {
	c := &Certificates{file: file}
	_, err := c.get()
	return c, err
}

// Fingerprint è l'impronta SHA-256, scritta come la mostrano i browser.
func (c *Certificates) Fingerprint() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return strings.ReplaceAll(fmt.Sprintf("% X", sha256.Sum256(c.current.Certificate[0])), " ", ":")
}

func (c *Certificates) get() (*tls.Certificate, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.current != nil && !expiring(c.current) {
		return c.current, nil
	}
	if c.current == nil {
		content, err := os.ReadFile(c.file)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		if loaded, err := tls.X509KeyPair(content, content); err == nil && !expiring(&loaded) {
			c.current = &loaded
			return c.current, nil
		}
	}
	created, err := create(c.file)
	if err != nil {
		if c.current != nil { // meglio uno vicino alla scadenza che nessuno
			log.Printf("rinnovo del certificato del pannello: %v", err)
			return c.current, nil
		}
		return nil, err
	}
	c.current = created
	return created, nil
}

func expiring(certificate *tls.Certificate) bool {
	return certificate.Leaf == nil || time.Until(certificate.Leaf.NotAfter) < renewBefore
}

func create(file string) (*tls.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return nil, err
	}
	template := &x509.Certificate{
		SerialNumber: serial, Subject: pkix.Name{CommonName: "Nyra"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(certificateLife),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true, DNSNames: []string{"localhost"},
	}
	if name, err := os.Hostname(); err == nil && name != "" && name != "localhost" {
		template.DNSNames = append(template.DNSNames, name)
	}
	addresses, _ := net.InterfaceAddrs()
	for _, address := range addresses {
		if network, ok := address.(*net.IPNet); ok && !network.IP.IsLinkLocalUnicast() {
			template.IPAddresses = append(template.IPAddresses, network.IP)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	private, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	content := append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: private})...)
	temporary, err := os.CreateTemp(filepath.Dir(file), ".panel-*") // nasce leggibile solo da Nyra
	if err != nil {
		return nil, err
	}
	defer os.Remove(temporary.Name())
	_, err = temporary.Write(content)
	if err := errors.Join(err, temporary.Close()); err != nil {
		return nil, err
	}
	if err := os.Rename(temporary.Name(), file); err != nil {
		return nil, err
	}
	out, err := tls.X509KeyPair(content, content)
	return &out, err
}
