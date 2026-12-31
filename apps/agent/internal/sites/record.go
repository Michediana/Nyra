package sites

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"nyra/agent/internal/protocol"
	"nyra/agent/internal/system"
)

type sslSettings struct {
	Mode             string  `json:"mode"`
	CertPath         *string `json:"certPath"`
	KeyPath          *string `json:"keyPath"`
	RedirectHTTP     bool    `json:"redirectHttp"`
	LetsencryptEmail *string `json:"letsencryptEmail"`
}

// record è il contenuto di site.json.
type record struct {
	Domain       string           `json:"domain"`
	Aliases      []string         `json:"aliases"`
	Kind         string           `json:"kind"`
	PHPVersion   *string          `json:"phpVersion"`
	ProxyPort    *int             `json:"proxyPort"` // per i siti Node.js la assegna Nyra
	NodeVersion  *string          `json:"nodeVersion"`
	StartCommand *string          `json:"startCommand"`
	Engine       string           `json:"engine"`
	PublicDir    string           `json:"publicDir"` // sottocartella di Root esposta sul web
	Rewrite      string           `json:"rewrite"`
	ApachePort   *int             `json:"apachePort,omitempty"` // dell'Apache del solo sito
	Worker       string           `json:"worker"`               // vedi workers, solo con FrankenPHP
	SSL          *sslSettings     `json:"ssl"`
	Root         string           `json:"root"`
	User         string           `json:"user,omitempty"` // vuoto con l'nginx di sistema
	Databases    []database       `json:"databases"`
	SSHKeys      []sshKey         `json:"sshKeys,omitempty"`
	SFTP         []sftpAccount    `json:"sftp,omitempty"`
	PHP          *phpSettings     `json:"php,omitempty"`
	WAF          *wafSettings     `json:"waf,omitempty"`
	Cache        bool             `json:"cache,omitempty"` // delle pagine, in OpenLiteSpeed o in nginx
	BrowserCache bool             `json:"browserCache,omitempty"`
	CacheRules   *cacheRules      `json:"cacheRules,omitempty"`
	WordPress    *wpSettings      `json:"wordpress,omitempty"` // solo per i siti PHP
	App          *appSettings     `json:"app,omitempty"`       // solo per i siti Node.js
	Laravel      *laravelSettings `json:"laravel,omitempty"`   // solo per i siti PHP
	CreatedAt    string           `json:"createdAt"`
}

// isProxy: nginx passa le richieste dritte alla porta dell'app.
func (r *record) isProxy() bool { return r.Kind == "proxy" || r.Kind == "node" }

// docRoot è la cartella esposta sul web.
func (r *record) docRoot() string { return filepath.Join(r.Root, filepath.FromSlash(r.PublicDir)) }

// checkPublicDir: può essere un collegamento, come in "current/public", ma non
// uscire dal sito. Il proprietario del sito potrebbe cambiarlo dopo: a quello
// pensano i web server, qui si danno solo messaggi chiari.
func (r *record) checkPublicDir() error {
	if r.PublicDir == "" {
		return nil
	}
	info, err := os.Stat(r.docRoot())
	if err != nil || !info.IsDir() {
		return fmt.Errorf("la cartella pubblica %q non c'è nel sito: creala o carica prima i file", r.PublicDir)
	}
	root, err := filepath.EvalSymlinks(r.Root)
	if err != nil {
		return err
	}
	dir, err := filepath.EvalSymlinks(r.docRoot())
	if err != nil {
		return err
	}
	if !strings.HasPrefix(dir, root+string(filepath.Separator)) {
		return fmt.Errorf("la cartella pubblica %q porta fuori dal sito", r.PublicDir)
	}
	return nil
}

func (r *record) applyDefaults() {
	if r.Aliases == nil {
		r.Aliases = []string{}
	}
	if r.Databases == nil {
		r.Databases = []database{}
	}
	if r.Engine == "" || r.isProxy() {
		r.Engine = "nginx"
	}
	if r.isProxy() {
		r.PublicDir = ""
	}
	if r.Engine == "frankenphp" && r.Kind != "php" { // esegue solo PHP
		r.Engine = "nginx"
	}
	if workers[r.Worker] == "" || !r.usesFrankenPHP() {
		r.Worker = "none"
	}
	if !slices.Contains(rewrites[r.Kind], r.Rewrite) {
		r.Rewrite = "default"
	}
	if r.SSL == nil {
		r.SSL = &sslSettings{Mode: "none", RedirectHTTP: true}
	}
}

// parseSettings legge il payload già validato, applicando i default di Zod
// (che lo schema generato non applica).
func parseSettings(payload protocol.Object) (*record, error) {
	r := &record{
		Domain:       payload.String("domain"),
		Aliases:      payload.Strings("aliases"),
		Kind:         payload.String("kind"),
		PHPVersion:   payload.OptionalString("phpVersion"),
		ProxyPort:    payload.OptionalInt("proxyPort"),
		NodeVersion:  payload.OptionalString("nodeVersion"),
		StartCommand: payload.OptionalString("startCommand"),
	}
	if id := payload.OptionalString("engine"); id != nil {
		r.Engine = *id
	}
	if dir := payload.OptionalString("publicDir"); dir != nil {
		r.PublicDir = *dir
	}
	if rewrite := payload.OptionalString("rewrite"); rewrite != nil {
		r.Rewrite = *rewrite
	}
	if worker := payload.OptionalString("worker"); worker != nil {
		r.Worker = *worker
	}
	if ssl, ok := payload.Object("ssl"); ok {
		r.SSL = &sslSettings{
			Mode:             "none",
			RedirectHTTP:     ssl.Bool("redirectHttp", true),
			LetsencryptEmail: ssl.OptionalString("letsencryptEmail"),
		}
		if mode := ssl.OptionalString("mode"); mode != nil {
			r.SSL.Mode = *mode
		}
		// il client può indicare i percorsi solo con SSL manuale: gli altri li
		// decide l'agent
		if r.SSL.Mode == "manual" {
			r.SSL.CertPath = ssl.OptionalString("certPath")
			r.SSL.KeyPath = ssl.OptionalString("keyPath")
			for _, path := range []*string{r.SSL.CertPath, r.SSL.KeyPath} {
				if err := checkCertificatePath(*path); err != nil {
					return nil, err
				}
			}
		}
	}
	r.applyDefaults()
	return r, nil
}

// safeConfPath esclude tutto ciò che ha un significato per nginx: il percorso
// finisce nella configurazione e un ";" vi aggiungerebbe direttive.
var safeConfPath = regexp.MustCompile("^[^\\x00-\\x20\\x7f\"'\\\\;{}$#]+$")

func checkCertificatePath(path string) error {
	if !filepath.IsAbs(path) || !safeConfPath.MatchString(path) {
		return errors.New("percorso del certificato non valido: deve essere assoluto e senza spazi o caratteri speciali")
	}
	if !exists(path) {
		return fmt.Errorf("file del certificato non trovato: %s", path)
	}
	return nil
}

// certificateReady: il vhost espone la 443 solo se i file esistono davvero,
// altrimenti nginx -t fallirebbe.
func (r *record) certificateReady() bool {
	ssl := r.SSL
	return ssl.Mode != "none" && ssl.CertPath != nil && ssl.KeyPath != nil &&
		exists(*ssl.CertPath) && exists(*ssl.KeyPath)
}

func letsencryptDir() string {
	return system.DataDir("NYRA_LETSENCRYPT_DIR", "/etc/letsencrypt", "letsencrypt")
}

func siteDir(domain string) string  { return filepath.Join(system.SitesRoot(), domain) }
func siteFile(domain string) string { return filepath.Join(siteDir(domain), "site.json") }
func confFile(domain string) string { return filepath.Join(siteDir(domain), "nginx.conf") }

// readRecord restituisce nil se il sito non esiste o il file non è leggibile.
func readRecord(domain string) *record {
	content, err := os.ReadFile(siteFile(domain))
	if err != nil {
		return nil
	}
	var r record
	if json.Unmarshal(content, &r) != nil || r.Domain != domain {
		return nil
	}
	r.applyDefaults()
	return &r
}

// records sono tutti i siti, in ordine alfabetico.
func records() []*record {
	entries, _ := os.ReadDir(system.SitesRoot())
	out := []*record{}
	for _, entry := range entries {
		if r := readRecord(entry.Name()); r != nil {
			out = append(out, r)
		}
	}
	return out
}

func (r *record) save() error {
	if err := r.ensureSelfSigned(time.Now()); err != nil {
		return err
	}
	conf, err := r.nginxConf()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(siteDir(r.Domain), "logs"), 0o755); err != nil {
		return err
	}
	if err := r.saveSettings(); err != nil {
		return err
	}
	return system.WriteAtomic(confFile(r.Domain), []byte(conf), 0o644)
}

// saveSettings scrive solo site.json: basta per ciò che nginx non usa.
func (r *record) saveSettings() error {
	content, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	return system.WriteAtomic(siteFile(r.Domain), content, 0o644)
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
