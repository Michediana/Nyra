package files

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"nyra/agent/internal/jobs"
	"nyra/agent/internal/protocol"
	"nyra/agent/internal/system"
)

var (
	permissionJobs = jobs.NewRunner[*fileJob]("un'altra modifica dei permessi è già in corso: attendi che finisca")

	errVolumePermissions = errors.New("nei volumi Docker i permessi non si possono cambiare da qui")
	errOwnerPlatform     = errors.New("il proprietario si può cambiare solo su Linux, con l'agent avviato come root")
)

const specialBits = fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky

// permissionChange: nil e -1 significano "lascia com'è".
type permissionChange struct {
	folderMode, fileMode *fs.FileMode
	uid, gid             int
	recursive            bool
}

// SetPermissions cambia permessi e proprietario di alcune voci di una cartella,
// volendo con tutto il contenuto, in background.
func SetPermissions(request *protocol.Request) (any, error) {
	payload := request.Operation.Payload
	directory := payload.String("path")
	if _, ok := parseVolumePath(directory); ok {
		return nil, errVolumePermissions
	}
	change := permissionChange{folderMode: parseMode(payload.OptionalString("folderMode")),
		fileMode: parseMode(payload.OptionalString("fileMode")), uid: -1, gid: -1, recursive: payload.Bool("recursive", false)}
	owner, group := payload.OptionalString("owner"), payload.OptionalString("group")
	if owner != nil || group != nil {
		if !isAdmin(request) {
			return nil, errors.New("solo un amministratore può cambiare il proprietario")
		}
		if os.Geteuid() != 0 {
			return nil, errOwnerPlatform
		}
		var err error
		if owner != nil {
			if change.uid, err = lookupUser(*owner); err != nil {
				return nil, err
			}
		}
		if group != nil {
			if change.gid, err = lookupGroup(*group); err != nil {
				return nil, err
			}
		}
	}
	if change.folderMode == nil && change.fileMode == nil && change.uid < 0 && change.gid < 0 {
		return nil, errors.New("non c'è nulla da cambiare")
	}

	a, err := open(request)
	if err != nil {
		return nil, describe(err)
	}
	defer a.Close()
	names := payload.Strings("names")
	siteRoots := map[string]bool{}
	// prima si controlla tutto: o si parte con ogni voce o con nessuna
	for _, child := range names {
		name, err := a.resolveChild(directory, child)
		if err != nil {
			return nil, err
		}
		info, err := a.Lstat(name)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", child, describe(err))
		}
		if !info.IsDir() && !info.Mode().IsRegular() {
			return nil, fmt.Errorf("%s: si possono cambiare solo file e cartelle, non i collegamenti", child)
		}
		protection, err := protectionOf(filepath.Join(a.real, name))
		if err != nil {
			return nil, err
		}
		switch {
		case protection == systemFolder:
			return nil, fmt.Errorf("%s è una cartella di sistema o di Nyra: cambiarne i permessi può bloccare il server", child)
		case protection == siteFolder && !change.recursive:
			return nil, fmt.Errorf("%s è la cartella principale di un sito e la gestisce Nyra: si può cambiare solo il contenuto", child)
		case protection == siteFolder:
			siteRoots[child] = true
		}
	}
	name, err := a.resolve(directory)
	if err != nil {
		return nil, err
	}
	// da qui in poi non si esce dalla cartella, neanche con un symlink creato nel frattempo
	root, err := a.openRoot(name)
	if err != nil {
		return nil, describe(err)
	}
	started, err := permissionJobs.Start(&fileJob{}, []jobs.Step{{Label: "Cambio i permessi", Run: func(logLine func(string)) error {
		changed := 0
		for _, child := range names {
			count, err := change.apply(root, child, siteRoots[child])
			changed += count
			if err != nil {
				return fmt.Errorf("%s: %w (già modificati: %d)", child, describe(err), changed)
			}
		}
		logLine(fmt.Sprintf("modificati %d elementi", changed))
		return nil
	}}}, func(error) { root.Close() })
	if err != nil {
		root.Close()
		return nil, err
	}
	return started, nil
}

func parseMode(text *string) *fs.FileMode {
	if text == nil {
		return nil
	}
	value, err := strconv.ParseUint(*text, 8, 9)
	if err != nil {
		panic(err) // lo schema ammette solo tre cifre ottali
	}
	mode := fs.FileMode(value)
	return &mode
}

// apply non esce dal disco della voce e, con onlyContent, non tocca la voce stessa.
func (c permissionChange) apply(root *os.Root, name string, onlyContent bool) (changed int, err error) {
	info, err := root.Lstat(name)
	if err != nil {
		return 0, err
	}
	if !c.recursive || !info.IsDir() {
		return 1, c.set(root, name, info)
	}
	disk := device(info)
	start := filepath.ToSlash(name)
	err = fs.WalkDir(root.FS(), start, func(current string, entry fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) && current != start {
				return nil // un file temporaneo sparito nel frattempo
			}
			return err
		}
		info, err := root.Lstat(filepath.FromSlash(current))
		if errors.Is(err, fs.ErrNotExist) && current != start {
			return nil
		}
		if err != nil {
			return err
		}
		if info.IsDir() && device(info) != disk {
			return fs.SkipDir
		}
		if onlyContent && current == start {
			return nil
		}
		if err := c.set(root, filepath.FromSlash(current), info); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		changed++
		return nil
	})
	return changed, err
}

func (c permissionChange) set(root *os.Root, name string, info fs.FileInfo) error {
	owned := c.uid >= 0 || c.gid >= 0
	if owned {
		if err := root.Lchown(name, c.uid, c.gid); err != nil {
			return err
		}
	}
	mode := c.fileMode
	if info.IsDir() {
		mode = c.folderMode
	} else if !info.Mode().IsRegular() {
		return nil // di un symlink conta solo il proprietario
	}
	if mode == nil {
		return nil
	}
	// setuid e simili restano, tranne su un file che cambia proprietario: lo
	// trasformerebbero in un programma che gira come il nuovo utente
	special := info.Mode() & specialBits
	if owned && !info.IsDir() {
		special &^= fs.ModeSetuid | fs.ModeSetgid
	}
	return root.Chmod(name, *mode|special)
}

func lookupUser(name string) (int, error) {
	if account, err := user.Lookup(name); err == nil {
		return strconv.Atoi(account.Uid)
	}
	if id, err := strconv.ParseInt(name, 10, 31); err == nil {
		return int(id), nil
	}
	return 0, fmt.Errorf("l'utente %s non esiste", name)
}

func lookupGroup(name string) (int, error) {
	if group, err := user.LookupGroup(name); err == nil {
		return strconv.Atoi(group.Gid)
	}
	if id, err := strconv.ParseInt(name, 10, 31); err == nil {
		return int(id), nil
	}
	return 0, fmt.Errorf("il gruppo %s non esiste", name)
}

// accountNames traduce uid e gid, ricordandoli per la durata di un elenco.
type accountNames struct{ users, groups map[int]string }

func newAccountNames() accountNames { return accountNames{map[int]string{}, map[int]string{}} }

func (n accountNames) user(uid int) string {
	name, ok := n.users[uid]
	if !ok {
		name = strconv.Itoa(uid) // di un utente eliminato resta il numero
		if account, err := user.LookupId(name); err == nil {
			name = account.Username
		}
		n.users[uid] = name
	}
	return name
}

func (n accountNames) group(gid int) string {
	name, ok := n.groups[gid]
	if !ok {
		name = strconv.Itoa(gid)
		if group, err := user.LookupGroupId(name); err == nil {
			name = group.Name
		}
		n.groups[gid] = name
	}
	return name
}

type accountsResult struct {
	Users  []string     `json:"users"`
	Groups []string     `json:"groups"`
	Site   *siteAccount `json:"site"`
}

type siteAccount struct {
	Owner string `json:"owner"`
	Group string `json:"group"`
}

// Accounts elenca utenti e gruppi del server; site è a chi dovrebbe appartenere
// path, se è dentro un sito.
func Accounts(request *protocol.Request) (any, error) {
	result := accountsResult{Users: accountsIn("/etc/passwd"), Groups: accountsIn("/etc/group")}
	target := request.Operation.Payload.String("path")
	if _, ok := parseVolumePath(target); ok {
		return result, nil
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
	// "_" non serve che esista: vale anche se path è la cartella del sito
	owner, err := siteOwner(filepath.Join(a.real, name, "_"))
	if err == nil && owner != nil {
		names := newAccountNames()
		result.Site = &siteAccount{names.user(owner.uid), names.group(owner.gid)}
	}
	return result, nil
}

func accountsIn(file string) []string {
	names := []string{}
	content, err := os.ReadFile(file)
	if err != nil {
		return names
	}
	for line := range strings.Lines(string(content)) {
		if name, _, ok := strings.Cut(line, ":"); ok && name != "" && !strings.HasPrefix(name, "#") {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

type protection int

const (
	unprotected protection = iota
	systemFolder
	siteFolder
)

// protectionOf riconosce i percorsi senza cui il server, Nyra o un sito
// smetterebbero di funzionare.
func protectionOf(target string) (protection, error) {
	parent, err := filepath.EvalSymlinks(filepath.Dir(target))
	if err != nil {
		return unprotected, describe(err)
	}
	target = filepath.Join(parent, filepath.Base(target))
	if parent == resolved(fsRoot()) { // /etc, /usr, /home…
		return systemFolder, nil
	}
	www, compose := resolved(system.WWWRoot()), resolved(system.ComposeRoot())
	if parent == www {
		if _, err := os.Lstat(filepath.Join(system.SitesRoot(), filepath.Base(target))); err == nil {
			return siteFolder, nil
		}
	}
	if home := resolved(system.Home()); within(home, target) && !within(www, target) && !within(compose, target) {
		return systemFolder, nil
	}
	critical := []string{www, compose, resolved(system.Home()), resolved(system.SitesRoot()), "/var/lib/nyra", "/var/lib/dpkg", "/var/lib/systemd",
		"/usr/bin", "/usr/sbin", "/usr/lib", "/usr/lib64", "/usr/share", "/usr/local", "/etc/systemd", "/etc/ssh"}
	if program, err := os.Executable(); err == nil {
		critical = append(critical, filepath.Dir(resolved(program)))
	}
	for _, folder := range critical {
		if folder == target || within(target, folder) {
			return systemFolder, nil
		}
	}
	return unprotected, nil
}
