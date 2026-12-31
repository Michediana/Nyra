package sites

import (
	"archive/tar"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"nyra/agent/internal/stack"
	"nyra/agent/internal/system"
)

// Copia e ripristino dei file di un sito, per il modulo dei backup. L'agent è
// root e il sito può cambiare i propri file mentre li si copia: tutto passa da
// os.Root, che non esce mai dalla cartella, e i collegamenti si salvano come
// tali senza leggere dove portano.

const restoring = ".nyra-restore-"

func Exists(domain string) bool { return readRecord(domain) != nil }

// Archive scrive in out un archivio tar con i file del sito.
func Archive(domain string, out io.Writer) error {
	r := readRecord(domain)
	if r == nil {
		return errNotFound
	}
	root, err := os.OpenRoot(r.Root)
	if err != nil {
		return err
	}
	defer root.Close()
	archive := tar.NewWriter(out)
	if err := archiveFolder(archive, root, "."); err != nil {
		return err
	}
	return archive.Close()
}

// archiveFolder non usa fs.WalkDir, che rifiuta i nomi non scritti in UTF-8. Ciò
// che sparisce durante la copia si salta.
func archiveFolder(archive *tar.Writer, root *os.Root, folder string) error {
	directory, err := root.OpenFile(filepath.FromSlash(folder), openNoWait, 0)
	if err != nil {
		return ignoreMissing(err)
	}
	names, err := directory.Readdirnames(-1)
	if err := errors.Join(err, directory.Close()); err != nil {
		return ignoreMissing(err)
	}
	slices.Sort(names)
	for _, name := range names {
		name = path.Join(folder, name)
		info, err := root.Lstat(filepath.FromSlash(name))
		if err != nil {
			if err := ignoreMissing(err); err != nil {
				return err
			}
			continue
		}
		switch {
		case info.IsDir():
			if err := writeEntry(archive, info, name+"/", ""); err != nil {
				return err
			}
			if err := archiveFolder(archive, root, name); err != nil {
				return err
			}
		case info.Mode().IsRegular():
			if err := archiveFile(archive, root, name); err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
		case info.Mode()&fs.ModeSymlink != 0:
			target, err := root.Readlink(filepath.FromSlash(name))
			if err != nil {
				if err := ignoreMissing(err); err != nil {
					return err
				}
				continue
			}
			if err := writeEntry(archive, info, name, target); err != nil {
				return err
			}
		} // socket, pipe e dispositivi non sono dati del sito
	}
	return nil
}

func ignoreMissing(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

func writeEntry(archive *tar.Writer, info fs.FileInfo, name, target string) error {
	header, err := tar.FileInfoHeader(info, target)
	if err != nil {
		return err
	}
	header.Name, header.Uname, header.Gname = name, "", ""
	return archive.WriteHeader(header)
}

func archiveFile(archive *tar.Writer, root *os.Root, name string) error {
	// senza aspettare: al posto del file potrebbe esserci adesso una pipe
	file, err := root.OpenFile(filepath.FromSlash(name), openNoWait, 0)
	if err != nil {
		return ignoreMissing(err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return err
	}
	if err := writeEntry(archive, info, name, ""); err != nil {
		return err
	}
	// la dimensione è già scritta: se intanto il file cresce il resto si ignora, se
	// si accorcia si completa con degli zeri
	written, err := io.CopyN(archive, file, info.Size())
	if errors.Is(err, io.EOF) {
		_, err = io.CopyN(archive, zeros{}, info.Size()-written)
	}
	return err
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

// RestoreFiles sostituisce i file del sito con quelli dell'archivio. Li prepara
// in una cartella in cui il sito non entra e poi la scambia con la sua: se
// qualcosa va storto prima, il sito resta com'era.
func RestoreFiles(domain string, in io.Reader, logLine func(string)) error {
	return restoreFiles(domain, in, logLine, nil)
}

// restoreFiles: prepare può cambiare i file estratti prima che vadano online.
func restoreFiles(domain string, in io.Reader, logLine func(string), prepare func(fresh *os.Root) error) error {
	r := readRecord(domain)
	if r == nil {
		return errNotFound
	}
	folder := filepath.Dir(r.Root)
	www, err := os.OpenRoot(folder)
	if err != nil {
		return err
	}
	defer www.Close()
	current, err := www.Lstat(filepath.Base(r.Root))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if current != nil && !current.IsDir() {
		return errors.New("la cartella del sito è un collegamento messo a mano: ripristina i file da lì, scaricando il backup")
	}
	owner := entryOwner{fixed: r.User != ""}
	if owner.fixed {
		if owner.uid, owner.gid, err = ids(r.User); err != nil {
			return err
		}
	}
	name := restoring + rand.Text()
	if err := www.Mkdir(name, 0o700); err != nil {
		return err
	}
	defer os.RemoveAll(filepath.Join(folder, name)) // dopo lo scambio non c'è più
	fresh, err := www.OpenRoot(name)
	if err != nil {
		return err
	}
	count, err := extractArchive(fresh, in, owner)
	if err == nil && prepare != nil {
		err = prepare(fresh)
	}
	if err := errors.Join(err, fresh.Close()); err != nil {
		return err
	}
	if owner.fixed {
		err = r.claimFolder(www, name, owner.uid)
	} else {
		err = likeCurrent(www, name, current)
	}
	if err != nil {
		return err
	}
	logLine(fmt.Sprintf("estratti %d file e cartelle", count))
	return swapRoot(domain, filepath.Join(folder, name), logLine)
}

// likeCurrent: con l'nginx di sistema la cartella è di chi l'ha preparata.
func likeCurrent(www *os.Root, name string, current fs.FileInfo) error {
	if current == nil {
		return www.Chmod(name, 0o755)
	}
	if uid, gid, ok := system.Owner(current); ok && os.Geteuid() == 0 {
		if err := www.Lchown(name, uid, gid); err != nil {
			return err
		}
	}
	return www.Chmod(name, current.Mode().Perm())
}

// entryOwner è chi possiederà i file: l'utente del sito oppure, se il sito non ne
// ha uno, chi li possedeva al momento della copia.
type entryOwner struct {
	fixed    bool
	uid, gid int
}

func (o entryOwner) set(root *os.Root, name string, header *tar.Header) error {
	if os.Geteuid() != 0 { // solo root può; su Windows non ha senso
		return nil
	}
	if o.fixed {
		return root.Lchown(name, o.uid, o.gid)
	}
	return root.Lchown(name, header.Uid, header.Gid)
}

func extractArchive(root *os.Root, in io.Reader, owner entryOwner) (count int, err error) {
	type folder struct {
		name  string
		mode  fs.FileMode
		mtime time.Time
	}
	folders := []folder{}
	archive := tar.NewReader(in)
	for {
		header, err := archive.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return count, fmt.Errorf("il backup non è leggibile: %w", err)
		}
		name := filepath.FromSlash(strings.TrimSuffix(header.Name, "/"))
		if !filepath.IsLocal(name) {
			return count, fmt.Errorf("il backup contiene un percorso non valido: %q", header.Name)
		}
		// solo i permessi normali: setuid e simili no
		mode := fs.FileMode(header.Mode) & fs.ModePerm
		switch header.Typeflag {
		case tar.TypeDir:
			if err := root.Mkdir(name, 0o700); err != nil {
				return count, err
			}
			// per ultimi: scriverci dentro cambierebbe la data, o potrebbe non riuscire
			folders = append(folders, folder{name, mode, header.ModTime})
		case tar.TypeReg:
			if err := extractFile(root, name, mode, header, archive); err != nil {
				return count, err
			}
		case tar.TypeSymlink:
			if err := root.Symlink(header.Linkname, name); err != nil {
				return count, err
			}
		default:
			continue
		}
		if err := owner.set(root, name, header); err != nil {
			return count, err
		}
		count++
	}
	for _, f := range slices.Backward(folders) {
		if err := errors.Join(root.Chmod(f.name, f.mode), root.Chtimes(f.name, f.mtime, f.mtime)); err != nil {
			return count, err
		}
	}
	return count, nil
}

func extractFile(root *os.Root, name string, mode fs.FileMode, header *tar.Header, content io.Reader) error {
	file, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(file, content)
	if err := errors.Join(err, file.Close()); err != nil {
		return err
	}
	return errors.Join(root.Chmod(name, mode), root.Chtimes(name, header.ModTime, header.ModTime))
}

// swapRoot mette fresh al posto della cartella del sito e riavvia ciò che tiene
// aperta quella vecchia.
func swapRoot(domain, fresh string, logLine func(string)) error {
	restarting, err := replaceRoot(domain, fresh, logLine)
	if restarting {
		restarts.report(domain, logLine)
	}
	return err
}

func replaceRoot(domain, fresh string, logLine func(string)) (restarting bool, err error) {
	mu.Lock()
	defer mu.Unlock()
	r := readRecord(domain)
	if r == nil {
		return false, errors.New("il sito è stato eliminato durante il ripristino")
	}
	old := filepath.Join(filepath.Dir(r.Root), discarded+rand.Text())
	err = os.Rename(r.Root, old)
	existed := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	if err := os.Rename(fresh, r.Root); err != nil {
		if existed {
			err = errors.Join(err, os.Rename(old, r.Root))
		}
		return false, err
	}
	logLine("i file del sito sono stati sostituiti")
	// da qui i file sono a posto: ciò che non va è solo da segnalare
	if err := r.checkPublicDir(); err != nil {
		logLine("attenzione: " + err.Error())
	}
	if len(r.SSHKeys) > 0 { // la gabbia mostra ancora la cartella vecchia
		if err := errors.Join(r.closeSessions(), systemctl("restart", r.jailService())); err != nil {
			logLine("attenzione, accesso SSH: " + err.Error())
		} else {
			logLine("le sessioni SSH aperte sono state chiuse")
		}
	}
	if err := r.reconnectSFTP(); err != nil {
		logLine("attenzione, account SFTP: " + err.Error())
	}
	if r.runsApp() && !stack.Simulated() {
		logLine("riavvio l'app")
		restarts.request(domain)
		restarting = true
	}
	go func() {
		if err := os.RemoveAll(old); err != nil {
			log.Printf("cannot delete %s: %v", old, err)
		}
	}()
	return restarting, nil
}

// cleanRestores elimina ciò che resta di un ripristino interrotto da un riavvio.
func cleanRestores() {
	leftovers, _ := filepath.Glob(filepath.Join(system.WWWRoot(), restoring+"*"))
	for _, name := range leftovers {
		if err := os.RemoveAll(name); err != nil {
			log.Printf("cannot delete %s: %v", name, err)
		}
	}
}
