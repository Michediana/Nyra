package stack

import (
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"nyra/agent/internal/jobs"
	"nyra/agent/internal/system"
)

// signedFiles scarica in debs i pacchetti che il produttore pubblica fuori da un
// repository apt, ognuno con la propria firma, e li verifica con la sola chiave
// dell'app.
func signedFiles(app *recipe, version string, from source, dir, debs string) jobs.Step {
	return step("scarico e verifico i pacchetti ufficiali di "+app.Name+" "+version, func(logLine func(string)) error {
		key, err := dearmor(from.key)
		if err != nil {
			return err
		}
		keyring := filepath.Join(dir, "key.gpg")
		if err := os.WriteFile(keyring, key, 0o600); err != nil {
			return err
		}
		if _, err := exec.LookPath("gpgv"); err != nil { // da Debian 13 apt ne fa a meno
			if err := execute(logLine, "", "apt-get", "update"); err != nil {
				logLine("aggiornamento degli elenchi non riuscito: proseguo con quelli presenti")
			}
			if err := execute(logLine, "", aptInstall("gpgv")...); err != nil {
				return err
			}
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
				return fmt.Errorf("firma non valida: %s: %w", name, err)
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
