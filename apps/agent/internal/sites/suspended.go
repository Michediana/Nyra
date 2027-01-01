package sites

import (
	"bytes"
	"crypto/tls"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"nyra/agent/internal/system"
)

// Un sito sospeso non ha più il suo vhost tra quelli attivi: PHP, app e attività
// pianificate si fermano. Ai visitatori risponde questo file, uno per tutti i siti
// sospesi. Senza, riceverebbero un errore di connessione o, con l'nginx di sistema,
// un altro sito.

// suspendedFile viene dopo i siti ("_" segue "-"): se un dominio è anche l'alias di
// un sito attivo, nginx usa quello. Non può essere il nome di un sito, che ha "nyra-".
func suspendedFile(dir string) string { return filepath.Join(dir, "nyra_suspended.conf") }

// suspendedPage finisce tra apici nella configurazione: niente apici, "\" o "$".
const suspendedPage = `<!doctype html>
<html lang="it">
<head><meta charset="utf-8"><meta name="viewport" content="width=device-width"><meta name="robots" content="noindex"><title>Sito sospeso</title></head>
<body style="font-family: system-ui; margin: 20vh auto 0; max-width: 32rem; padding: 0 1rem; text-align: center">
<h1>Sito sospeso</h1>
<p>Questo sito al momento non è disponibile. Se ne sei il proprietario, contatta chi gestisce il server.</p>
</body>
</html>
`

// suspendedConf risponde 503, che ai motori di ricerca dice di riprovare invece di
// togliere le pagine. Il certificato si controlla: uno rovinato bloccherebbe nginx.
func suspendedConf(sites []*record) string {
	if len(sites) == 0 {
		return ""
	}
	var conf strings.Builder
	conf.WriteString("# Generato da Nyra: i siti sospesi. Viene sovrascritto.\n")
	for _, r := range sites {
		listen := "    listen 80;\n"
		if r.certificateReady() {
			if _, err := tls.LoadX509KeyPair(*r.SSL.CertPath, *r.SSL.KeyPath); err == nil {
				listen += fmt.Sprintf("    listen 443 ssl;\n    ssl_certificate %s;\n    ssl_certificate_key %s;\n", *r.SSL.CertPath, *r.SSL.KeyPath)
			}
		}
		fmt.Fprintf(&conf, `server {
%s    server_name %s;
    access_log off;
    default_type text/html;
    charset utf-8;
    add_header Retry-After 86400 always;
    add_header Cache-Control no-store always;
    return 503 '%s';
}
`, listen, strings.Join(append([]string{r.Domain}, r.Aliases...), " "), suspendedPage)
	}
	return conf.String()
}

// deleting è il sito che si sta eliminando: non è sospeso, e il suo certificato sta
// per sparire. Si usa con mu.
var deleting string

func suspended(dir string) []*record {
	out := []*record{}
	for _, r := range records() {
		if r.Domain != deleting && !exists(enabledLink(dir, r.Domain)) {
			out = append(out, r)
		}
	}
	return out
}

// syncSuspended allinea il file ai siti che ora sono sospesi.
func syncSuspended(nginx frontend) error {
	if nginx.dir == "" {
		return nil
	}
	file := suspendedFile(nginx.dir)
	conf := suspendedConf(suspended(nginx.dir))
	if conf == "" {
		return remove(file)
	}
	previous, err := os.ReadFile(file)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if bytes.Equal(previous, []byte(conf)) {
		return nil
	}
	if err := os.MkdirAll(nginx.dir, 0o755); err != nil {
		return err
	}
	return system.WriteAtomic(file, []byte(conf), 0o644)
}
