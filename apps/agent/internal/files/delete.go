package files

import (
	"errors"
	"io/fs"
	"path"
	"path/filepath"
	"strings"

	"nyra/agent/internal/jobs"
	"nyra/agent/internal/protocol"
)

var errProtected = errors.New("è una cartella di sistema o di Nyra: non si può eliminare con il contenuto")

// deleteResult: il job c'è solo per le cartelle eliminate con il contenuto.
type deleteResult struct {
	JobID *string `json:"jobId"`
}

// Delete elimina un file o una cartella vuota; con recursive anche il contenuto,
// in background perché può durare a lungo.
func Delete(request *protocol.Request) (any, error) {
	target, recursive := request.Operation.Payload.String("path"), request.Operation.Payload.Bool("recursive", false)
	if volume, ok := parseVolumePath(target); ok {
		if !recursive {
			return deleteResult{}, volume.delete(request)
		}
		if err := volume.checkEntry(request); err != nil {
			return nil, err
		}
		return deleteTree(target, func() error {
			_, err := volume.run(request, false, nil, `rm -rf "$1"`, volume.inContainer())
			return err
		}, func() {})
	}
	a, err := open(request)
	if err != nil {
		return nil, describe(err)
	}
	started := false
	defer func() {
		if !started {
			a.Close()
		}
	}()
	name, err := a.resolveEntry(target)
	if err != nil {
		return nil, err
	}
	if !recursive {
		return deleteResult{}, describe(a.Remove(name))
	}
	info, err := a.Lstat(name) // RemoveAll non dice se manca
	if err != nil {
		return nil, describe(err)
	}
	if info.IsDir() || info.Mode()&fs.ModeSymlink != 0 {
		if err := checkDeletable(filepath.Join(a.real, name)); err != nil {
			return nil, err
		}
	}
	result, err := deleteTree(target, func() error { return a.RemoveAll(name) }, func() { a.Close() })
	started = err == nil
	return result, err
}

func deleteTree(target string, run func() error, finally func()) (any, error) {
	job, err := deletions.Start(&fileJob{}, []jobs.Step{{Label: "Elimino " + path.Base(target), Run: func(func(string)) error {
		return describe(run())
	}}}, func(error) { finally() })
	if err != nil {
		return nil, err
	}
	return deleteResult{&job.JobID}, nil
}

// checkDeletable rifiuta le cartelle senza cui il server, Nyra o un sito
// smetterebbero di funzionare: un clic sbagliato non si può annullare.
func checkDeletable(target string) error {
	switch protection, err := protectionOf(target); {
	case err != nil:
		return err
	case protection == systemFolder:
		return errProtected
	case protection == siteFolder:
		return errors.New("è la cartella di un sito: eliminalo da Siti web")
	}
	return nil
}

func resolved(name string) string {
	if real, err := filepath.EvalSymlinks(name); err == nil {
		return real
	}
	return filepath.Clean(name)
}

// within dice se name è dentro directory, che non conta come dentro sé stessa.
func within(directory, name string) bool {
	return strings.HasPrefix(name, strings.TrimSuffix(directory, string(filepath.Separator))+string(filepath.Separator))
}
