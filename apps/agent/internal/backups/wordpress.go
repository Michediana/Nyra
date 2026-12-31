package backups

import (
	"errors"
	"os"
	"path/filepath"

	"nyra/agent/internal/sites"
)

// I punti di ripristino di WordPress sono due backup normali, uno dei file e uno del
// database: così si vedono e si ripristinano anche dalla pagina dei backup.

func init() {
	sites.Backups = sites.BackupStore{Save: savePoint, Check: checkPoint, Restore: restorePoint, Delete: deletePoint}
}

func savePoint(instanceID, database string, logLine func(string)) (string, error) {
	i, err := find(instanceID)
	if err != nil {
		return "", err
	}
	path, err := place(i.App, i.Series, beforeUpdate, database)
	if err != nil {
		return "", err
	}
	if err := dump(*i, database, path); err != nil {
		return "", err
	}
	if info, err := os.Stat(path); err == nil {
		logLine(filepath.Base(path) + " (" + megabytes(info.Size()) + ")")
	}
	return i.ID + "/" + filepath.Base(path), nil
}

// checkPoint dice se una copia si può ripristinare.
func checkPoint(id string) error {
	_, err := localPoint(id)
	return err
}

func localPoint(id string) (*backup, error) {
	b, err := lookup(id)
	if err != nil {
		return nil, err
	}
	if !b.Local {
		return nil, errors.New("il punto di ripristino è solo fuori dal server: riportalo qui dalla pagina dei backup")
	}
	return b, verify(b)
}

func restorePoint(id string, logLine func(string)) error {
	b, err := localPoint(id)
	if err != nil {
		return err
	}
	i, err := find(b.InstanceID)
	if err != nil {
		return err
	}
	return load(*i, b, logLine)
}

// deletePoint non si lamenta di ciò che è già stato eliminato a mano.
func deletePoint(id string) error {
	list, err := all()
	if err != nil {
		return err
	}
	for _, item := range list {
		if item.ID == id && item.Origin == beforeUpdate {
			return os.Remove(item.path)
		}
	}
	return nil
}
