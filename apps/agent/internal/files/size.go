package files

import (
	"errors"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"time"

	"nyra/agent/internal/protocol"
)

// sizeBudget: il server aspetta una risposta per 30 secondi.
const sizeBudget = 25 * time.Second

type sizeResult struct {
	SizeBytes int64 `json:"sizeBytes"`
	Complete  bool  `json:"complete"` // false: il tempo è finito, occupa almeno questo
}

// Size somma i file di una cartella e delle sue sottocartelle.
func Size(request *protocol.Request) (any, error) {
	target := request.Operation.Payload.String("path")
	if volume, ok := parseVolumePath(target); ok {
		return volume.size(request)
	}
	a, err := open(request)
	if err != nil {
		return nil, describe(err)
	}
	defer a.Close()
	name, err := a.resolve(target)
	if err != nil {
		return nil, err
	}
	info, err := a.Lstat(name)
	if err != nil {
		return nil, describe(err)
	}
	if !info.IsDir() {
		return nil, errNotDirectory
	}
	root, err := a.openRoot(name)
	if err != nil {
		return nil, describe(err)
	}
	defer root.Close()
	size, complete := treeSize(root, time.Now().Add(sizeBudget))
	return sizeResult{size, complete}, nil
}

// treeSize salta gli altri dischi montati sotto la cartella (partendo da / si
// conterebbero anche /proc e /sys) e ciò che non riesce a leggere.
func treeSize(root *os.Root, deadline time.Time) (total int64, complete bool) {
	var disk uint64
	err := fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if time.Now().After(deadline) {
			return fs.SkipAll
		}
		if err != nil {
			return nil // sparito nel frattempo o illeggibile
		}
		if !entry.IsDir() && !entry.Type().IsRegular() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return nil
		}
		switch {
		case name == ".":
			disk = device(info)
		case info.IsDir():
			if device(info) != disk {
				return fs.SkipDir
			}
		default:
			total += fileSize(info)
		}
		return nil
	})
	return total, err == nil && time.Now().Before(deadline)
}

func (v volumePath) size(request *protocol.Request) (any, error) {
	stdout, err := v.run(request, true, nil, `[ -e "$1" ] || { echo "no such file or directory" >&2; exit 4; }
timeout 20 du -sk "$1"`, v.inContainer())
	if err != nil {
		return nil, err
	}
	kilobytes, _, _ := strings.Cut(stdout, "\t")
	size, err := strconv.ParseInt(kilobytes, 10, 64)
	if err != nil {
		return nil, errors.New("operation failed")
	}
	return sizeResult{size * 1024, true}, nil
}
