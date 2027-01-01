// Package domain ottiene da Let's Encrypt il certificato del dominio del
// pannello, che è facoltativo. Le risposte di verifica le pubblica l'agent.
package domain

import (
	"cmp"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/acme"

	"nyra/server/internal/agentclient"
	"nyra/server/internal/store"
)

const (
	// CertificateFile contiene certificato e chiave, accanto al database.
	CertificateFile = "domain.pem"
	accountFile     = "acme-account.pem"

	checkEvery = 12 * time.Hour // Let's Encrypt limita i tentativi falliti
)

// l'ultima etichetta con una lettera esclude gli indirizzi IP
var pattern = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z0-9-]*[a-z][a-z0-9-]*$`)

// Panel gestisce il dominio di un pannello.
type Panel struct {
	Store *store.Store
	Dir   string
	// Publish e Clear di norma sono dell'agent
	Publish func(ctx context.Context, domain, token, response string) error
	Clear   func(ctx context.Context) error

	mu sync.Mutex
}

type Status struct {
	Domain    string  `json:"domain"` // vuoto se non c'è
	ExpiresAt *int64  `json:"expiresAt"`
	Error     *string `json:"error"` // dell'ultimo rinnovo
}

func New(st *store.Store, dir string) *Panel {
	identity := agentclient.Identity{UserID: "server", Username: "server", Role: "admin"}
	send := func(ctx context.Context, operation string, payload map[string]any) error {
		_, err := agentclient.Send(ctx, identity, operation, payload)
		if refused := (*agentclient.OperationError)(nil); err != nil && !errors.As(err, &refused) {
			return fmt.Errorf("il system agent non risponde: %w", err)
		}
		return err
	}
	return &Panel{Store: st, Dir: dir,
		Publish: func(ctx context.Context, domain, token, response string) error {
			return send(ctx, "panel.challenge.publish", map[string]any{"domain": domain, "token": token, "response": response})
		},
		Clear: func(ctx context.Context) error {
			return send(ctx, "panel.challenge.clear", map[string]any{})
		}}
}

func (p *Panel) Status(ctx context.Context) (Status, error) {
	name, failure, err := p.Store.PanelDomain(ctx)
	out := Status{Domain: name}
	if err != nil || name == "" {
		return out, err
	}
	if failure != "" {
		out.Error = &failure
	}
	if leaf, err := p.certificate(); err == nil {
		expires := leaf.NotAfter.Unix()
		out.ExpiresAt = &expires
	}
	return out, nil
}

// ErrBusy: una verifica alla volta.
var ErrBusy = errors.New("una verifica del dominio è già in corso: attendi che finisca")

// Set ottiene il certificato e solo se riesce cambia il dominio.
func (p *Panel) Set(ctx context.Context, name string) error {
	name = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(name)), ".")
	if len(name) > 253 || !pattern.MatchString(name) {
		return errors.New("dominio non valido: scrivi solo il nome, per esempio pannello.example.com")
	}
	if !p.mu.TryLock() {
		return ErrBusy
	}
	defer p.mu.Unlock()
	if err := p.obtain(ctx, name); err != nil {
		return err
	}
	return p.Store.SetPanelDomain(ctx, name, "")
}

func (p *Panel) Remove(ctx context.Context) error {
	if !p.mu.TryLock() {
		return ErrBusy
	}
	defer p.mu.Unlock()
	if err := p.Store.SetPanelDomain(ctx, "", ""); err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(p.Dir, CertificateFile)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// Watch rinnova il certificato quando serve.
func (p *Panel) Watch(ctx context.Context) {
	wait := time.Minute // all'avvio l'agent e nginx possono non essere pronti
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = checkEvery
		if err := p.renew(ctx, time.Now()); err != nil {
			log.Printf("rinnovo del certificato del dominio: %v", err)
		}
	}
}

func (p *Panel) renew(ctx context.Context, now time.Time) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	name, _, err := p.Store.PanelDomain(ctx)
	if err != nil || name == "" {
		return err
	}
	if leaf, err := p.certificate(); err == nil && leaf.VerifyHostname(name) == nil &&
		leaf.NotAfter.Sub(now) > leaf.NotAfter.Sub(leaf.NotBefore)/3 {
		return nil
	}
	failure := ""
	err = p.obtain(ctx, name)
	if err != nil {
		failure = err.Error()
	}
	return errors.Join(err, p.Store.SetPanelDomain(ctx, name, failure))
}

func (p *Panel) certificate() (*x509.Certificate, error) {
	file := filepath.Join(p.Dir, CertificateFile)
	pair, err := tls.LoadX509KeyPair(file, file)
	if err != nil {
		return nil, err
	}
	return pair.Leaf, nil
}

// ------------------------------------------------------------------ ACME

func (p *Panel) obtain(ctx context.Context, name string) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if _, err := net.DefaultResolver.LookupHost(ctx, name); err != nil {
		return fmt.Errorf("%s non porta a nessun indirizzo: crea un record DNS di tipo A verso questo server e riprova tra qualche minuto", name)
	}
	account, err := p.accountKey()
	if err != nil {
		return err
	}
	client := &acme.Client{Key: account, DirectoryURL: cmp.Or(os.Getenv("NYRA_ACME_URL"), acme.LetsEncryptURL), UserAgent: "nyra"}
	if _, err := client.Register(ctx, &acme.Account{}, acme.AcceptTOS); err != nil && !errors.Is(err, acme.ErrAccountAlreadyExists) {
		return explain(err)
	}
	order, err := client.AuthorizeOrder(ctx, acme.DomainIDs(name))
	if err != nil {
		return explain(err)
	}
	for _, url := range order.AuthzURLs {
		if err := p.authorize(ctx, client, name, url); err != nil {
			return explain(err)
		}
	}
	if order, err = client.WaitOrder(ctx, order.URI); err != nil {
		return explain(err)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	csr, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{DNSNames: []string{name}}, key)
	if err != nil {
		return err
	}
	chain, _, err := client.CreateCertFromOrder(ctx, order, csr, true)
	if err != nil {
		return explain(err)
	}
	var content []byte
	for _, der := range chain {
		content = append(content, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})...)
	}
	private, err := encodeKey(key)
	if err != nil {
		return err
	}
	content = append(content, private...)
	if _, err := tls.X509KeyPair(content, content); err != nil {
		return err
	}
	return p.write(CertificateFile, content)
}

func (p *Panel) authorize(ctx context.Context, client *acme.Client, name, url string) (err error) {
	authorization, err := client.GetAuthorization(ctx, url)
	if err != nil {
		return err
	}
	if authorization.Status == acme.StatusValid {
		return nil
	}
	for _, challenge := range authorization.Challenges {
		if challenge.Type != "http-01" {
			continue
		}
		response, err := client.HTTP01ChallengeResponse(challenge.Token)
		if err != nil {
			return err
		}
		if err := p.Publish(ctx, name, challenge.Token, response); err != nil {
			return err
		}
		defer func() {
			// anche se il tempo è scaduto
			if clearErr := p.Clear(context.WithoutCancel(ctx)); clearErr != nil {
				log.Printf("verifica del dominio: %v", clearErr)
			}
		}()
		if _, err := client.Accept(ctx, challenge); err != nil {
			return err
		}
		_, err = client.WaitAuthorization(ctx, url)
		return err
	}
	return errors.New("Let's Encrypt non propone la verifica via HTTP")
}

// explain toglie il gergo: conta cosa Let's Encrypt non è riuscito a fare.
func explain(err error) error {
	detail := ""
	if failed := (*acme.AuthorizationError)(nil); errors.As(err, &failed) {
		for _, one := range failed.Errors {
			if problem := (*acme.Error)(nil); errors.As(one, &problem) {
				detail = problem.Detail
			}
		}
		return fmt.Errorf("Let's Encrypt non riesce a raggiungere questo server dal dominio. Controlla che il record DNS "+
			"porti qui e che la porta 80 sia aperta anche nel firewall del provider. Risposta: %s", cmp.Or(detail, err.Error()))
	}
	if problem := (*acme.Error)(nil); errors.As(err, &problem) {
		return fmt.Errorf("Let's Encrypt ha rifiutato la richiesta: %s", cmp.Or(problem.Detail, err.Error()))
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return errors.New("Let's Encrypt non ha risposto in tempo: riprova tra qualche minuto")
	}
	return err
}

func (p *Panel) accountKey() (crypto.Signer, error) {
	content, err := os.ReadFile(filepath.Join(p.Dir, accountFile))
	if err == nil {
		if block, _ := pem.Decode(content); block != nil {
			if key, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
				if signer, ok := key.(crypto.Signer); ok {
					return signer, nil
				}
			}
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	if content, err = encodeKey(key); err != nil {
		return nil, err
	}
	return key, p.write(accountFile, content)
}

func encodeKey(key *ecdsa.PrivateKey) ([]byte, error) {
	content, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: content}), nil
}

// write non lascia file a metà né leggibili da altri.
func (p *Panel) write(name string, content []byte) error {
	temporary, err := os.CreateTemp(p.Dir, ".domain-*")
	if err != nil {
		return err
	}
	defer os.Remove(temporary.Name())
	_, err = temporary.Write(content)
	if err := errors.Join(err, temporary.Close()); err != nil {
		return err
	}
	return os.Rename(temporary.Name(), filepath.Join(p.Dir, name))
}
