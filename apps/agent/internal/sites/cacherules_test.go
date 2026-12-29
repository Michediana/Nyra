package sites

import (
	"regexp"
	"strings"
	"testing"
)

func TestHarmlessCookies(t *testing.T) {
	pattern := regexp.MustCompile(cacheRules{Cookies: []string{"tema", "banner_*"}}.harmlessCookie())
	for header, want := range map[string]bool{
		"": true, "_ga=1": true, "_ga=GA1.1; _ga_AB12=x; _gid=2": true, "tema=scuro; banner_ok=1;": true,
		"PHPSESSID=a": false, "_ga=1; utente=z": false, "utente=z; _ga=1": false, "utente=_ga=1": false,
		"temax=1": false, "utente": false, "_ga=1;utente=z": false, "_ga=1; ; utente=z": false, "=x": false,
	} {
		if got := pattern.MatchString(header); got != want {
			t.Errorf("%q: %v, want %v", header, got, want)
		}
	}
	for _, name := range []string{"PHPSESSID", "PHP*", "laravel_*", "connect.sid"} {
		if (cacheRules{Cookies: []string{name}}).check() == nil {
			t.Errorf("%s is accepted as harmless", name)
		}
	}
	if (cacheRules{Enabled: true}).check() == nil {
		t.Error("rules without paths are accepted")
	}
}

func TestCachePaths(t *testing.T) {
	odd := regexp.MustCompile(oddPath)
	for path, want := range map[string]bool{"/blog/a": false, "/caff%C3%A8": false, "/a?u=http://x/%20": false,
		"/%61dmin": true, "/a/../admin": true, "//admin": true, "/a%2Fb": true, "/.env": true} {
		if got := odd.MatchString("GET " + path + " HTTP/1.1"); got != want {
			t.Errorf("odd %s: %v, want %v", path, got, want)
		}
	}
	for _, item := range []struct {
		path, request string
		want          bool
	}{
		{"/", "/", true}, {"/", "/a", false}, {"/blog/*", "/blog/a/b", true}, {"/blog/*", "/blog", false},
		{"/a.b", "/axb", false}, {"/caffè*", "/caff%C3%A8/x", true}, {"/a", "/a?x=1", false}, {"/a*", "/a?x=1", false},
	} {
		if got := regexp.MustCompile(`^` + requestPath(item.path) + `$`).MatchString(item.request); got != item.want {
			t.Errorf("%s with %s: %v, want %v", item.path, item.request, got, item.want)
		}
	}
	if strings.Contains(requestPath("/è"), "è") {
		t.Error("the path is not encoded")
	}
}
