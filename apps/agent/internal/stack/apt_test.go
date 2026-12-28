package stack

import (
	"compress/gzip"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFirstPublished(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		content := ""
		switch {
		case strings.HasPrefix(r.URL.Path, "/broken/"):
			w.WriteHeader(http.StatusInternalServerError)
			return
		case strings.HasPrefix(r.URL.Path, "/ppa/dists/noble/"):
			content = "Package: apache2-bin\nVersion: 2.4.70-1+ubuntu24.04.1\n"
		case strings.HasPrefix(r.URL.Path, "/ppa/dists/resolute/"): // c'è, ma è vuoto
		case strings.HasPrefix(r.URL.Path, "/own/"):
			content = "Package: apache2-bin\nVersion: 2.4.72-1+debsuryorg26.04.1+1\n"
		default:
			w.WriteHeader(http.StatusNotFound)
			return
		}
		zipped := gzip.NewWriter(w)
		zipped.Write([]byte(content))
		zipped.Close()
	}))
	defer server.Close()
	at := func(name string) source { return source{url: server.URL + "/" + name, component: "main"} }

	for _, test := range []struct{ first, codename, want, version string }{
		{"ppa", "noble", "ppa", "2.4.70"},
		{"ppa", "resolute", "own", "2.4.72"},
		{"ppa", "questing", "own", "2.4.72"}, // cartella assente
	} {
		from, list, err := firstPublished([]source{at(test.first), at("own")}, test.codename)
		found := releases(list, from, "apache2-bin")
		if err != nil || from.url != at(test.want).url || len(found) != 1 || found[0].Version != test.version || found[0].source.url != from.url {
			t.Errorf("%s: got %s %v %v", test.codename, from.url, found, err)
		}
	}
	if _, _, err := firstPublished([]source{at("broken"), at("own")}, "noble"); err == nil {
		t.Error("an unreachable repository is not an empty one")
	}
}
