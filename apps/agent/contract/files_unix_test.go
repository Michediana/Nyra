//go:build !windows

package contract

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestCopyDropsSetuid(t *testing.T) {
	t.Parallel()
	f := startFiles(t)
	program := filepath.Join(f.root, "var/www/site/program")
	must(t, os.WriteFile(program, []byte("x"), 0o755))
	must(t, os.Chmod(program, 0o751|os.ModeSetuid|os.ModeSetgid))
	f.ok(t, "operator", "fs.copy", object{"source": "/var/www/site/program", "destinationDir": "/var/www"})
	info, err := os.Stat(filepath.Join(f.root, "var/www/program"))
	must(t, err)
	if info.Mode() != 0o751 {
		t.Errorf("unexpected mode: %v", info.Mode())
	}
}

// Una FIFO senza lettori bloccherebbe per sempre una open normale.
func TestPipesDoNotBlock(t *testing.T) {
	t.Parallel()
	f := startFiles(t)
	must(t, syscall.Mkfifo(filepath.Join(f.root, "var/www/pipe"), 0o666))
	f.fails(t, "viewer", "fs.read", object{"path": "/var/www/pipe"}, "not a regular file")
	f.fails(t, "viewer", "fs.list", object{"path": "/var/www/pipe"}, "not a directory")
	f.fails(t, "operator", "fs.write", object{"path": "/var/www", "name": "pipe", "contentBase64": ""}, "")
	f.fails(t, "operator", "fs.copy", object{"source": "/var/www/pipe", "destinationDir": "/var/www/site"}, "special files")
}

// Un finto docker esegue gli script su una cartella al posto del volume.
const fakeDocker = `#!/bin/bash
case "$1 $2" in
"volume ls") echo zeta; echo data; exit;;
"volume inspect") [ "$3" = data ] && exit; echo "Error: No such volume: $3" >&2; exit 1;;
esac
while [ "$1" != sh ]; do shift; done
args=()
for a in "$@"; do args+=("${a/#\/__nyra_vol/$FAKE_VOLUME}"); done
exec "${args[@]}"
`

func TestDockerVolumes(t *testing.T) {
	t.Parallel()
	bin, volume := t.TempDir(), t.TempDir()
	must(t, os.WriteFile(filepath.Join(bin, "docker"), []byte(fakeDocker), 0o755))
	must(t, os.MkdirAll(filepath.Join(volume, "dir"), 0o755))
	f := startFiles(t, "PATH="+bin+":"+os.Getenv("PATH"), "FAKE_VOLUME="+volume)
	const admin = "admin"

	if got := names(f.ok(t, admin, "fs.list", object{"path": "/@volumes"})); got != "data,zeta" {
		t.Errorf("unexpected volumes: %s", got)
	}
	f.fails(t, admin, "fs.list", object{"path": "/@volumes/nope"}, "volume nope not found")
	f.fails(t, admin, "fs.list", object{"path": "/@volumes/-v"}, "invalid volume name")

	f.ok(t, admin, "fs.write", object{"path": "/@volumes/data", "name": "it's $(id).txt", "contentBase64": b64("hello")})
	f.ok(t, admin, "fs.write", object{"path": "/@volumes/data", "name": "empty", "contentBase64": ""})
	must(t, os.Chmod(filepath.Join(volume, "empty"), 0o640))
	result := f.ok(t, admin, "fs.list", object{"path": "/@volumes/data"})
	if got := names(result); got != "dir,empty,it's $(id).txt" {
		t.Errorf("unexpected entries: %s", got)
	}
	empty := result.(object)["entries"].([]any)[1].(object)
	if empty["type"] != "file" || empty["size"] != 0.0 || empty["permissions"] != "-rw-r-----" {
		t.Errorf("unexpected metadata: %v", empty)
	}
	read := f.ok(t, admin, "fs.read", object{"path": "/@volumes/data/it's $(id).txt"}).(object)
	if read["contentBase64"] != b64("hello") {
		t.Errorf("unexpected read: %v", read)
	}
	f.fails(t, admin, "fs.read", object{"path": "/@volumes/data/dir"}, "not a regular file")

	const mib = 1 << 20
	head, tail := strings.Repeat("a", 5*mib), strings.Repeat("b", 10)
	f.ok(t, admin, "fs.upload", block("/@volumes/data", "it's big", 0, 5*mib+10, head, "up", "load"))
	for range 2 { // la seconda volta il file c'è già: si riparte
		f.ok(t, admin, "fs.upload", block("/@volumes/data", "it's big", 0, 5*mib+10, head, "up", "load"))
		f.ok(t, admin, "fs.upload", block("/@volumes/data", "it's big", 5*mib, 5*mib+10, tail, "up", "load"))
	}
	if got, err := os.ReadFile(filepath.Join(volume, "up/load/it's big")); err != nil || string(got) != head+tail {
		t.Errorf("volume upload: %d bytes, %v", len(got), err)
	}
	part := f.ok(t, admin, "fs.read", object{"path": "/@volumes/data/up/load/it's big", "offset": 5 * mib}).(object)
	if part["contentBase64"] != b64(tail) || part["sizeBytes"] != float64(5*mib+10) {
		t.Errorf("volume block: %v", part)
	}
	f.fails(t, admin, "fs.upload", block("/@volumes/data", "lost", mib, 2*mib, "x"), "start again")
	f.fails(t, admin, "fs.upload", block("/@volumes/data", "dir", 0, 1, "x"), "is a directory")
	f.ok(t, admin, "fs.upload", block("/@volumes/data", "gone", 0, 2*mib, "x"))
	f.ok(t, admin, "fs.upload.cancel", object{"path": "/@volumes/data", "uploadId": "abcdefghij0123456789"})
	f.ok(t, admin, "fs.upload", block("/@volumes/data", "zero", 0, 0, ""))
	if got := names(f.ok(t, admin, "fs.list", object{"path": "/@volumes/data"})); got != "dir,up,empty,it's $(id).txt,zero" {
		t.Errorf("unexpected entries: %s", got)
	}

	f.ok(t, admin, "fs.mkdir", object{"path": "/@volumes/data", "name": "new"})
	f.ok(t, admin, "fs.rename", object{"path": "/@volumes/data/empty", "newName": "e"})
	f.fails(t, admin, "fs.rename", object{"path": "/@volumes/data/e", "newName": "dir"}, "already exists")
	f.ok(t, admin, "fs.copy", object{"source": "/@volumes/data/e", "destinationDir": "/@volumes/data/dir"})
	f.ok(t, admin, "fs.move", object{"source": "/@volumes/data/e", "destinationDir": "/@volumes/data/new"})
	f.fails(t, admin, "fs.delete", object{"path": "/@volumes/data/new"}, "not empty")
	f.ok(t, admin, "fs.delete", object{"path": "/@volumes/data/new/e"})
	f.ok(t, admin, "fs.delete", object{"path": "/@volumes/data/new"})
	f.fails(t, admin, "fs.delete", object{"path": "/@volumes/data"}, "root")
	f.fails(t, admin, "fs.copy", object{"source": "/@volumes/data/dir", "destinationDir": "/etc"}, "not supported")
	f.fails(t, admin, "fs.copy", object{"source": "/etc/secret", "destinationDir": "/@volumes/data"}, "not supported")
	f.fails(t, admin, "fs.copy", object{"source": "/@volumes/data/dir", "destinationDir": "/@volumes/data/dir"}, "into itself")
}
