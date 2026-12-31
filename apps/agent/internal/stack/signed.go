package stack

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"nyra/agent/internal/jobs"
	"nyra/agent/internal/packages"
	"nyra/agent/internal/system"
)

// signedFiles scarica in debs i file che il produttore pubblica fuori da un
// repository apt e li verifica con le sole chiavi dell'app.
func signedFiles(app *recipe, version string, from source, dir, debs string) jobs.Step {
	return step("scarico e verifico i pacchetti ufficiali di "+app.Name+" "+version, func(logLine func(string)) error {
		keyring, err := keyringOf(from.key, dir, logLine)
		if err != nil {
			return err
		}
		if from.sums != "" {
			return archives(from, keyring, dir, debs, logLine)
		}
		for _, url := range from.files {
			logLine(url)
			name := url[strings.LastIndex(url, "/")+1:]
			// fuori da debs finché non è verificato
			file := filepath.Join(dir, name)
			for suffix, limit := range map[string]int64{"": maxPackageBytes, ".asc": 1 << 20} {
				if err := download(url+suffix, file+suffix, limit); err != nil {
					return err
				}
			}
			if err := execute(logLine, "", "gpgv", "--keyring", keyring, file+".asc", file); err != nil {
				return badSignature(name, err)
			}
			if err := expected(file); err != nil {
				return err
			}
			if err := os.Rename(file, filepath.Join(debs, name)); err != nil {
				return err
			}
		}
		return nil
	})
}

// keyringOf scrive in dir la chiave per gpgv, che installa se manca.
func keyringOf(armored []byte, dir string, logLine func(string)) (string, error) {
	key, err := dearmor(armored)
	if err != nil {
		return "", err
	}
	keyring := filepath.Join(dir, "key.gpg")
	if err := os.WriteFile(keyring, key, 0o600); err != nil {
		return "", err
	}
	if _, err := exec.LookPath("gpgv"); err != nil { // da Debian 13 apt ne fa a meno
		if packages.RHEL() {
			err = dnfInstall(logLine, "gnupg2")
		} else {
			if err := execute(logLine, "", "apt-get", "update"); err != nil {
				logLine("aggiornamento degli elenchi non riuscito: proseguo con quelli presenti")
			}
			err = aptInstall(logLine, "--no-upgrade", "gpgv")
		}
		if err != nil {
			return "", err
		}
	}
	return keyring, nil
}

func badSignature(name string, err error) error {
	return fmt.Errorf("firma non valida, o di una chiave che questa versione di Nyra non conosce: %s: %w", name, err)
}

// archives: la firma copre l'elenco degli SHA-256, che contiene anche il nome di
// ogni archivio e quindi la sua versione.
func archives(from source, keyring, dir, debs string, logLine func(string)) error {
	list := filepath.Join(dir, "sums")
	for _, suffix := range []string{"", ".sig"} {
		if err := download(from.sums+suffix, list+suffix, 1<<20); err != nil {
			return err
		}
	}
	if err := execute(logLine, "", "gpgv", "--keyring", keyring, list+".sig", list); err != nil {
		return badSignature(from.sums, err)
	}
	content, err := os.ReadFile(list)
	if err != nil {
		return err
	}
	sums := map[string]string{} // righe "<sha256>  <nome>"
	for _, line := range strings.Split(string(content), "\n") {
		if fields := strings.Fields(line); len(fields) == 2 {
			sums[fields[1]] = fields[0]
		}
	}
	for _, url := range from.files {
		logLine(url)
		name := url[strings.LastIndex(url, "/")+1:]
		file := filepath.Join(dir, name)
		if err := download(url, file, maxPackageBytes); err != nil {
			return err
		}
		sum, err := sha256Of(file)
		if err != nil {
			return err
		}
		if sums[name] != sum {
			return fmt.Errorf("%s non corrisponde allo SHA-256 firmato dal produttore", name)
		}
		if err := os.Rename(file, filepath.Join(debs, name)); err != nil {
			return err
		}
	}
	return nil
}

func sha256Of(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// expected: la firma non copre il nome del file. Senza questo controllo un
// server compromesso potrebbe dare un altro pacchetto autentico, magari vecchio.
func expected(file string) error {
	stdout, stderr, err := system.Exec(nil, "dpkg-deb", "-W", "--showformat=${Package}_${Version}_${Architecture}", file)
	if err != nil {
		return errors.New(strings.TrimSpace(stderr))
	}
	if stdout+".deb" != filepath.Base(file) {
		return fmt.Errorf("il server ha dato un pacchetto diverso da quello richiesto: %s", stdout)
	}
	return nil
}

// dearmor decodifica una chiave o una firma in formato testo, la sola forma in
// cui i produttori le pubblicano; gpgv vuole le chiavi in binario.
func dearmor(text []byte) ([]byte, error) {
	malformed := errors.New("chiave o firma non riconosciuta")
	_, body, ok := strings.Cut(strings.ReplaceAll(string(text), "\r\n", "\n"), "-----BEGIN PGP ")
	if !ok {
		return nil, malformed
	}
	if _, body, ok = strings.Cut(body, "\n\n"); !ok { // dopo le intestazioni
		return nil, malformed
	}
	encoded := ""
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, "=") || strings.HasPrefix(line, "-----END") { // somma di controllo o fine
			break
		}
		encoded += strings.TrimSpace(line)
	}
	content, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(content) == 0 {
		return nil, malformed
	}
	return content, nil
}
