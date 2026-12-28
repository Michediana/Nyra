package sites

import (
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"nyra/agent/internal/protocol"
	"nyra/agent/internal/system"
)

// Gli account SFTP di un sito, come quelli FTP: solo file, niente comandi. Ognuno
// è un utente di sistema con lo stesso uid del sito, quindi ciò che carica è già
// del sito. sshd lo chiude in /nyra/jail/<account>, dove c'è soltanto www: la
// cartella del sito o una sua sottocartella (sftp.sh).
//
// Vale solo per il gruppo sftpGroup. Un account ne fa parte da quando nasce a
// quando viene tolto: fuori dal gruppo la sua password varrebbe senza gabbia.

const sftpGroup = "nyra-sftp"

//go:embed sftp.sh
var sftpScript string

type sftpAccount struct {
	Username  string `json:"username"`
	Folder    string `json:"folder"`         // sottocartella del sito, vuota se è il sito intero
	Key       string `json:"key,omitempty"`  // vuota: si entra con la password, che Nyra non conserva
	FTPS      bool   `json:"ftps,omitempty"` // entra anche in FTPS (ftps.go); solo con la password
	Enabled   bool   `json:"enabled"`
	CreatedAt string `json:"createdAt"`
}

func sftpDir(name string) string      { return filepath.Join(system.Home(), "panel", "sftp", name) }
func sftpKeysFile(name string) string { return filepath.Join(sftpDir(name), "authorized_keys") }

func (a sftpAccount) service() string { return "nyra-sftp-" + a.Username + ".service" }
func (a sftpAccount) unit() string    { return "/etc/systemd/system/" + a.service() }

// reservedNames li usano, o potrebbero crearli dopo, i pacchetti del sistema: con
// un account omonimo il loro servizio girerebbe come il sito.
var reservedNames = []string{
	"admin", "administrator", "adm", "apache", "apache2", "avahi", "backup", "bin", "bind", "caddy", "chrony", "clamav", "daemon",
	"dnsmasq", "docker", "dovecot", "elasticsearch", "ftp", "games", "git", "gnats", "grafana", "haproxy", "httpd", "irc", "list",
	"lsadm", "mail", "man", "mariadb", "memcache", "memcached", "messagebus", "mongod", "mongodb", "mosquitto", "mysql", "named",
	"news", "nginx", "nobody", "nogroup", "ntp", "openvpn", "polkitd", "postfix", "postgres", "prometheus", "proftpd", "proxy",
	"rabbitmq", "redis", "root", "rtkit", "sshd", "sudo", "sync", "sys", "syslog", "systemd", "tcpdump", "tomcat", "tss", "ubuntu",
	"user", "users", "uucp", "uuidd", "valkey", "varnish", "vsftpd", "wheel", "www", "www-data",
}

func checkSFTPName(name string) error {
	for _, prefix := range []string{"site-", "nyra", "systemd-"} {
		if strings.HasPrefix(name, prefix) {
			return fmt.Errorf("i nomi che iniziano con %s sono riservati", prefix)
		}
	}
	_, userErr := user.Lookup(name)
	_, groupErr := user.LookupGroup(name)
	if slices.Contains(reservedNames, name) || userErr == nil || groupErr == nil {
		return fmt.Errorf("il nome %s è già usato sul server o riservato: scegline un altro", name)
	}
	return nil
}

// sftpFolder è il percorso reale di una sottocartella. Il controllo vero lo
// ripete sftp.sh quando la monta: qui si danno solo messaggi chiari.
func (r *record) sftpFolder(folder string) (string, error) {
	root, err := filepath.EvalSymlinks(r.Root)
	if err != nil {
		return "", errors.New("la cartella del sito non c'è")
	}
	target := filepath.Join(root, filepath.FromSlash(folder))
	real, err := filepath.EvalSymlinks(target)
	if err != nil {
		return "", fmt.Errorf("la cartella %q non c'è nel sito: creala prima dal file manager", folder)
	}
	info, err := os.Stat(real)
	if err != nil || !info.IsDir() || real != target {
		return "", fmt.Errorf("%q non è una cartella del sito, oppure è un collegamento", folder)
	}
	return target, nil
}

type sftpAccountInfo struct {
	Username    string  `json:"username"`
	Folder      string  `json:"folder"`
	Fingerprint *string `json:"fingerprint"`
	FTPS        bool    `json:"ftps"`
	Enabled     bool    `json:"enabled"`
	CreatedAt   string  `json:"createdAt"`
	Warning     *string `json:"warning"`
}

// SFTP elenca gli account di un sito.
func SFTP(request *protocol.Request) (any, error) {
	mu.Lock()
	defer mu.Unlock()
	r := readRecord(request.Operation.Payload.String("domain"))
	if r == nil {
		return nil, errNotFound
	}
	out := struct {
		Supported bool              `json:"supported"`
		Message   *string           `json:"message"`
		Port      *int              `json:"port"`
		Accounts  []sftpAccountInfo `json:"accounts"`
		FTPS      *ftpsInfo         `json:"ftps"`
	}{Accounts: []sftpAccountInfo{}}
	message := sshMissing(currentFrontend())
	if out.Supported = message == ""; !out.Supported {
		out.Message = &message
	} else {
		info := readFTPS()
		out.FTPS = &info
	}
	for _, account := range r.SFTP {
		info := sftpAccountInfo{Username: account.Username, Folder: account.Folder, FTPS: account.FTPS, Enabled: account.Enabled, CreatedAt: account.CreatedAt}
		if account.Key != "" {
			fingerprint := sshKey{Public: account.Key}.fingerprint()
			info.Fingerprint = &fingerprint
		}
		if out.Supported {
			port, warning := r.sftpWarning(account)
			if port > 0 {
				out.Port = &port
			}
			if warning != "" {
				info.Warning = &warning
			}
		}
		out.Accounts = append(out.Accounts, info)
	}
	return out, nil
}

func (r *record) sftpWarning(account sftpAccount) (port int, warning string) {
	settings, err := sshdSettings(account.Username)
	if err != nil {
		return 0, err.Error()
	}
	port, _ = strconv.Atoi(settings.first("port"))
	if !sftpActive(settings) {
		return port, "la configurazione di Nyra non è attiva nel server SSH: modifica e salva l'account per ripristinarla"
	}
	folder, err := r.sftpFolder(account.Folder)
	if err != nil {
		return port, err.Error()
	}
	shown, shownErr := os.Stat(filepath.Join(jailDir(account.Username), "www"))
	wanted, wantedErr := os.Stat(folder)
	if shownErr != nil || wantedErr != nil || !os.SameFile(shown, wanted) {
		return port, "la cartella non è collegata all'account: modificalo e salva per ripristinarla"
	}
	return port, settings.refuses(account.Username, sftpGroup)
}

func sftpActive(settings sshdOptions) bool {
	return settings.first("chrootdirectory") == jailDir("%u") && settings.first("forcecommand") == "internal-sftp" &&
		settings.first("authorizedkeysfile") == sftpKeysFile("%u")
}

// sftpAccess è come si entra; tutto vuoto significa "lascia com'è".
type sftpAccess struct {
	password string
	key      string
	private  *string // della chiave appena creata
}

func readSFTPAccess(payload protocol.Object) (sftpAccess, error) {
	var access sftpAccess
	password, public := payload.OptionalString("password"), payload.OptionalString("publicKey")
	generate := payload.Bool("generateKey", false)
	switch {
	case password != nil && (public != nil || generate) || public != nil && generate:
		return access, errors.New("scegli un solo modo per entrare: password o chiave")
	case password != nil:
		access.password = *password
	case public != nil:
		key, err := cleanPublicKey(*public)
		access.key = key
		return access, err
	case generate:
		key, private, err := newKeyPair()
		access.key, access.private = key, &private
		return access, err
	}
	return access, nil
}

type sftpResult struct {
	PrivateKey *string `json:"privateKey"`
}

func CreateSFTP(request *protocol.Request) (any, error) {
	mu.Lock()
	defer mu.Unlock()
	payload := request.Operation.Payload
	r := readRecord(payload.String("domain"))
	if r == nil {
		return nil, errNotFound
	}
	if message := sshMissing(currentFrontend()); message != "" {
		return nil, errors.New(message)
	}
	access, err := readSFTPAccess(payload)
	if err != nil {
		return nil, err
	}
	if access.password == "" && access.key == "" {
		return nil, errors.New("serve una password o una chiave")
	}
	account := sftpAccount{Username: payload.String("username"), Folder: payload.String("folder"), Key: access.key,
		FTPS: payload.Bool("ftps", false), Enabled: true, CreatedAt: time.Now().UTC().Format("2006-01-02T15:04:05.000Z")}
	if err := account.checkFTPS(); err != nil {
		return nil, err
	}
	if err := checkSFTPName(account.Username); err != nil {
		return nil, err
	}
	if _, err := r.sftpFolder(account.Folder); err != nil {
		return nil, err
	}
	if err := r.isolate(currentFrontend()); err != nil {
		return nil, err
	}
	// prima nell'elenco: se l'agent si ferma a metà l'account si vede e si può eliminare
	r.SFTP = append(r.SFTP, account)
	if err := r.saveSettings(); err != nil {
		return nil, err
	}
	if err := r.applySFTP(account, access.password); err != nil {
		if undo := account.remove(); undo != nil {
			return nil, errors.Join(err, undo)
		}
		r.SFTP = r.SFTP[:len(r.SFTP)-1]
		return nil, errors.Join(err, r.saveSettings())
	}
	return sftpResult{access.private}, nil
}

// UpdateSFTP chiude anche le sessioni dell'account: chi è dentro ha i permessi di prima.
func UpdateSFTP(request *protocol.Request) (any, error) {
	mu.Lock()
	defer mu.Unlock()
	payload := request.Operation.Payload
	r := readRecord(payload.String("domain"))
	if r == nil {
		return nil, errNotFound
	}
	if message := sshMissing(currentFrontend()); message != "" {
		return nil, errors.New(message)
	}
	index := r.sftpIndex(payload.String("username"))
	if index < 0 {
		return nil, errNoSFTPAccount
	}
	access, err := readSFTPAccess(payload)
	if err != nil {
		return nil, err
	}
	account := r.SFTP[index]
	account.FTPS = payload.Bool("ftps", false)
	if access.password != "" || access.key != "" {
		account.Key = access.key
	}
	if err := account.checkFTPS(); err != nil {
		return nil, err
	}
	if account.Enabled = payload.Bool("enabled", true); !account.Enabled {
		// sospendere deve riuscire anche se il resto non va
		if err := account.suspend(); err != nil {
			return nil, err
		}
	}
	account.Folder = payload.String("folder")
	if account.Enabled {
		if _, err := r.sftpFolder(account.Folder); err != nil {
			return nil, err
		}
	}
	r.SFTP[index] = account
	if err := r.saveSettings(); err != nil {
		return nil, err
	}
	if !account.Enabled {
		if access.password != "" {
			err = setPassword(account.Username, access.password)
		}
		return sftpResult{access.private}, errors.Join(err, account.writeKeys(), account.setFTPS())
	}
	if err := r.applySFTP(account, access.password); err != nil {
		r.SFTP[index].Enabled = false
		return nil, errors.Join(fmt.Errorf("l'account resta sospeso: %w", err), account.suspend(), r.saveSettings())
	}
	return sftpResult{access.private}, nil
}

func DeleteSFTP(request *protocol.Request) (any, error) {
	mu.Lock()
	defer mu.Unlock()
	r := readRecord(request.Operation.Payload.String("domain"))
	if r == nil {
		return nil, errNotFound
	}
	index := r.sftpIndex(request.Operation.Payload.String("username"))
	if index < 0 {
		return nil, errNoSFTPAccount
	}
	if err := r.SFTP[index].remove(); err != nil {
		return nil, err
	}
	r.SFTP = slices.Delete(r.SFTP, index, index+1)
	return nil, r.saveSettings()
}

var errNoSFTPAccount = errors.New("account SFTP non trovato")

func (r *record) sftpIndex(username string) int {
	return slices.IndexFunc(r.SFTP, func(a sftpAccount) bool { return a.Username == username })
}

// applySFTP si può ripetere: rimette a posto ciò che manca. L'accesso si apre
// solo alla fine, quando la gabbia è pronta.
func (r *record) applySFTP(account sftpAccount, password string) error {
	uid, gid, err := ids(r.User)
	if err != nil {
		return err
	}
	if err := errors.Join(ensureGroup(sshGroup), ensureGroup(sftpGroup)); err != nil {
		return err
	}
	if err := account.writeKeys(); err != nil {
		return err
	}
	if err := writeSSHDConf(); err != nil {
		return err
	}
	if _, err := user.Lookup(account.Username); err != nil {
		// nasce scaduto e senza password; uid e gid sono del sito. La home serve solo a
		// FTPS, che si chiude in ciò che viene prima di /./
		if err := command("useradd", "--system", "--non-unique", "--uid", strconv.Itoa(uid), "--gid", strconv.Itoa(gid),
			"--groups", sftpGroup, "--no-create-home", "--home-dir", jailDir(account.Username)+"/./www", "--shell", noShell, "--no-log-init",
			"--password", "*", "--expiredate", "1970-01-02", account.Username); err != nil {
			return err
		}
	} else if err := account.suspend(); err != nil {
		return err
	}
	if !account.ours() {
		return fmt.Errorf("l'utente %s non è un account SFTP di Nyra: non è stato toccato", account.Username)
	}
	if err := r.startSFTP(account); err != nil {
		return err
	}
	settings, err := sshdSettings(account.Username)
	if err != nil {
		return err
	}
	if !sftpActive(settings) {
		return errors.New("il server SSH ignora la configurazione di Nyra: controlla che /etc/ssh/sshd_config contenga " +
			"«Include /etc/ssh/sshd_config.d/*.conf» e che nessun altro file la sostituisca")
	}
	if account.Key != "" {
		if err := command("usermod", "--password", "*", account.Username); err != nil {
			return err
		}
	} else if password != "" {
		if err := setPassword(account.Username, password); err != nil {
			return err
		}
	}
	if err := account.setFTPS(); err != nil {
		return err
	}
	return command("usermod", "--expiredate", "", account.Username)
}

// setPassword la passa da stdin: tra gli argomenti la vedrebbero tutti.
func setPassword(username, password string) error {
	if _, stderr, err := system.Exec([]byte(username+":"+password+"\n"), "chpasswd"); err != nil {
		return fmt.Errorf("la password non è stata accettata: %s", detail(stderr, err))
	}
	return nil
}

func ensureGroup(name string) error {
	if _, err := user.LookupGroup(name); err == nil {
		return nil
	}
	return command("groupadd", "--system", name)
}

// ours evita di toccare un utente del server che avesse preso lo stesso nome.
func (a sftpAccount) ours() bool { return inGroup(a.Username, sftpGroup) }

func inGroup(username, group string) bool {
	account, err := user.Lookup(username)
	if err != nil {
		return false
	}
	groups, _ := account.GroupIds()
	found, err := user.LookupGroup(group)
	return err == nil && slices.Contains(groups, found.Gid)
}

// suspend fa scadere l'account, che vale per password e chiavi, e chiude le sessioni.
func (a sftpAccount) suspend() error {
	if !a.ours() {
		return nil
	}
	if err := command("usermod", "--expiredate", "1970-01-02", a.Username); err != nil {
		return err
	}
	return closeJailSessions(jailDir(a.Username))
}

// remove toglie l'account anche se è a metà. I file restano al sito.
func (a sftpAccount) remove() error {
	if err := a.suspend(); err != nil {
		return err
	}
	if exists(a.unit()) {
		if err := errors.Join(systemctl("disable", "--now", a.service()), remove(a.unit()), systemctl("daemon-reload")); err != nil {
			return err
		}
	}
	if a.ours() {
		// --force: senza, userdel si rifiuta se è attivo il PHP del sito, che ha lo stesso uid
		if err := command("userdel", "--force", a.Username); err != nil {
			return err
		}
	}
	if err := os.RemoveAll(sftpDir(a.Username)); err != nil {
		return err
	}
	return errors.Join(dropSSHDConf(), syncFTPS())
}

func (a sftpAccount) checkFTPS() error {
	if !a.FTPS {
		return nil
	}
	if a.Key != "" {
		return errors.New("FTPS funziona solo con una password")
	}
	if message, _ := ftpsMissing(); message != "" {
		return errors.New(message)
	}
	return nil
}

func (r *record) removeSFTP() error {
	for _, account := range r.SFTP {
		if err := account.remove(); err != nil {
			return err
		}
	}
	return nil
}

// writeKeys crea la cartella anche per chi usa la password: segna che l'account c'è.
func (a sftpAccount) writeKeys() error {
	if err := os.MkdirAll(sftpDir(a.Username), 0o755); err != nil {
		return err
	}
	if a.Key == "" {
		return remove(sftpKeysFile(a.Username))
	}
	return system.WriteAtomic(sftpKeysFile(a.Username), []byte("# Generato da Nyra: viene sovrascritto dal pannello.\n"+a.Key+"\n"), 0o644)
}

// startSFTP collega la cartella con un servizio, così torna a ogni avvio del server.
func (r *record) startSFTP(account sftpAccount) error {
	script := filepath.Join(system.Home(), "panel", "sftp", "sftp.sh")
	if err := system.WriteAtomic(script, []byte(strings.ReplaceAll(sftpScript, "\r\n", "\n")), 0o755); err != nil {
		return err
	}
	unit := fmt.Sprintf(`# Creato da Nyra: viene riscritto dal pannello.
[Unit]
Description=Account SFTP %[1]s di %[2]s (Nyra)
After=local-fs.target
Before=%[3]s
RequiresMountsFor=%[4]s

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=/bin/sh %[5]s up %[6]s %[7]s %[8]s
ExecStop=/bin/sh %[5]s down %[6]s

[Install]
WantedBy=multi-user.target
`, account.Username, r.Domain, sshdUnit, system.Home(), script, jailDir(account.Username), r.Root, account.Folder)
	previous, err := os.ReadFile(account.unit())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if string(previous) != unit {
		if err := system.WriteAtomic(account.unit(), []byte(unit), 0o644); err != nil {
			return err
		}
		if err := errors.Join(systemctl("daemon-reload"), systemctl("enable", account.service())); err != nil {
			return err
		}
	}
	if err := systemctl("restart", account.service()); err != nil {
		_, log, _ := system.Exec(nil, "journalctl", "--no-pager", "-o", "cat", "-n", "5", "-u", account.service())
		return fmt.Errorf("la cartella dell'account non si collega: %w\n%s", err, strings.TrimSpace(log))
	}
	return nil
}

// reconnectSFTP serve quando la cartella del sito è stata sostituita: gli account
// vedrebbero ancora quella vecchia.
func (r *record) reconnectSFTP() error {
	var failures []error
	for _, account := range r.SFTP {
		err := closeJailSessions(jailDir(account.Username))
		if err == nil {
			err = systemctl("restart", account.service())
		}
		if err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", account.Username, err))
		}
	}
	return errors.Join(failures...)
}
