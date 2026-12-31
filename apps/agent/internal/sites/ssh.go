package sites

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/crypto/ssh"

	"nyra/agent/internal/packages"
	"nyra/agent/internal/protocol"
	"nyra/agent/internal/stack"
	"nyra/agent/internal/system"
)

// Con almeno una chiave, l'utente di un sito può entrare in SSH e SFTP. sshd lo
// chiude (ChrootDirectory) in /nyra/jail/<utente>, dove ci sono i programmi del
// sistema in sola lettura, la cartella del sito e la sua home: gli altri siti
// e la configurazione del server non esistono. Vedi jail.sh.
//
// La configurazione vale solo per il gruppo sshGroup: chi amministra il server
// continua a entrare come prima. I file delle chiavi li legge solo quel blocco,
// quindi fuori dalla gabbia non aprono niente.

const (
	sshGroup  = "nyra-ssh"
	sshdConf  = "/etc/ssh/sshd_config.d/nyra-sites.conf"
	jailShell = "/bin/bash"
	noShell   = "/usr/sbin/nologin"
)

// sshdUnit è il servizio del server SSH, con un nome diverso su RHEL.
var sshdUnit = "ssh.service"

func init() {
	if packages.RHEL() {
		sshdUnit = "sshd.service"
	}
}

type sshKey struct {
	Name      string `json:"name"`
	Public    string `json:"publicKey"` // "tipo chiave", senza opzioni né commento
	CreatedAt string `json:"createdAt"`
}

type sshKeyInfo struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	Fingerprint string `json:"fingerprint"`
	CreatedAt   string `json:"createdAt"`
}

func (k sshKey) parse() (ssh.PublicKey, error) {
	key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(k.Public))
	return key, err
}

func (k sshKey) fingerprint() string {
	key, err := k.parse()
	if err != nil {
		return ""
	}
	return ssh.FingerprintSHA256(key)
}

// sshKeyTypes esclude DSA, che sshd non accetta più, e i certificati.
var sshKeyTypes = []string{
	ssh.KeyAlgoED25519, ssh.KeyAlgoRSA, ssh.KeyAlgoECDSA256, ssh.KeyAlgoECDSA384, ssh.KeyAlgoECDSA521,
	ssh.KeyAlgoSKED25519, ssh.KeyAlgoSKECDSA256,
}

// cleanPublicKey tiene solo tipo e chiave: in authorized_keys le opzioni
// possono cambiare ciò che la chiave permette.
func cleanPublicKey(text string) (string, error) {
	if strings.Contains(text, "PRIVATE KEY") {
		return "", errors.New("questa è la chiave privata: serve quella pubblica, nel file che finisce con .pub")
	}
	key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(text))
	if err != nil || !slices.Contains(sshKeyTypes, key.Type()) {
		return "", errors.New("la chiave pubblica non è valida: deve iniziare con ssh-ed25519, ecdsa-sha2-… o ssh-rsa")
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key))), nil
}

func newKeyPair() (public, private string, err error) {
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", "", err
	}
	key, err := ssh.NewPublicKey(publicKey)
	if err != nil {
		return "", "", err
	}
	block, err := ssh.MarshalPrivateKey(privateKey, "")
	if err != nil {
		return "", "", err
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key))), string(pem.EncodeToMemory(block)), nil
}

func sshdBinary() string { return firstExisting("NYRA_SSHD_BIN", "/usr/sbin/sshd") }

// sshMissing dice perché l'accesso SSH non si può usare, "" se si può.
func sshMissing(f frontend) string {
	switch {
	case runtime.GOOS != "linux" || stack.Simulated():
		return "l'accesso SSH ai siti è disponibile solo su Linux"
	case !f.managed:
		return "l'accesso SSH ai siti richiede l'nginx installato dall'App Store di Nyra: con quello di sistema i siti non hanno un utente proprio"
	case sshdBinary() == "":
		return "il server SSH non è installato: installa il pacchetto openssh-server"
	case !exists(jailShell):
		return "manca " + jailShell
	}
	return ""
}

// SSH dice se e come si entra nel sito.
func SSH(request *protocol.Request) (any, error) {
	mu.Lock()
	defer mu.Unlock()
	r := readRecord(request.Operation.Payload.String("domain"))
	if r == nil {
		return nil, errNotFound
	}
	out := struct {
		Supported bool         `json:"supported"`
		Message   *string      `json:"message"`
		Username  *string      `json:"username"`
		Port      *int         `json:"port"`
		Warning   *string      `json:"warning"`
		Keys      []sshKeyInfo `json:"keys"`
	}{Keys: []sshKeyInfo{}}
	for _, key := range r.SSHKeys {
		if parsed, err := key.parse(); err == nil {
			out.Keys = append(out.Keys, sshKeyInfo{key.Name, parsed.Type(), ssh.FingerprintSHA256(parsed), key.CreatedAt})
		}
	}
	if message := sshMissing(currentFrontend()); message != "" {
		out.Message = &message
		return out, nil
	}
	out.Supported = true
	if len(r.SSHKeys) == 0 {
		return out, nil
	}
	out.Username = &r.User
	settings, err := sshdSettings(r.User)
	if err != nil {
		warning := err.Error()
		out.Warning = &warning
		return out, nil
	}
	if port, err := strconv.Atoi(settings.first("port")); err == nil {
		out.Port = &port
	}
	if warning := r.sshWarning(settings); warning != "" {
		out.Warning = &warning
	}
	return out, nil
}

func (r *record) sshWarning(settings sshdOptions) string {
	if settings.first("chrootdirectory") != jailDir("%u") {
		return "la configurazione di Nyra non è attiva nel server SSH: aggiungi di nuovo una chiave per ripristinarla"
	}
	if err := systemctl("is-active", "--quiet", r.jailService()); err != nil {
		return "l'ambiente del sito non è pronto: controlla il servizio " + r.jailService()
	}
	return settings.refuses(r.User, sshGroup)
}

// refuses dice se chi amministra il server ha limitato chi può entrare, "" se no.
func (o sshdOptions) refuses(account, group string) string {
	if allowed := o["allowusers"]; len(allowed) > 0 && !slices.Contains(allowed, account) {
		return "sshd_config limita l'accesso con AllowUsers: aggiungi " + account
	}
	if allowed := o["allowgroups"]; len(allowed) > 0 && !slices.Contains(allowed, group) && !slices.Contains(allowed, account) {
		return "sshd_config limita l'accesso con AllowGroups: aggiungi " + group
	}
	return ""
}

func AddSSHKey(request *protocol.Request) (any, error) {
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
	var out struct {
		Fingerprint string  `json:"fingerprint"`
		PrivateKey  *string `json:"privateKey"`
	}
	key := sshKey{Name: payload.String("name"), CreatedAt: time.Now().UTC().Format("2006-01-02T15:04:05.000Z")}
	var err error
	if text := payload.OptionalString("publicKey"); text != nil {
		key.Public, err = cleanPublicKey(*text)
	} else {
		var private string
		key.Public, private, err = newKeyPair()
		out.PrivateKey = &private
	}
	if err != nil {
		return nil, err
	}
	out.Fingerprint = key.fingerprint()
	if slices.ContainsFunc(r.SSHKeys, func(other sshKey) bool { return other.Public == key.Public }) {
		return nil, errors.New("questa chiave c'è già")
	}
	// un sito creato con l'nginx di sistema non ha ancora il suo utente
	if err := r.isolate(currentFrontend()); err != nil {
		return nil, err
	}
	first := len(r.SSHKeys) == 0
	r.SSHKeys = append(r.SSHKeys, key)
	if err := r.enableSSH(); err != nil {
		if first {
			return nil, errors.Join(err, r.disableSSH())
		}
		r.SSHKeys = r.SSHKeys[:len(r.SSHKeys)-1]
		return nil, errors.Join(err, r.writeSSHKeys())
	}
	if err := r.saveSettings(); err != nil {
		return nil, err
	}
	return out, nil
}

// RemoveSSHKey chiude anche le sessioni: potrebbero essere di quella chiave.
func RemoveSSHKey(request *protocol.Request) (any, error) {
	mu.Lock()
	defer mu.Unlock()
	r := readRecord(request.Operation.Payload.String("domain"))
	if r == nil {
		return nil, errNotFound
	}
	fingerprint := request.Operation.Payload.String("fingerprint")
	count := len(r.SSHKeys)
	r.SSHKeys = slices.DeleteFunc(r.SSHKeys, func(key sshKey) bool { return key.fingerprint() == fingerprint })
	if len(r.SSHKeys) == count {
		return nil, errors.New("chiave non trovata")
	}
	if len(r.SSHKeys) == 0 {
		if err := r.disableSSH(); err != nil {
			return nil, err
		}
	} else {
		if err := r.writeSSHKeys(); err != nil {
			return nil, err
		}
		if err := r.closeSessions(); err != nil {
			return nil, err
		}
	}
	return nil, r.saveSettings()
}

func sshDir(account string) string { return filepath.Join(system.Home(), "panel", "ssh", account) }
func sshKeysFile(account string) string {
	return filepath.Join(sshDir(account), "authorized_keys")
}

func (r *record) writeSSHKeys() error {
	// sshd legge il file come l'utente del sito, che non deve poterlo cambiare
	if err := os.MkdirAll(sshDir(r.User), 0o755); err != nil {
		return err
	}
	lines := "# Generato da Nyra: viene sovrascritto dal pannello.\n"
	for _, key := range r.SSHKeys {
		lines += key.Public + "\n"
	}
	return system.WriteAtomic(sshKeysFile(r.User), []byte(lines), 0o644)
}

// enableSSH si può ripetere: rimette a posto ciò che manca.
func (r *record) enableSSH() error {
	if err := r.writeSSHKeys(); err != nil {
		return err
	}
	if err := r.syncCLI(); err != nil {
		return err
	}
	if err := r.startJail(); err != nil {
		return err
	}
	if err := ensureGroup(sshGroup); err != nil {
		return err
	}
	// prima la configurazione, poi l'utente: non deve mai poter entrare senza gabbia
	if err := writeSSHDConf(); err != nil {
		return err
	}
	// "*" è una password impossibile; "!" farebbe rifiutare anche le chiavi dove
	// sshd non usa PAM
	if err := command("usermod", "--append", "--groups", sshGroup, "--password", "*", "--shell", jailShell, r.User); err != nil {
		return err
	}
	settings, err := sshdSettings(r.User)
	if err != nil {
		return err
	}
	if settings.first("chrootdirectory") != jailDir("%u") || settings.first("authorizedkeysfile") != sshKeysFile("%u") {
		return errors.New("il server SSH ignora la configurazione di Nyra: controlla che /etc/ssh/sshd_config contenga " +
			"«Include /etc/ssh/sshd_config.d/*.conf» e che nessun altro file la sostituisca")
	}
	return nil
}

// disableSSH toglie tutto ciò che enableSSH ha messo, anche se era a metà.
func (r *record) disableSSH() error {
	if r.User == "" || !exists(sshDir(r.User)) {
		return nil
	}
	// senza chiavi non si entra più, qualunque cosa succeda dopo
	if err := remove(sshKeysFile(r.User)); err != nil {
		return err
	}
	if err := command("usermod", "--shell", noShell, r.User); err != nil {
		return err
	}
	if inGroup(r.User, sshGroup) {
		if err := command("gpasswd", "--delete", r.User, sshGroup); err != nil {
			return err
		}
	}
	if err := r.closeSessions(); err != nil {
		return err
	}
	if err := r.stopJail(); err != nil {
		return err
	}
	if err := os.RemoveAll(sshDir(r.User)); err != nil {
		return err
	}
	return dropSSHDConf()
}

// dropSSHDConf rimette sshd com'era quando nessun sito ha più un accesso.
func dropSSHDConf() error {
	if used, err := sshdConfUsed(); used || err != nil || !exists(sshdConf) {
		return err
	}
	return errors.Join(os.Remove(sshdConf), reloadSSHD())
}

// sshdConfUsed: nel dubbio la configurazione resta. Senza, gli account rimasti
// entrerebbero fuori dalla gabbia.
func sshdConfUsed() (bool, error) {
	if keys, err := filepath.Glob(sshKeysFile("*")); err != nil || len(keys) > 0 {
		return true, err
	}
	entries, err := os.ReadDir(filepath.Dir(sftpDir("*")))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return true, err
	}
	// ogni account ha la sua cartella; accanto c'è solo sftp.sh
	return slices.ContainsFunc(entries, fs.DirEntry.IsDir), nil
}

// closeSessions termina tutto ciò che gira dentro la gabbia. L'app e il PHP del
// sito, che hanno lo stesso utente, sono fuori e restano accesi.
func (r *record) closeSessions() error { return closeJailSessions(jailDir(r.User)) }

func closeJailSessions(jail string) error {
	for range 20 { // un processo può averne creati altri nel frattempo
		found := false
		entries, err := os.ReadDir("/proc")
		if err != nil {
			return err
		}
		for _, entry := range entries {
			pid, err := strconv.Atoi(entry.Name())
			if err != nil {
				continue
			}
			if root, err := os.Readlink("/proc/" + entry.Name() + "/root"); err == nil && root == jail {
				found = true
				if process, err := os.FindProcess(pid); err == nil {
					process.Signal(syscall.SIGKILL)
				}
			}
		}
		if !found {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return errors.New("alcune sessioni SSH del sito non si chiudono")
}

// ------------------------------------------------------------- server SSH

// sshdConfig: in AuthenticationMethods niente "any", che fino a OpenSSH 9.6 è un
// errore se un altro blocco Match imposta la stessa opzione. sshd -t non lo
// segnala: succede solo quando entra un utente del primo blocco.
func sshdConfig() string {
	return fmt.Sprintf(`# Creato da Nyra per l'accesso SSH ai siti: viene riscritto dal pannello.
# Vale solo per gli utenti dei siti, nel gruppo %[1]s.
Match Group %[1]s
    ChrootDirectory %[2]s
    AuthorizedKeysFile %[3]s
    AuthorizedKeysCommand none
    PubkeyAuthentication yes
    PasswordAuthentication no
    AuthenticationMethods publickey
    ForceCommand none
    DisableForwarding yes
    PermitTunnel no
    PermitUserRC no
# Account SFTP: solo file, con password o chiave.
Match Group %[4]s
    ChrootDirectory %[2]s
    AuthorizedKeysFile %[5]s
    AuthorizedKeysCommand none
    PubkeyAuthentication yes
    PasswordAuthentication yes
    KbdInteractiveAuthentication no
    PermitEmptyPasswords no
    AuthenticationMethods publickey password
    ForceCommand internal-sftp -d /www -u 022
    DisableForwarding yes
    PermitTunnel no
    PermitTTY no
    PermitUserRC no
Match all
`, sshGroup, jailDir("%u"), sshKeysFile("%u"), sftpGroup, sftpKeysFile("%u"))
}

// writeSSHDConf aggiunge il blocco dei siti alla configurazione di sshd. Un
// errore qui può chiudere fuori chi amministra il server: si controlla che la
// configurazione sia valida e che per root non cambi niente, altrimenti si torna
// indietro prima di ricaricare.
func writeSSHDConf() error {
	content := sshdConfig()
	previous, err := os.ReadFile(sshdConf)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	missing := err != nil
	if string(previous) == content {
		return nil
	}
	before, err := sshdDump("root")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(sshdConf), 0o755); err != nil {
		return err
	}
	if err := system.WriteAtomic(sshdConf, []byte(content), 0o644); err != nil {
		return err
	}
	after, err := sshdDump("root")
	if err == nil && after != before {
		err = errors.New("la configurazione per i siti cambierebbe anche quella degli altri utenti: non è stata applicata")
	}
	if err == nil {
		err = reloadSSHD()
	}
	if err == nil {
		return nil
	}
	if missing {
		return errors.Join(err, os.Remove(sshdConf))
	}
	return errors.Join(err, system.WriteAtomic(sshdConf, previous, 0o644))
}

// reloadSSHD non tocca le connessioni aperte. Dove sshd parte solo alla prima
// connessione può essere fermo: leggerà la configurazione all'avvio.
func reloadSSHD() error { return systemctl("try-reload-or-restart", sshdUnit) }

// sshdDump è la configurazione che sshd userebbe per un utente.
func sshdDump(account string) (string, error) {
	// sshd la vuole anche solo per leggere la configurazione, ma la crea il servizio
	if err := os.MkdirAll("/run/sshd", 0o755); err != nil {
		return "", err
	}
	stdout, stderr, err := system.Exec(nil, sshdBinary(), "-T", "-C", "user="+account+",host=localhost,addr=127.0.0.1,laddr=127.0.0.1,lport=22")
	if err != nil {
		return "", fmt.Errorf("la configurazione del server SSH non è valida: %s", detail(stderr, err))
	}
	return stdout, nil
}

// sshdOptions sono i valori di ogni opzione, con il nome in minuscolo.
type sshdOptions map[string][]string

func (o sshdOptions) first(name string) string {
	if len(o[name]) == 0 {
		return ""
	}
	return o[name][0]
}

func sshdSettings(account string) (sshdOptions, error) {
	dump, err := sshdDump(account)
	if err != nil {
		return nil, err
	}
	out := sshdOptions{}
	for line := range strings.Lines(dump) {
		if fields := strings.Fields(line); len(fields) > 1 {
			out[fields[0]] = append(out[fields[0]], fields[1:]...)
		}
	}
	return out, nil
}

func command(binary string, args ...string) error {
	if _, stderr, err := system.Exec(nil, binary, args...); err != nil {
		return fmt.Errorf("%s: %s", binary, detail(stderr, err))
	}
	return nil
}
