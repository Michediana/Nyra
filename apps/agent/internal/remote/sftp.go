package remote

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// partial è il suffisso di un file non ancora completo.
const partial = ".partial"

type sftpStore struct {
	conn   *ssh.Client
	client *sftp.Client
	folder string
	made   map[string]bool
	stop   func() bool
}

// HostKeyError: il server si presenta con una chiave diversa da quella attesa, o
// non ce n'è ancora una. La password non è stata inviata.
type HostKeyError struct{ Expected, Received string }

func (e *HostKeyError) Error() string {
	if e.Expected == "" {
		return "la chiave del server SFTP non è ancora stata confermata: " + e.Received
	}
	return "la chiave del server SFTP è cambiata: se non te lo aspettavi, qualcuno potrebbe essersi messo in mezzo. Ora è " + e.Received
}

func openSFTP(ctx context.Context, target Target) (*sftpStore, error) {
	config := &ssh.ClientConfig{User: target.Username, Timeout: 15 * time.Second}
	if target.Password != "" {
		config.Auth = []ssh.AuthMethod{ssh.Password(target.Password),
			// alcuni server la chiedono come se fosse un dialogo
			ssh.KeyboardInteractive(func(_, _ string, questions []string, _ []bool) ([]string, error) {
				answers := make([]string, len(questions))
				for i := range answers {
					answers[i] = target.Password
				}
				return answers, nil
			})}
	} else {
		signer, err := ssh.ParsePrivateKey(target.PrivateKey)
		if err != nil {
			return nil, fmt.Errorf("chiave SSH di Nyra: %w", err)
		}
		config.Auth = []ssh.AuthMethod{ssh.PublicKeys(signer)}
	}
	// un server ha più chiavi: si chiede quella del tipo già confermato, o quella
	// di cui più spesso i fornitori pubblicano l'impronta
	config.HostKeyAlgorithms = []string{ssh.KeyAlgoED25519, ssh.KeyAlgoECDSA256, ssh.KeyAlgoECDSA384, ssh.KeyAlgoECDSA521,
		ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256}
	if algorithm, _, ok := strings.Cut(target.HostKey, " "); ok {
		config.HostKeyAlgorithms = []string{algorithm}
		if algorithm == ssh.KeyAlgoRSA {
			config.HostKeyAlgorithms = []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256}
		}
	}
	var unknown *HostKeyError
	config.HostKeyCallback = func(_ string, _ net.Addr, key ssh.PublicKey) error {
		if received := key.Type() + " " + ssh.FingerprintSHA256(key); received != target.HostKey {
			unknown = &HostKeyError{target.HostKey, received}
			return unknown
		}
		return nil
	}
	address := net.JoinHostPort(target.Host, strconv.Itoa(target.Port))
	raw, err := dial(ctx, "tcp", address)
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { raw.Close() })
	fail := func(err error) (*sftpStore, error) {
		stop()
		raw.Close()
		return nil, err
	}
	conn, channels, requests, err := ssh.NewClientConn(raw, address, config)
	switch {
	case unknown != nil:
		return fail(unknown)
	case err != nil && strings.Contains(err.Error(), "unable to authenticate"):
		return fail(errors.New("il server SFTP ha rifiutato l'accesso: controlla utente e password, o che la chiave pubblica sia autorizzata"))
	case err != nil && strings.Contains(err.Error(), "no common algorithm for host key"):
		return fail(errors.New("il server SFTP non ha più la chiave confermata: salva di nuovo la destinazione per controllare quella nuova"))
	case err != nil:
		return fail(err)
	}
	session := ssh.NewClient(conn, channels, requests)
	// le scritture in parallelo possono lasciare buchi se si interrompono: il
	// file ha il suo nome solo quando è completo
	client, err := sftp.NewClient(session, sftp.UseConcurrentWrites(true))
	if err != nil {
		return fail(fmt.Errorf("il server non accetta SFTP: %w", err))
	}
	return &sftpStore{session, client, target.Folder, map[string]bool{}, stop}, nil
}

func (s *sftpStore) Close() {
	s.stop()
	s.conn.Close() // prima: client.Close aspetta che sia il server a chiudere
	s.client.Close()
}

// walk visita i file della cartella, che può non esserci ancora. Non segue i
// collegamenti simbolici.
func (s *sftpStore) walk(visit func(name string, info fs.FileInfo) error) error {
	var enter func(folder string) error
	enter = func(folder string) error {
		entries, err := s.client.ReadDir(path.Join(s.folder, folder))
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		for _, entry := range entries {
			name := path.Join(folder, entry.Name())
			if entry.IsDir() && strings.Count(name, "/") < 4 {
				err = enter(name)
			} else if entry.Mode().IsRegular() {
				err = visit(name, entry)
			}
			if err != nil {
				return err
			}
		}
		return nil
	}
	return enter("")
}

func (s *sftpStore) List() (map[string]int64, error) {
	out := map[string]int64{}
	return out, s.walk(func(name string, info fs.FileInfo) error {
		if !strings.HasSuffix(name, partial) {
			out[name] = info.Size()
		}
		return nil
	})
}

func (s *sftpStore) Clean() error {
	return s.walk(func(name string, _ fs.FileInfo) error {
		if strings.HasSuffix(name, ".gz"+partial) {
			return s.Remove(name)
		}
		return nil
	})
}

func (s *sftpStore) Put(name string, content io.ReaderAt, size int64) (err error) {
	final := path.Join(s.folder, name)
	if folder := path.Dir(final); !s.made[folder] {
		if err := s.client.MkdirAll(folder); err != nil {
			return fmt.Errorf("creazione di %s: %w", folder, err)
		}
		s.made[folder] = true
	}
	temporary := final + partial
	file, err := s.client.Create(temporary)
	if err != nil {
		return fmt.Errorf("scrittura di %s: %w", temporary, err)
	}
	defer func() {
		if err != nil {
			s.client.Remove(temporary)
		}
	}()
	s.client.Chmod(temporary, 0o600) // alcuni server non lo permettono
	_, err = file.ReadFrom(io.NewSectionReader(content, 0, size))
	if err = errors.Join(err, file.Close()); err != nil {
		return err
	}
	info, err := s.client.Stat(temporary)
	if err != nil {
		return err
	}
	if info.Size() != size {
		return fmt.Errorf("il server ha ricevuto %d byte invece di %d: ha ancora spazio?", info.Size(), size)
	}
	if s.client.PosixRename(temporary, final) == nil {
		return nil
	}
	// senza quell'estensione non si sostituisce un file esistente
	s.client.Remove(final)
	return s.client.Rename(temporary, final)
}

func (s *sftpStore) Get(name string, out io.Writer) error {
	file, err := s.client.Open(path.Join(s.folder, name))
	if err != nil {
		return err
	}
	defer file.Close()
	_, err = file.WriteTo(out)
	return err
}

func (s *sftpStore) Remove(name string) error {
	if err := s.client.Remove(path.Join(s.folder, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// NewKey genera una chiave SSH nel formato di OpenSSH.
func NewKey() ([]byte, error) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	block, err := ssh.MarshalPrivateKey(key, "nyra-backup")
	if err != nil {
		return nil, err
	}
	return pem.EncodeToMemory(block), nil
}

// PublicKey è la riga da mettere in authorized_keys.
func PublicKey(private []byte) (string, error) {
	signer, err := ssh.ParsePrivateKey(private)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey()))) + " nyra-backup", nil
}
