package api

import (
	"fmt"
	"strings"
	"testing"
)

func TestGitWebhook(t *testing.T) {
	var last agentRequest
	fakeAgent(t, func(r agentRequest) map[string]any {
		last = r
		switch r.Operation.Payload["token"] {
		case "BUONO":
			return map[string]any{"ok": true, "result": map[string]any{"message": "deploy avviato"}}
		case "a b": // fuori dallo schema
			return map[string]any{"id": "unknown", "ok": false, "error": "invalid request"}
		}
		return map[string]any{"ok": false, "error": "webhook non trovato"}
	})
	c, _ := start(t)
	for name, item := range map[string]struct {
		body    string
		headers []string
		event   string
		want    string // provider e rami
	}{
		"github":      {`{"ref":"refs/heads/main"}`, []string{"X-GitHub-Event", "push", "Content-Type", "application/json"}, "push", "GitHub [refs/heads/main]"},
		"github form": {`payload=%7B%22ref%22%3A%22refs%2Fheads%2Fmain%22%7D`, []string{"X-GitHub-Event", "push", "Content-Type", "application/x-www-form-urlencoded"}, "push", "GitHub [refs/heads/main]"},
		"github ping": {`{"zen":"x"}`, []string{"X-GitHub-Event", "ping"}, "ping", "GitHub []"},
		"github star": {`{}`, []string{"X-GitHub-Event", "star"}, "other", "GitHub []"},
		"gitlab":      {`{"ref":"refs/tags/v1"}`, []string{"X-Gitlab-Event", "Tag Push Hook"}, "push", "GitLab [refs/tags/v1]"},
		"gitea":       {`{"ref":"refs/heads/x"}`, []string{"X-GitHub-Event", "push", "X-Gitea-Event", "push"}, "push", "Gitea [refs/heads/x]"},
		"bitbucket": {`{"push":{"changes":[{"new":{"type":"branch","name":"dev"}},{"new":null},{"new":{"type":"tag","name":"v2"}}]}}`,
			[]string{"X-Event-Key", "repo:push"}, "push", "Bitbucket [refs/heads/dev refs/tags/v2]"},
		"azure":        {`{"resource":{"refUpdates":[{"name":"refs/heads/main"}]}}`, nil, "push", "altro [refs/heads/main]"},
		"curl":         {"", nil, "push", "altro []"},
		"non json":     {"ciao", nil, "push", "altro []"},
		"troppo lungo": {`{"ref":"refs/heads/main","x":"` + strings.Repeat("a", maxWebhookBody) + `"}`, []string{"X-GitHub-Event", "push"}, "push", "GitHub []"},
	} {
		if c.expect(200, "POST", "/api/git/webhook/BUONO", item.body, item.headers...)["message"] != "deploy avviato" {
			t.Errorf("%s: manca l'esito", name)
		}
		p := last.Operation.Payload
		if got := fmt.Sprint(p["provider"], " ", p["refs"]); last.Operation.Type != "site.git.webhook" || p["event"] != item.event || got != item.want {
			t.Errorf("%s: %v %s", name, p["event"], got)
		}
	}
	if last.Identity.Role != "viewer" {
		t.Errorf("un webhook non deve avere altri permessi: %s", last.Identity.Role)
	}
	c.expect(404, "POST", "/api/git/webhook/ALTRO", "")
	c.expect(404, "POST", "/api/git/webhook/a%20b", "")
	c.expect(404, "GET", "/api/git/webhook/BUONO", "")
}
