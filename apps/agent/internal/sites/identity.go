package sites

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"

	"nyra/agent/internal/stack"
	"nyra/agent/internal/system"
)

// Con l'nginx di Nyra ogni sito ha un utente di sistema suo: il PHP del sito
// gira con quell'utente e non può leggere i file degli altri. La cartella del
// sito è 0750 con gruppo nyra-www, così solo i web server possono entrarci.

// siteUser è il nome dell'utente di un sito: riconoscibile, unico e nei 32
// caratteri ammessi. Dipende solo dal dominio, così un sito ricreato ritrova i
// suoi file; per lo stesso motivo l'utente non viene tolto con il sito.
func siteUser(domain string) string {
	readable := strings.ReplaceAll(domain, ".", "-")
	return "site-" + readable[:min(16, len(readable))] + "-" + siteHash(domain)
}

// siteHash distingue i nomi globali di un sito da quelli degli altri.
func siteHash(domain string) string {
	sum := sha256.Sum256([]byte(domain))
	return hex.EncodeToString(sum[:5])
}

func siteData(account string) string { return filepath.Join(system.SiteData(), account) }

// isolate prepara utente e cartelle del sito. La prima volta assegna al sito
// tutto ciò che c'è già nella document root.
func (r *record) isolate(f frontend) error {
	if !f.managed {
		return nil
	}
	first := r.User == ""
	r.User = siteUser(r.Domain)
	if err := errors.Join(stack.EnsureUser(stack.WebUser), stack.EnsureUser(r.User)); err != nil {
		return err
	}
	uid, gid, err := ids(r.User)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(system.SiteData(), 0o711); err != nil {
		return err
	}
	data, err := os.OpenRoot(system.SiteData())
	if err != nil {
		return err
	}
	defer data.Close()
	for _, dir := range []string{r.User, r.User + "/sessions", r.User + "/tmp"} {
		if err := data.Mkdir(dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
		if err := data.Lchown(dir, uid, gid); err != nil {
			return err
		}
	}
	if !first {
		return nil
	}
	return r.claim(uid, gid)
}

func (r *record) claim(uid, gid int) error {
	www, err := os.OpenRoot(filepath.Dir(r.Root))
	if err != nil {
		return err
	}
	defer www.Close()
	name := filepath.Base(r.Root)
	info, err := www.Lstat(name)
	if err != nil {
		return err
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		// messa da un admin: cambiare proprietario altrove sarebbe una sorpresa
		return nil
	}
	if err := system.ChownTree(www, name, uid, gid); err != nil {
		return err
	}
	return r.claimFolder(www, name, uid)
}

// claimFolder: nella cartella del sito entrano solo il suo utente e i web server.
func (r *record) claimFolder(www *os.Root, name string, uid int) error {
	_, web, err := ids(stack.WebUser)
	if err != nil {
		return err
	}
	return errors.Join(www.Lchown(name, uid, web), www.Chmod(name, 0o750))
}

func ids(name string) (uid, gid int, err error) {
	account, err := user.Lookup(name)
	if err != nil {
		return 0, 0, err
	}
	uid, uidErr := strconv.Atoi(account.Uid)
	gid, gidErr := strconv.Atoi(account.Gid)
	if err := errors.Join(uidErr, gidErr); err != nil {
		return 0, 0, fmt.Errorf("utente %s: %w", name, err)
	}
	return uid, gid, nil
}
