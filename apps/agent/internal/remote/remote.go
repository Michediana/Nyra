// Package remote copia file in una destinazione fuori dal server: S3, e ciò che
// parla lo stesso protocollo, o SFTP.
package remote

import (
	"context"
	"io"
	"net"
	"time"
)

// Target indica dove copiare e come entrare. Folder vale per entrambi i tipi.
type Target struct {
	Kind   string `json:"kind"` // "s3" o "sftp"
	Folder string `json:"folder"`

	Endpoint  string `json:"endpoint,omitempty"`
	Region    string `json:"region,omitempty"`
	Bucket    string `json:"bucket,omitempty"`
	AccessKey string `json:"accessKey,omitempty"`
	SecretKey string `json:"secretKey,omitempty"`

	Host     string `json:"host,omitempty"`
	Port     int    `json:"port,omitempty"`
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"` // vuota: si usa la chiave
	HostKey  string `json:"hostKey,omitempty"`  // "ssh-ed25519 SHA256:…"
	// PrivateKey è in un file a parte, che resta anche cambiando destinazione
	PrivateKey []byte `json:"-"`
}

// Store è una destinazione aperta. I nomi sono percorsi con "/" dentro Folder.
type Store interface {
	// List restituisce le dimensioni dei file presenti.
	List() (map[string]int64, error)
	// Put crea il file: finché non è completo non compare in List.
	Put(name string, content io.ReaderAt, size int64) error
	Get(name string, out io.Writer) error
	// Remove riesce anche se il file non c'è.
	Remove(name string) error
	// Clean elimina i resti di copie interrotte.
	Clean() error
	Close()
}

// Open: con SFTP si collega subito, con S3 alla prima richiesta. Alla fine di
// ctx il collegamento si chiude.
func Open(ctx context.Context, target Target) (Store, error) {
	if target.Kind == "s3" {
		return openS3(ctx, target), nil
	}
	return openSFTP(ctx, target)
}

// idle: dopo tanto silenzio il collegamento si considera caduto. Un limite sul
// totale fermerebbe le copie grandi.
const idle = 2 * time.Minute

type idleConn struct{ net.Conn }

func (c idleConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.extend()
	return n, err
}

func (c idleConn) Write(p []byte) (int, error) {
	c.extend()
	return c.Conn.Write(p)
}

func (c idleConn) extend() { c.Conn.SetDeadline(time.Now().Add(idle)) }

func dial(ctx context.Context, network, address string) (net.Conn, error) {
	conn, err := (&net.Dialer{Timeout: 15 * time.Second}).DialContext(ctx, network, address)
	if err != nil {
		return nil, err
	}
	out := idleConn{conn}
	out.extend()
	return out, nil
}
