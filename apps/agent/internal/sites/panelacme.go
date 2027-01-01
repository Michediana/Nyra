package sites

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"nyra/agent/internal/firewall"
	"nyra/agent/internal/protocol"
	"nyra/agent/internal/system"
)

// Il certificato del dominio del pannello lo chiede il server, che però non può
// usare la porta 80. Qui si pubblica, per il tempo della verifica, la risposta che
// Let's Encrypt cerca lì: da nginx se c'è, altrimenti da un piccolo server.

const (
	challengePath    = "/.well-known/acme-challenge/"
	challengeComment = "Nyra: verifica del dominio del pannello"
	// challengeLife: se il server si ferma a metà si pulisce comunque
	challengeLife = 5 * time.Minute
)

// challenge è la verifica in corso; si usa con mu.
var challenge struct {
	files   []string // da togliere alla fine
	vhost   string
	server  *http.Server
	opened  bool
	expires *time.Timer
}

// PublishChallenge: dominio, token e risposta li controlla già lo schema.
func PublishChallenge(request *protocol.Request) (any, error) {
	payload := request.Operation.Payload
	domain, token, response := payload.String("domain"), payload.String("token"), payload.String("response")
	mu.Lock()
	defer mu.Unlock()
	if err := clearChallenge(); err != nil {
		return nil, err
	}
	err := publishChallenge(domain, token, response)
	if err == nil {
		err = challengeReady(domain, token, response)
	}
	if err != nil {
		return nil, errors.Join(err, clearChallenge())
	}
	challenge.expires = time.AfterFunc(challengeLife, func() {
		mu.Lock()
		defer mu.Unlock()
		if err := clearChallenge(); err != nil {
			log.Printf("panel domain check: %v", err)
		}
	})
	return nil, nil
}

func ClearChallenge(*protocol.Request) (any, error) {
	mu.Lock()
	defer mu.Unlock()
	return nil, clearChallenge()
}

func publishChallenge(domain, token, response string) error {
	nginx := currentFrontend()
	switch {
	case !portAnswers(80):
		listener, err := net.Listen("tcp", ":80")
		if err != nil {
			return fmt.Errorf("la porta 80 non si può usare: %w", err)
		}
		server := &http.Server{ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second, MaxHeaderBytes: 8 << 10,
			Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != challengePath+token {
					http.NotFound(w, r)
					return
				}
				io.WriteString(w, response)
			})}
		challenge.server = server
		go server.Serve(listener)

	case nginx.dir != "" && len(nginx.command) > 0:
		root := system.ACMERoot()
		served := false // un sito con quel dominio pubblica già le verifiche
		for _, r := range records() {
			if isEnabled(r.Domain) && slices.Contains(append([]string{r.Domain}, r.Aliases...), domain) {
				served, root = true, r.acmeRoot(nginx)
			}
		}
		if served && !nginx.managed {
			return errors.New("questo dominio è già di un sito: per il pannello usane un altro, per esempio pannello." + domain)
		}
		file := filepath.Join(root, filepath.FromSlash(challengePath), token)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			return err
		}
		challenge.files = append(challenge.files, file)
		if err := system.WriteAtomic(file, []byte(response), 0o644); err != nil {
			return err
		}
		if !served {
			challenge.vhost = challengeVhost(nginx)
			conf := fmt.Sprintf(`# Creato da Nyra per verificare il dominio del pannello: si toglie da solo.
server {
    listen 80;
    server_name %s;
    location ^~ %s {
        root %s;
    }
    location / {
        return 404;
    }
}
`, domain, challengePath, root)
			if err := system.WriteAtomic(challenge.vhost, []byte(conf), 0o644); err != nil {
				return err
			}
			if _, err := testAndReload(); err != nil {
				return err
			}
		}

	default:
		return errors.New("la porta 80 è usata da un programma che Nyra non gestisce: serve libera per verificare il dominio")
	}
	if len(firewall.Closed("80")) > 0 {
		challenge.opened = true
		return firewall.Open(challengeComment, "80")
	}
	return nil
}

func challengeVhost(nginx frontend) string { return filepath.Join(nginx.dir, "nyra-panel-acme.conf") }

// challengeReady aspetta che la risposta si legga davvero: nginx applica la nuova
// configurazione un attimo dopo, e Let's Encrypt limita le verifiche fallite.
func challengeReady(domain, token, response string) error {
	client := &http.Client{Timeout: 2 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	last := ""
	for range 25 {
		request, err := http.NewRequest("GET", "http://127.0.0.1"+challengePath+token, nil)
		if err != nil {
			return err
		}
		request.Host = domain
		if answer, err := client.Do(request); err != nil {
			last = err.Error()
		} else {
			content, _ := io.ReadAll(io.LimitReader(answer.Body, 4096))
			answer.Body.Close()
			if answer.StatusCode == http.StatusOK && strings.TrimSpace(string(content)) == response {
				return nil
			}
			last = answer.Status
		}
		time.Sleep(200 * time.Millisecond)
	}
	return errors.New("la risposta di verifica non si legge sulla porta 80: " + last)
}

// clearChallenge si può ripetere. Va chiamata con mu preso.
func clearChallenge() (err error) {
	if challenge.expires != nil {
		challenge.expires.Stop()
		challenge.expires = nil
	}
	if challenge.server != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		if challenge.server.Shutdown(ctx) != nil {
			challenge.server.Close()
		}
		cancel()
		challenge.server = nil
	}
	for _, file := range challenge.files {
		err = errors.Join(err, remove(file))
	}
	challenge.files = nil
	if challenge.vhost != "" {
		err = errors.Join(err, remove(challenge.vhost))
		challenge.vhost = ""
		_, reloadErr := testAndReload()
		err = errors.Join(err, reloadErr)
	}
	if challenge.opened {
		challenge.opened = false
		err = errors.Join(err, firewall.Close(challengeComment))
	}
	return err
}

// dropOldChallenge toglie ciò che ha lasciato un agent interrotto durante una verifica.
func dropOldChallenge() {
	mu.Lock()
	defer mu.Unlock()
	if nginx := currentFrontend(); nginx.dir != "" && exists(challengeVhost(nginx)) {
		challenge.vhost = challengeVhost(nginx)
	}
	challenge.opened = true
	if err := clearChallenge(); err != nil {
		log.Printf("panel domain check: %v", err)
	}
}
