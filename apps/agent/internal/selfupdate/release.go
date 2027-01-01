package selfupdate

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	_ "embed"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// releasePub è la chiave con cui sono firmate le release, la stessa che c'è in
// release/install.sh. Quella privata non sta nella repository.
//
//go:embed release.pub
var releasePub []byte

const (
	sumsName    = "SHA256SUMS"
	maxSums     = 64 << 10
	maxPackage  = 200 << 20
	maxUnpacked = 1 << 30
)

// release è ciò che dice il file firmato: la versione sta nel nome del pacchetto,
// quindi chi non ha la chiave non può spacciarne una vecchia per nuova.
type release struct{ version, name, hash string }

var (
	versionPattern = regexp.MustCompile(`^(\d{1,6})\.(\d{1,6})\.(\d{1,6})$`)
	packageLine    = regexp.MustCompile(`^([0-9a-f]{64})  (nyra-(\d+\.\d+\.\d+)-linux-([a-z0-9]+)\.tar\.gz)$`)
)

// newer dice se a viene dopo b. Una versione di sviluppo non si confronta.
func newer(a, b string) bool {
	x, y := versionPattern.FindStringSubmatch(a), versionPattern.FindStringSubmatch(b)
	if x == nil || y == nil {
		return false
	}
	for i := 1; i < 4; i++ {
		m, _ := strconv.Atoi(x[i])
		n, _ := strconv.Atoi(y[i])
		if m != n {
			return m > n
		}
	}
	return false
}

func parsePublicKey(content []byte) (ed25519.PublicKey, error) {
	block, _ := pem.Decode(content)
	if block == nil {
		return nil, errors.New("chiave delle release non valida")
	}
	key, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	public, ok := key.(ed25519.PublicKey)
	if !ok {
		return nil, errors.New("chiave delle release non valida")
	}
	return public, nil
}

// verified controlla la firma dell'elenco e vi cerca il pacchetto per arch.
func verified(key ed25519.PublicKey, sums, signature []byte, arch string) (release, error) {
	if !ed25519.Verify(key, sums, signature) {
		return release{}, errors.New("la firma della release non è valida")
	}
	var out release
	for line := range strings.Lines(string(sums)) {
		match := packageLine.FindStringSubmatch(strings.TrimRight(line, "\r\n"))
		if match == nil || match[4] != arch {
			continue
		}
		if out.name != "" {
			return release{}, errors.New("la release contiene più pacchetti per la stessa architettura")
		}
		out = release{match[3], match[2], match[1]}
	}
	if out.name == "" || !versionPattern.MatchString(out.version) {
		return release{}, errors.New("la release non ha un pacchetto per " + arch)
	}
	return out, nil
}

// fetch scarica un file, che non può superare limit.
func fetch(url string, to io.Writer, limit int64, patience time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), patience)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotFound {
		return errNoRelease
	}
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: HTTP %d", url, response.StatusCode)
	}
	written, err := io.Copy(to, io.LimitReader(response.Body, limit+1))
	if err == nil && written > limit {
		err = fmt.Errorf("%s: file troppo grande", url)
	}
	return err
}

var errNoRelease = errors.New("non c'è ancora nessuna release pubblicata")

// unpack estrae un pacchetto già verificato. Sono ammessi solo file e cartelle.
func unpack(from io.Reader, to string) error {
	root, err := os.OpenRoot(to)
	if err != nil {
		return err
	}
	defer root.Close()
	compressed, err := gzip.NewReader(from)
	if err != nil {
		return err
	}
	left := int64(maxUnpacked)
	for archive := tar.NewReader(compressed); ; {
		header, err := archive.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		name := filepath.Clean(header.Name)
		switch header.Typeflag {
		case tar.TypeDir:
			if err := root.MkdirAll(name, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if left -= header.Size; left < 0 {
				return errors.New("pacchetto troppo grande")
			}
			if err := root.MkdirAll(filepath.Dir(name), 0o755); err != nil {
				return err
			}
			file, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o755)
			if err != nil {
				return err
			}
			_, err = io.Copy(file, archive)
			if err := errors.Join(err, file.Close()); err != nil {
				return err
			}
		default:
			return fmt.Errorf("elemento inatteso nel pacchetto: %s", header.Name)
		}
	}
}

// obtain scarica il pacchetto accanto a dir, lo controlla e lo estrae in dir.
func obtain(base string, r release, dir string) error {
	file, err := os.CreateTemp(filepath.Dir(dir), ".nyra-release-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	hash := sha256.New()
	if err := fetch(base+"/"+r.name, io.MultiWriter(file, hash), maxPackage, 15*time.Minute); err != nil {
		return err
	}
	if hex.EncodeToString(hash.Sum(nil)) != r.hash {
		return errors.New("il pacchetto scaricato non corrisponde a quello firmato: riprova")
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		return err
	}
	return unpack(file, dir)
}
