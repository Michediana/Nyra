package system

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
)

// DataDir restituisce il percorso indicato dalla variabile env, oppure quello
// predefinito: linux su Linux, ~/.nyra/<name> altrove. Sono gli stessi default
// dell'agent Node.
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
