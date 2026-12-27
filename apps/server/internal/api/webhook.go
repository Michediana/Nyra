package api

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"net/url"
	"strings"

	"nyra/server/internal/agentclient"
)

// maxWebhookBody: oltre non si legge quale ramo è cambiato, ma il webhook vale lo stesso.
const maxWebhookBody = 5 << 20

// gitWebhook riceve gli avvisi di push da GitHub, GitLab, Bitbucket, Gitea e
// simili, o da un semplice "curl -X POST". L'indirizzo contiene un segreto:
// non va mai scritto nei log.
func (s *server) gitWebhook(w http.ResponseWriter, r *http.Request) {
	provider, event := webhookEvent(r.Header)
	refs := []string{}
	if event == "push" {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxWebhookBody))
		if tooLarge := (*http.MaxBytesError)(nil); err != nil && !errors.As(err, &tooLarge) {
			return
		} else if err == nil {
			refs = webhookRefs(r.Header.Get("Content-Type"), body)
		}
	}
	result, err := agentclient.Send(r.Context(),
		agentclient.Identity{UserID: "webhook", Username: "webhook", Role: "viewer"}, "site.git.webhook",
		map[string]any{"token": r.PathValue("token"), "event": event, "provider": provider, "refs": refs})
	var refused *agentclient.OperationError
	switch {
	case err == nil:
		reply(w, result)
	case errors.As(err, &refused):
		fail(w, http.StatusNotFound, "webhook non trovato")
	case r.Context().Err() != nil:
	default:
		log.Printf("webhook git: agent: %v", err)
		fail(w, http.StatusBadGateway, "il system agent non risponde")
	}
}

// webhookEvent dice chi manda la notifica e se è un push, una prova o altro.
func webhookEvent(header http.Header) (provider, event string) {
	provider = "altro"
	name := ""
	for _, item := range [][2]string{
		// Gitea e simili mandano anche l'intestazione di GitHub: vanno prima
		{"X-Forgejo-Event", "Forgejo"}, {"X-Gitea-Event", "Gitea"}, {"X-Gogs-Event", "Gogs"},
		{"X-GitHub-Event", "GitHub"}, {"X-Gitlab-Event", "GitLab"}, {"X-Event-Key", "Bitbucket"},
	} {
		if name = strings.ToLower(header.Get(item[0])); name != "" {
			provider = item[1]
			break
		}
	}
	switch {
	case name == "", strings.Contains(name, "push"):
		return provider, "push"
	case strings.Contains(name, "ping"):
		return provider, "ping"
	}
	return provider, "other"
}

// webhookRefs legge i rami e i tag aggiornati, in forma intera. Nessuno se il
// formato non è conosciuto.
func webhookRefs(contentType string, body []byte) []string {
	if kind, _, _ := mime.ParseMediaType(contentType); kind == "application/x-www-form-urlencoded" {
		form, err := url.ParseQuery(string(body))
		if err != nil {
			return []string{}
		}
		body = []byte(form.Get("payload"))
	}
	var payload struct {
		Ref  string `json:"ref"` // GitHub, GitLab, Gitea
		Push struct {
			Changes []struct {
				New struct {
					Type string `json:"type"`
					Name string `json:"name"`
				} `json:"new"`
			} `json:"changes"`
		} `json:"push"` // Bitbucket
		Resource struct {
			RefUpdates []struct {
				Name string `json:"name"`
			} `json:"refUpdates"`
		} `json:"resource"` // Azure DevOps
	}
	refs := []string{}
	if json.Unmarshal(body, &payload) != nil {
		return refs
	}
	add := func(ref string) {
		if strings.HasPrefix(ref, "refs/") && len(ref) <= 512 && len(refs) < 100 {
			refs = append(refs, ref)
		}
	}
	add(payload.Ref)
	for _, change := range payload.Push.Changes {
		switch change.New.Type {
		case "branch":
			add("refs/heads/" + change.New.Name)
		case "tag":
			add("refs/tags/" + change.New.Name)
		}
	}
	for _, update := range payload.Resource.RefUpdates {
		add(update.Name)
	}
	return refs
}
