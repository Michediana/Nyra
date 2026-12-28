package api

import (
	"fmt"
	"strings"
	"testing"
)

func TestFavorites(t *testing.T) {
	c, _ := start(t)
	c.expect(401, "GET", "/api/files/favorites", "")
	c.expect(200, "POST", "/api/setup", credentials)
	if got := c.expect(200, "GET", "/api/files/favorites", "")["favorites"]; fmt.Sprint(got) != "[]" {
		t.Errorf("preferiti iniziali: %v", got)
	}
	const good = `{"path":"/nyra/www/a","name":" Sito ","type":"directory"}`
	c.expect(200, "PUT", "/api/files/favorites", `{"favorites":[`+good+`,{"path":"/etc/hosts","name":"hosts","type":"file"}]}`)
	got := c.expect(200, "GET", "/api/files/favorites", "")["favorites"].([]any)
	if len(got) != 2 || got[0].(map[string]any)["name"] != "Sito" || got[1].(map[string]any)["path"] != "/etc/hosts" {
		t.Errorf("preferiti: %v", got)
	}
	for _, bad := range []string{`{}`, `{"favorites":null}`, `{"favorites":[` + good + `,` + good + `]}`,
		`{"favorites":[{"path":"a","name":"a","type":"file"}]}`, `{"favorites":[{"path":"/a","name":" ","type":"file"}]}`,
		`{"favorites":[{"path":"/a","name":"a","type":"x"}]}`,
		`{"favorites":[` + strings.TrimSuffix(strings.Repeat(good+",", 201), ",") + `]}`} {
		c.expect(400, "PUT", "/api/files/favorites", bad)
	}
	c.expect(200, "PUT", "/api/files/favorites", `{"favorites":[]}`)
	if got := c.expect(200, "GET", "/api/files/favorites", "")["favorites"]; fmt.Sprint(got) != "[]" {
		t.Errorf("preferiti non svuotati: %v", got)
	}
}
