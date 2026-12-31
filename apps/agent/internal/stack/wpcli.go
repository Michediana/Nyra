package stack

import (
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"nyra/agent/internal/system"
)

// WP-CLI è un programma solo, comune a tutti i siti, che gira con il PHP di ognuno.
// Si scarica quando serve la prima volta e sta in /nyra/server/wp-cli.

// Chiave 63AF7AA15067C05616FDDD88A3A2E8F226F0BC06, "WP-CLI Releases". Firma i .asc
// pubblicati accanto a ogni versione.
//
//go:embed keys/wp-cli.asc
var wpCLIKey []byte

const wpCLISite = "https://github.com/wp-cli/wp-cli/releases/download"

var wpCLIMu sync.Mutex

func wpCLIDir() string { return filepath.Join(system.Home(), "server", "wp-cli") }

// WPCLI è il programma, vuoto se non è ancora stato scaricato.
func WPCLI() string {
	program := filepath.Join(wpCLIDir(), "wp-cli.phar")
	if _, err := os.Stat(program); err != nil {
		return ""
	}
	return program
}

var wpCLIVersion = regexp.MustCompile(`^v(\d{1,4}(?:\.\d{1,4}){2})$`)

// EnsureWPCLI lo scarica se manca. Una volta alla settimana guarda se ce n'è uno
// nuovo: se non riesce si tiene quello che c'è.
func EnsureWPCLI(logLine func(string)) error {
	wpCLIMu.Lock()
	defer wpCLIMu.Unlock()
	record := filepath.Join(wpCLIDir(), "version")
	current, _ := os.ReadFile(record)
	if info, err := os.Stat(record); err == nil && WPCLI() != "" && time.Since(info.ModTime()) < 7*24*time.Hour {
		return nil
	}
	err := updateWPCLI(record, string(current), logLine)
	if err != nil && WPCLI() != "" {
		logLine("aggiornamento di WP-CLI non riuscito: " + err.Error())
		now := time.Now().Add(-6 * 24 * time.Hour) // si riprova domani
		return os.Chtimes(record, now, now)
	}
	return err
}

func updateWPCLI(record, current string, logLine func(string)) error {
	var latest struct {
		Tag string `json:"tag_name"`
	}
	if err := fetchJSON("https://api.github.com/repos/wp-cli/wp-cli/releases/latest", &latest); err != nil {
		return err
	}
	match := wpCLIVersion.FindStringSubmatch(latest.Tag) // finisce in un indirizzo
	if match == nil {
		return errors.New("GitHub non indica l'ultima versione di WP-CLI")
	}
	version := match[1]
	if WPCLI() == "" || compare(version, strings.TrimSpace(current)) > 0 {
		if err := downloadWPCLI(version, logLine); err != nil {
			return err
		}
	} else {
		version = strings.TrimSpace(current)
	}
	return system.WriteAtomic(record, []byte(version+"\n"), 0o644)
}

func downloadWPCLI(version string, logLine func(string)) error {
	dir, err := os.MkdirTemp("", "nyra-wp-cli-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	url := fmt.Sprintf("%s/v%[2]s/wp-cli-%[2]s.phar", wpCLISite, version)
	logLine(url)
	file := filepath.Join(dir, "wp-cli.phar")
	for suffix, limit := range map[string]int64{"": 64 << 20, ".asc": 1 << 20} {
		if err := download(url+suffix, file+suffix, limit); err != nil {
			return err
		}
	}
	keyring, err := keyringOf(wpCLIKey, dir, logLine)
	if err != nil {
		return err
	}
	if err := execute(logLine, "", "gpgv", "--keyring", keyring, file+".asc", file); err != nil {
		return badSignature("wp-cli.phar", err)
	}
	content, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(wpCLIDir(), 0o755); err != nil {
		return err
	}
	return system.WriteAtomic(filepath.Join(wpCLIDir(), "wp-cli.phar"), content, 0o755)
}
