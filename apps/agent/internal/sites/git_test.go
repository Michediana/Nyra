package sites

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"nyra/agent/internal/protocol"
)

func TestParseRefs(t *testing.T) {
	got := parseRefs("ref: refs/heads/main\tHEAD\nabc\tHEAD\nabc\trefs/heads/feature/x\nabc\trefs/heads/main\n" +
		"abc\trefs/tags/v1\nabc\trefs/tags/v1^{}\nabc\trefs/tags/v2\nabc\trefs/pull/1/head\nrumore\n")
	if got.DefaultBranch == nil || *got.DefaultBranch != "main" || fmt.Sprint(got.Branches, got.Tags) != "[feature/x main] [v2 v1]" {
		t.Errorf("unexpected refs: %v", got)
	}
}

func TestParseCommits(t *testing.T) {
	got := parseCommits("a1\x1fAnna\x1f2026-01-02T03:04:05+01:00\x1fun: \"messaggio\" \xff\nriga rotta\n")
	if len(got) != 1 || got[0] != (gitCommit{"a1", "Anna", "2026-01-02T03:04:05+01:00", "un: \"messaggio\" �"}) {
		t.Errorf("unexpected commits: %v", got)
	}
}

func TestQuote(t *testing.T) {
	if got := quote(`a'b $(id) "c"`); got != `'a'\''b $(id) "c"'` {
		t.Error(got)
	}
}

// Le credenziali non devono comparire negli argomenti, che ogni utente può leggere.
func TestGitSecretsAreNotArguments(t *testing.T) {
	unit := gitUnit{name: "x", account: "u", script: gitPrelude("https://git.test:8443/a/b", gitCredentials{Auth: "token", Token: "segreto"})}
	if args := strings.Join(unit.command().Args, " "); strings.Contains(args, "segreto") {
		t.Error("the token is in the arguments")
	}
	if !strings.Contains(unit.script, "credential.https://git.test:8443.helper=") {
		t.Error("the token is not limited to its server")
	}
}

func TestGitCredentials(t *testing.T) {
	const web, ssh = "https://git.test/a/b", "git@git.test:a/b"
	previous := &gitRepo{gitCredentials: gitCredentials{Auth: "token", Token: "vecchio"}}
	for name, item := range map[string]struct {
		url      string
		payload  protocol.Object
		previous *gitRepo
		want     string // token, o errore
	}{
		"public":        {web, protocol.Object{}, nil, ""},
		"ssh no key":    {ssh, protocol.Object{}, nil, "richiede una deploy key"},
		"token on ssh":  {ssh, protocol.Object{"auth": "token", "token": "x"}, nil, "https://"},
		"token on http": {"http://git.test/a", protocol.Object{"auth": "token", "token": "x"}, nil, "https://"},
		"token":         {web, protocol.Object{"auth": "token", "token": "x"}, previous, "x"},
		"saved token":   {web, protocol.Object{"auth": "token"}, previous, "vecchio"},
		"missing token": {web, protocol.Object{"auth": "token"}, nil, "manca il token"},
		"key on https":  {web, protocol.Object{"auth": "key", "keyId": "AAAAAAAAAAAA"}, nil, "indirizzo SSH"},
		"other saved":   {ssh, protocol.Object{"auth": "key"}, previous, "manca la deploy key"},
		"expired key":   {ssh, protocol.Object{"auth": "key", "keyId": "AAAAAAAAAAAA"}, nil, "scaduta"},
	} {
		got, err := gitCredentialsOf(item.payload, item.url, item.previous)
		if err != nil && (item.want == "" || !strings.Contains(err.Error(), item.want)) || err == nil && got.Token != item.want {
			t.Errorf("%s: %+v %v", name, got, err)
		}
	}
}

// Due repository non possono pubblicare nella stessa cartella, e salvare le
// impostazioni non perde ciò che un deploy ha scritto.
func TestStoreRepo(t *testing.T) {
	t.Setenv("NYRA_SITES_ROOT", t.TempDir())
	if err := os.MkdirAll(siteDir("a.test"), 0o755); err != nil {
		t.Fatal(err)
	}
	first := &gitRepo{ID: "UNO", URL: "u", Branch: "main", WebhookToken: "T1", DeployedCommit: "abc", Complete: true,
		Deployments: []gitDeployment{{ID: "D"}}}
	if err := storeRepo("a.test", first, false); err != nil {
		t.Fatal(err)
	}
	if err := storeRepo("a.test", &gitRepo{ID: "DUE"}, false); err == nil {
		t.Error("two repositories in the same folder")
	}
	if err := storeRepo("a.test", &gitRepo{ID: "DUE", Path: "x", WebhookToken: "T2"}, false); err != nil {
		t.Error(err)
	}
	if err := storeRepo("a.test", &gitRepo{ID: "UNO", URL: "u", Branch: "dev", WebhookToken: "NUOVO"}, true); err != nil {
		t.Error(err)
	}
	domain, got := repoByToken("T1")
	if domain != "a.test" || got.Branch != "dev" || got.DeployedCommit != "abc" || got.Complete || len(got.Deployments) != 1 {
		t.Errorf("unexpected repository: %s %+v", domain, got)
	}
	if _, got := repoByToken(""); got != nil {
		t.Error("an empty token matches")
	}
}
