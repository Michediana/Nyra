package files

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"nyra/agent/internal/protocol"
	"nyra/agent/internal/system"
)

// I volumi Docker compaiono sotto /@volumes/<nome>/... Con Docker Desktop i dati
// stanno in una VM, quindi ogni operazione gira in un container usa e getta con
// il volume montato: funziona allo stesso modo su ogni piattaforma.
const (
	volumesPrefix = "/@volumes"
	volumeMount   = "/__nyra_vol"
	// byte di controllo improbabile nei nomi, a differenza di "|" o tab
	statSeparator = "\x1f"
)

var (
	volumeName        = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,254}$`)
	errVolumesAdmin   = errors.New("only admins can access docker volumes")
	errVolumesRoot    = errors.New("operation not allowed on the volumes root")
	errVolumeRoot     = errors.New("cannot rename, move, copy or delete the volume root")
	errVolumeBoundary = errors.New("copying or moving between a volume and other locations is not supported")
)

// volumePath è un percorso dentro un volume; volume vuoto indica /@volumes.
type volumePath struct {
	volume string
	sub    string // percorso POSIX nel volume, "/" per la radice
}

func parseVolumePath(virtual string) (volumePath, bool) {
	if virtual == volumesPrefix {
		return volumePath{}, true
	}
	rest, ok := strings.CutPrefix(virtual, volumesPrefix+"/")
	if !ok {
		return volumePath{}, false
	}
	volume, sub, _ := strings.Cut(rest, "/")
	return volumePath{volume, "/" + sub}, true
}

func (v volumePath) inContainer() string { return path.Join(volumeMount, v.sub) }

// check applica i permessi e verifica che ci sia un volume su cui operare.
func (v volumePath) check(request *protocol.Request) error {
	if !isAdmin(request) {
		return errVolumesAdmin
	}
	if v.volume == "" {
		return errVolumesRoot
	}
	if !volumeName.MatchString(v.volume) {
		return errors.New("invalid volume name")
	}
	return nil
}

// run esegue uno script nel container. I percorsi passano come argomenti
// ($1, $2), mai dentro lo script, quindi non servono virgolette o escape.
func (v volumePath) run(request *protocol.Request, readOnly bool, input []byte, script string, args ...string) (string, error) {
	if err := v.check(request); err != nil {
		return "", err
	}
	// `docker run -v` creerebbe in silenzio un volume che non esiste
	if _, stderr, err := system.Exec(nil, "docker", "volume", "inspect", v.volume, "--format", "{{.Name}}"); err != nil {
		if strings.Contains(strings.ToLower(stderr), "no such volume") {
			return "", fmt.Errorf("volume %s not found", v.volume)
		}
		return "", describeDocker(stderr, err)
	}

	image := os.Getenv("NYRA_VOLUME_FS_IMAGE")
	if image == "" {
		image = "busybox:stable"
	}
	mount := v.volume + ":" + volumeMount
	if readOnly {
		mount += ":ro"
	}
	command := []string{"run", "--rm"}
	if input != nil {
		command = append(command, "-i")
	}
	command = append(command, "--network", "none", "-v", mount, image, "sh", "-c", script, "sh")
	stdout, stderr, err := system.Exec(input, "docker", append(command, args...)...)
	if err != nil {
		return "", describeDocker(stderr, err)
	}
	return stdout, nil
}

func (v volumePath) list(request *protocol.Request) (any, error) {
	if !isAdmin(request) {
		return nil, errVolumesAdmin
	}
	entries := []entry{}
	if v.volume == "" {
		stdout, stderr, err := system.Exec(nil, "docker", "volume", "ls", "--format", "{{.Name}}")
		if err != nil {
			return nil, describeDocker(stderr, err)
		}
		for _, name := range strings.Fields(stdout) {
			entries = append(entries, entry{Name: name, Type: "directory"})
		}
		sortEntries(entries)
		return listResult{Entries: entries}, nil
	}

	stdout, err := v.run(request, true, nil, `[ -e "$1" ] || { echo "no such file or directory" >&2; exit 4; }
[ -d "$1" ] || { echo "not a directory" >&2; exit 4; }
find "$1" -maxdepth 1 -mindepth 1 -exec stat -c "%n`+statSeparator+`%F`+statSeparator+`%s`+statSeparator+`%Y`+statSeparator+`%a" {} +`,
		v.inContainer())
	if err != nil {
		return nil, err
	}
	for _, line := range strings.Split(stdout, "\n") {
		// le righe malformate (nomi con a capo) vengono saltate
		if fields := strings.Split(line, statSeparator); len(fields) == 5 {
			entries = append(entries, statEntry(fields))
		}
	}
	sortEntries(entries)
	return listResult{Entries: entries}, nil
}

func statEntry(fields []string) entry {
	item := entry{Name: path.Base(fields[0]), Type: "other"}
	switch kind := fields[1]; {
	case kind == "directory":
		item.Type = "directory"
	case kind == "symbolic link":
		item.Type = "symlink"
	case strings.HasPrefix(kind, "regular"):
		size, _ := strconv.ParseInt(fields[2], 10, 64)
		item.Type, item.Size = "file", &size
	}
	if seconds, err := strconv.ParseInt(fields[3], 10, 64); err == nil {
		item.ModifiedAt = isoTime(time.Unix(seconds, 0))
	}
	if mode, err := strconv.ParseUint(fields[4], 8, 32); err == nil {
		item.Permissions = formatPermissions(item.Type, fs.FileMode(mode))
	}
	return item
}

func (v volumePath) mkdir(request *protocol.Request, name string) error {
	_, err := v.run(request, false, nil, `mkdir "$1"`, path.Join(v.inContainer(), name))
	return err
}

// moveGuard precede gli script che spostano o copiano $1 in $2.
const moveGuard = `[ -e "$1" ] || [ -L "$1" ] || { echo "no such file or directory" >&2; exit 4; }
[ ! -e "$2" ] && [ ! -L "$2" ] || { echo "file exists" >&2; exit 4; }
`

func (v volumePath) rename(request *protocol.Request, newName string) error {
	if err := v.checkEntry(request); err != nil {
		return err
	}
	from := v.inContainer()
	_, err := v.run(request, false, nil, moveGuard+`mv "$1" "$2"`, from, path.Join(path.Dir(from), newName))
	return err
}

func (v volumePath) delete(request *protocol.Request) error {
	if err := v.checkEntry(request); err != nil {
		return err
	}
	_, err := v.run(request, false, nil,
		`if [ -d "$1" ] && [ ! -L "$1" ]; then rmdir "$1"; else rm "$1"; fi`, v.inContainer())
	return err
}

// checkEntry è come check, ma rifiuta anche la radice del volume.
func (v volumePath) checkEntry(request *protocol.Request) error {
	if err := v.check(request); err != nil {
		return err
	}
	if v.sub == "/" {
		return errVolumeRoot
	}
	return nil
}

func (v volumePath) read(request *protocol.Request, offset int64) (any, error) {
	if offset%blockBytes != 0 {
		return nil, fmt.Errorf("the offset must be a multiple of %d", blockBytes)
	}
	stdout, err := v.run(request, true, nil, fmt.Sprintf(`[ -e "$1" ] || { echo "no such file or directory" >&2; exit 4; }
[ ! -L "$1" ] && [ -f "$1" ] || { echo "not a regular file" >&2; exit 4; }
stat -c %%s "$1"
dd if="$1" bs=%d skip="$2" count=%d 2>/dev/null | base64`, blockBytes, maxFileBytes/blockBytes),
		v.inContainer(), strconv.FormatInt(offset/blockBytes, 10))
	if err != nil {
		return nil, err
	}
	// base64 di busybox va a capo
	first, content, _ := strings.Cut(stdout, "\n")
	size, err := strconv.ParseInt(strings.TrimSpace(first), 10, 64)
	if err != nil {
		return nil, errors.New("operation failed")
	}
	return readResult{path.Base(v.sub), size, strings.Join(strings.Fields(content), "")}, nil
}

func (v volumePath) write(request *protocol.Request, name string, content []byte) error {
	_, err := v.run(request, false, content, `[ ! -d "$1" ] || { echo "is a directory" >&2; exit 4; }
cat > "$1"`, path.Join(v.inContainer(), name))
	return err
}

func (v volumePath) transfer(request *protocol.Request, directory volumePath, mode string) error {
	if err := v.checkEntry(request); err != nil {
		return err
	}
	if v.volume != directory.volume {
		return errVolumeBoundary
	}
	if directory.sub == v.sub || strings.HasPrefix(directory.sub, v.sub+"/") {
		return errIntoItself
	}
	command := `mv "$1" "$2"`
	if mode == "copy" {
		command = `cp -a "$1" "$2"`
	}
	_, err := v.run(request, false, nil, moveGuard+command,
		v.inContainer(), path.Join(directory.inContainer(), path.Base(v.sub)))
	return err
}

func describeDocker(stderr string, err error) error {
	if errors.Is(err, exec.ErrNotFound) {
		return errors.New("Docker non risulta installato (binario docker non trovato)")
	}
	text := strings.TrimSpace(stderr)
	lower := strings.ToLower(text)
	for _, known := range []struct {
		match   string
		message error
	}{
		{"no such file or directory", errors.New("file or directory not found")},
		{"nonexistent directory", errors.New("file or directory not found")},
		{"permission denied", errors.New("permission denied")},
		{"file exists", errExists},
		{"not empty", errors.New("directory is not empty")},
		{"is a directory", errors.New("target is a directory")},
		{"not a directory", errNotDirectory},
		{"not a regular file", errNotRegular},
		{"cannot connect to the docker daemon", errors.New("il daemon Docker non risponde")},
		{"failed to connect to the docker api", errors.New("il daemon Docker non risponde")},
		{"error during connect", errors.New("il daemon Docker non risponde")},
	} {
		if strings.Contains(lower, known.match) {
			return known.message
		}
	}
	if text == "" {
		return errors.New("operation failed")
	}
	return errors.New(text)
}
