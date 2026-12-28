package sites

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"nyra/agent/internal/firewall"
	"nyra/agent/internal/jobs"
	"nyra/agent/internal/protocol"
	"nyra/agent/internal/system"
)

// FTPS è un secondo modo di entrare per gli account SFTP con password, per i
// programmi che non hanno SFTP: stesso utente, stessa gabbia. FTP in chiaro non
// c'è: senza TLS il server rifiuta anche il nome utente.
//
// Il server è vsftpd, dai pacchetti del sistema, con configurazione, servizio e
// regole PAM di Nyra. È acceso solo se almeno un account è nel gruppo ftpsGroup.

const (
	ftpsGroup   = "nyra-ftps"
	ftpsPort    = 21
	ftpsPassive = "30000:30099" // sotto le porte che il sistema dà alle connessioni in uscita
	ftpsService = "nyra-ftps.service"
	ftpsUnit    = "/etc/systemd/system/" + ftpsService
	ftpsPAM     = "/etc/pam.d/nyra-ftps"
	vsftpd      = "/usr/sbin/vsftpd"
	vsftpdUnit  = "vsftpd.service" // quello del pacchetto: accetterebbe FTP in chiaro
	ftpsComment = "Nyra: FTPS"
)

func ftpsFile(name string) string { return filepath.Join(system.Home(), "panel", "ftps", name) }

// ftpsMissing dice perché FTPS non si può usare, "" se si può.
func ftpsMissing() (message string, installable bool) {
	if exists(vsftpd) {
		return "", false
	}
	return "il server FTPS non è installato", exists("/usr/bin/apt-get")
}

// InstallFTPS maschera prima il servizio del pacchetto, che altrimenti partirebbe
// da solo e accetterebbe FTP in chiaro.
func InstallFTPS(*protocol.Request) (any, error) {
	if message := sshMissing(currentFrontend()); message != "" {
		return nil, errors.New(message)
	}
	message, installable := ftpsMissing()
	if !installable {
		if message == "" {
			message = "il server FTPS è già installato"
		}
		return nil, errors.New(message)
	}
	return start(runner.Start(jobMeta{Kind: "ftps.install"}, []jobs.Step{
		{Label: "apt-get update", Binary: "apt-get", Args: []string{"update"}, AllowFailure: true},
		{Label: "systemctl mask vsftpd", Binary: "systemctl", Args: []string{"mask", vsftpdUnit}},
		{Label: "apt-get install vsftpd", Binary: "apt-get", Args: []string{"-o", "DPkg::Lock::Timeout=300",
			"install", "-y", "--no-install-recommends", "vsftpd"}},
	}, nil))
}

// setFTPS dà o toglie FTPS a un account, che in quel momento è sospeso.
func (a sftpAccount) setFTPS() error {
	member := inGroup(a.Username, ftpsGroup)
	switch {
	case a.FTPS && !member:
		if err := errors.Join(ensureGroup(ftpsGroup), command("gpasswd", "--add", a.Username, ftpsGroup)); err != nil {
			return err
		}
	case !a.FTPS && member:
		if err := command("gpasswd", "--delete", a.Username, ftpsGroup); err != nil {
			return err
		}
	}
	return syncFTPS()
}

// ftpsUsed: conta il gruppo, che è ciò che fa entrare.
func ftpsUsed() (bool, error) {
	content, err := os.ReadFile("/etc/group")
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return groupHasMembers(string(content), ftpsGroup), err
}

func groupHasMembers(content, group string) bool {
	for line := range strings.Lines(content) {
		if fields := strings.Split(strings.TrimSpace(line), ":"); len(fields) == 4 && fields[0] == group {
			return fields[3] != ""
		}
	}
	return false
}

// syncFTPS accende, aggiorna o spegne il server. Si può ripetere; riavvia, e
// quindi chiude le connessioni, solo se la configurazione è cambiata.
func syncFTPS() error {
	used, err := ftpsUsed()
	if err != nil {
		return err
	}
	if !used {
		return stopFTPS()
	}
	if message, _ := ftpsMissing(); message != "" {
		return errors.New(message)
	}
	if err := ensureFTPSCertificate(); err != nil {
		return err
	}
	fresh := !exists(ftpsUnit)
	if fresh {
		if portAnswers(ftpsPort) {
			return fmt.Errorf("la porta %d è già usata da un altro server FTP: fermalo prima", ftpsPort)
		}
		if err := firewall.Open(ftpsComment, fmt.Sprint(ftpsPort), ftpsPassive); err != nil {
			return err
		}
	}
	_, certificate, key := ftpsCertificate()
	changed := false
	for _, file := range []struct{ name, content string }{
		{ftpsPAM, ftpsPAMRules}, {ftpsFile("vsftpd.conf"), ftpsConf(certificate, key, exists("/proc/net/if_inet6"))}, {ftpsUnit, ftpsUnitText()},
	} {
		if previous, err := os.ReadFile(file.name); err == nil && string(previous) == file.content {
			continue
		}
		changed = true
		if err := system.WriteAtomic(file.name, []byte(file.content), 0o644); err != nil {
			return err
		}
	}
	if changed {
		if err := errors.Join(systemctl("daemon-reload"), systemctl("enable", ftpsService), systemctl("restart", ftpsService)); err != nil {
			return ftpsFailure(fresh, err)
		}
	} else if systemctl("is-active", ftpsService) != nil {
		if err := systemctl("restart", ftpsService); err != nil {
			return ftpsFailure(fresh, err)
		}
	}
	for range 50 {
		if portAnswers(ftpsPort) {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return ftpsFailure(fresh, errors.New("non risponde"))
}

func ftpsFailure(fresh bool, err error) error {
	log := ""
	if out, _, logErr := system.Exec(nil, "journalctl", "--no-pager", "-o", "cat", "-n", "5", "-u", ftpsService); logErr == nil {
		log = strings.TrimSpace(out)
	}
	err = fmt.Errorf("il server FTPS non parte: %w\n%s", err, log)
	if fresh { // così il prossimo tentativo riparte da capo
		err = errors.Join(err, stopFTPS())
	}
	return err
}

func stopFTPS() error {
	if !exists(ftpsUnit) {
		return nil
	}
	return errors.Join(systemctl("disable", "--now", ftpsService), remove(ftpsUnit), systemctl("daemon-reload"),
		remove(ftpsPAM), remove(ftpsFile("vsftpd.conf")), firewall.Close(ftpsComment))
}

func portAnswers(port int) bool {
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), time.Second)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

// Il gruppo è controllato qui: vsftpd da solo farebbe entrare ogni utente del
// server. La scadenza, con cui si sospende un account, la guarda pam_unix.
const ftpsPAMRules = `# Creato da Nyra: viene riscritto dal pannello.
auth     requisite  pam_succeed_if.so quiet user ingroup ` + ftpsGroup + `
auth     required   pam_unix.so
account  requisite  pam_succeed_if.so quiet user ingroup ` + ftpsGroup + `
account  required   pam_unix.so
session  required   pam_permit.so
`

// ftpsConf: vsftpd non accetta spazi attorno a "=". I certificati li rilegge a
// ogni connessione, quindi un rinnovo vale subito.
func ftpsConf(certificate, key string, ipv6 bool) string {
	listen := "listen=YES"
	if ipv6 { // vale anche per IPv4
		listen = "listen=NO\nlisten_ipv6=YES"
	}
	low, high, _ := strings.Cut(ftpsPassive, ":")
	return fmt.Sprintf(`# Creato da Nyra: viene riscritto dal pannello.
background=NO
%s
listen_port=%d
pam_service_name=nyra-ftps
anonymous_enable=NO
local_enable=YES
write_enable=YES
local_umask=022
file_open_mode=0666
force_dot_files=YES
chroot_local_user=YES
passwd_chroot_enable=YES
secure_chroot_dir=/run/nyra-ftps
ssl_enable=YES
allow_anon_ssl=NO
force_local_logins_ssl=YES
force_local_data_ssl=YES
ssl_sslv2=NO
ssl_sslv3=NO
ssl_tlsv1=NO
ssl_ciphers=HIGH
# molti client non riusano la sessione TLS; i dati si accettano comunque solo
# dall'indirizzo di chi ha fatto l'accesso
require_ssl_reuse=NO
rsa_cert_file=%s
rsa_private_key_file=%s
port_enable=NO
pasv_enable=YES
pasv_min_port=%s
pasv_max_port=%s
max_clients=100
max_per_ip=20
max_login_fails=3
ftpd_banner=Server FTPS: serve una connessione TLS.
xferlog_enable=YES
syslog_enable=YES
`, listen, ftpsPort, certificate, key, low, high)
}

func ftpsUnitText() string {
	return fmt.Sprintf(`# Creato da Nyra: viene riscritto dal pannello.
[Unit]
Description=Server FTPS (Nyra)
After=network.target

[Service]
ExecStart=%s %s
RuntimeDirectory=nyra-ftps
RuntimeDirectoryMode=0755
Restart=on-failure
RestartSec=5

[Install]
WantedBy=multi-user.target
`, vsftpd, ftpsFile("vsftpd.conf"))
}

// ---------------------------------------------------------------- certificato

type ftpsSettings struct {
	// Certificate è il sito di cui si usa il certificato, vuoto per quello di Nyra
	Certificate string `json:"certificate"`
}

func readFTPSSettings() (out ftpsSettings) {
	if content, err := os.ReadFile(ftpsFile("settings.json")); err == nil {
		json.Unmarshal(content, &out)
	}
	return out
}

// ftpsCertificate dice quale si usa. Se il sito scelto non ne ha più uno si torna
// a quello di Nyra: senza, il server non farebbe entrare nessuno.
func ftpsCertificate() (domain, certificate, key string) {
	if domain := readFTPSSettings().Certificate; domain != "" {
		if r := readRecord(domain); r != nil && r.certificateReady() {
			return domain, *r.SSL.CertPath, *r.SSL.KeyPath
		}
	}
	return "", ftpsFile("cert.pem"), ftpsFile("key.pem")
}

func SetFTPSCertificate(request *protocol.Request) (any, error) {
	mu.Lock()
	defer mu.Unlock()
	domain := ""
	if chosen := request.Operation.Payload.OptionalString("domain"); chosen != nil {
		domain = *chosen
		r := readRecord(domain)
		if r == nil {
			return nil, errNotFound
		}
		if !r.certificateReady() {
			return nil, errors.New("il sito non ha un certificato")
		}
	}
	content, err := json.Marshal(ftpsSettings{domain})
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(ftpsFile("")), 0o755); err != nil {
		return nil, err
	}
	if err := system.WriteAtomic(ftpsFile("settings.json"), content, 0o644); err != nil {
		return nil, err
	}
	return nil, syncFTPS()
}

// ensureFTPSCertificate ne crea uno firmato da sé: il client chiede conferma la
// prima volta, e l'impronta nel pannello serve a controllarlo.
func ensureFTPSCertificate() error {
	if err := os.MkdirAll(filepath.Dir(ftpsFile("cert.pem")), 0o755); err != nil {
		return err
	}
	if exists(ftpsFile("cert.pem")) && exists(ftpsFile("key.pem")) {
		return nil
	}
	private, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		return err
	}
	name, _ := os.Hostname()
	template := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "Nyra FTPS " + name},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(10, 0, 0),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, BasicConstraintsValid: true}
	certificate, err := x509.CreateCertificate(rand.Reader, template, template, &private.PublicKey, private)
	if err != nil {
		return err
	}
	key, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		return err
	}
	return errors.Join(
		system.WriteAtomic(ftpsFile("key.pem"), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key}), 0o600),
		system.WriteAtomic(ftpsFile("cert.pem"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certificate}), 0o644))
}

// fingerprintOf è l'impronta come la mostrano i client.
func fingerprintOf(name string) string {
	content, err := os.ReadFile(name)
	if err != nil {
		return ""
	}
	block, _ := pem.Decode(content)
	if block == nil {
		return ""
	}
	sum := sha256.Sum256(block.Bytes)
	parts := make([]string, len(sum))
	for i, b := range sum {
		parts[i] = fmt.Sprintf("%02x", b)
	}
	return strings.Join(parts, ":")
}

// -------------------------------------------------------------------- lettura

type ftpsInfo struct {
	Installed   bool    `json:"installed"`
	Installable bool    `json:"installable"`
	Active      bool    `json:"active"`
	Port        int     `json:"port"`
	Passive     string  `json:"passive"`
	Certificate *string `json:"certificate"` // dominio del sito che lo dà, null se è di Nyra
	Fingerprint *string `json:"fingerprint"`
	Warning     *string `json:"warning"`
}

func readFTPS() ftpsInfo {
	message, installable := ftpsMissing()
	out := ftpsInfo{Installed: message == "", Installable: installable, Port: ftpsPort, Passive: strings.Replace(ftpsPassive, ":", "-", 1)}
	out.Active = exists(ftpsUnit)
	domain, certificate, _ := ftpsCertificate()
	if domain != "" {
		out.Certificate = &domain
	}
	if fingerprint := fingerprintOf(certificate); fingerprint != "" {
		out.Fingerprint = &fingerprint
	}
	if !out.Active {
		return out
	}
	warning := ""
	if err := systemctl("is-active", ftpsService); err != nil {
		warning = "il server FTPS è fermo: modifica e salva un account per riavviarlo"
	} else if closed := firewall.Closed(fmt.Sprint(ftpsPort), ftpsPassive); len(closed) > 0 {
		warning = "il firewall blocca le porte di FTPS (" + strings.Join(closed, ", ") + "): aprile dalla pagina Firewall"
	}
	if warning != "" {
		out.Warning = &warning
	}
	return out
}
