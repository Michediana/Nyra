package system

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
)

// DataDir restituisce il percorso indicato dalla variabile env, oppure quello
// predefinito: linux su Linux, ~/.nyra/<name> altrove.
func DataDir(env, linux, name string) string {
	if value := os.Getenv(env); value != "" {
		return value
	}
	if runtime.GOOS == "linux" {
		return linux
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".nyra", name)
}

// Home contiene tutto ciò che Nyra installa e gestisce.
func Home() string { return DataDir("NYRA_HOME", "/nyra", "stack") }

// SitesRoot contiene la configurazione dei siti, WWWRoot i loro file e
// ComposeRoot i progetti Docker.
func SitesRoot() string {
	return DataDir("NYRA_SITES_ROOT", settled("panel/sites", legacySites, legacySites), "sites")
}
func WWWRoot() string {
	return DataDir("NYRA_WWW_ROOT", settled("www", "/var/www", legacySites), "www")
}
func ComposeRoot() string {
	return DataDir("NYRA_COMPOSE_ROOT", settled("panel/compose", "/var/lib/nyra/compose", "/var/lib/nyra/compose"), "compose")
}

// ACMERoot riceve le verifiche di Let's Encrypt, SiteData sessioni e file
// temporanei dei siti: fuori dai siti, dove il loro codice non può interferire.
func ACMERoot() string { return filepath.Join(Home(), "panel", "acme") }
func SiteData() string { return filepath.Join(Home(), "data", "sites") }

const legacySites = "/var/lib/nyra/sites"

// settled: prima di /nyra i dati stavano altrove. Dove esiste marker
// l'installazione è di allora e resta nel percorso di allora, legacy.
func settled(name, legacy, marker string) string {
	if _, err := os.Stat(marker); err == nil {
		return legacy
	}
	return filepath.Join(Home(), name)
}

// WriteAtomic evita di lasciare un file a metà se l'agent si interrompe.
func WriteAtomic(path string, content []byte, perm fs.FileMode) error {
	temporary := path + ".tmp"
	if err := os.Remove(temporary); err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := os.WriteFile(temporary, content, perm); err != nil {
		return err
	}
	return os.Rename(temporary, path)
}
