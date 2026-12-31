package sites

import (
	"regexp"
	"strings"
	"testing"
)

func TestWordPressMeasures(t *testing.T) {
	for _, test := range []struct {
		id, path string
		blocked  bool
	}{
		{"wp-config", "wp-config.php", true}, {"wp-config", "wp-config.php~", true}, {"wp-config", "blog/wp-config-notes", false},
		{"uploads-php", "wp-content/uploads/2026/a.php", true}, {"uploads-php", "wp-content/uploads/a.php/x", true},
		{"uploads-php", "wp-content/uploads/a.jpg", false}, {"uploads-php", "wp-content/plugins/a/a.php", false},
		{"cache-php", "wp-content/cache/a/b.php", true}, {"cache-php", "wp-content/plugins/cache-tool/a.php", false},
		{"includes-php", "wp-includes/version.php", true}, {"includes-php", "wp-includes/js/tinymce/wp-tinymce.php", false},
		{"includes-php", "wp-includes/js/jquery/jquery.js", false},
		{"sensitive", "readme.html", true}, {"sensitive", "wp-content/debug.log", true}, {"sensitive", "dump.sql", true}, {"sensitive", "blog/readme.html", false},
		{"sensitive", "wp-content/uploads/a.pdf", false}, {"xmlrpc", "xmlrpc.php", true},
	} {
		// RE2 non ha (?!...): l'eccezione si controlla a parte, e con nginx vero
		pattern := strings.Replace(wpBlocked[test.id], `(?!js/tinymce/wp-tinymce\.php$|ms-files\.php$)`, "", 1)
		got := regexp.MustCompile(`(?i)^/`+pattern).MatchString("/"+test.path) && !strings.HasSuffix(test.path, "wp-tinymce.php")
		if got != test.blocked {
			t.Errorf("%s on %s: %v", test.id, test.path, got)
		}
	}
	r := &record{Domain: "a.test", Kind: "php"}
	if r.wordpressConf() != "" || r.withoutPassword() != "" {
		t.Error("a site without WordPress has no rules")
	}
	r.WordPress = &wpSettings{WebPath: "blog", Measures: []string{"xmlrpc", "authors"}, ProtectUser: "ospite"}
	for _, want := range []string{`location ~* "^/blog/xmlrpc`, `"^/blog/(?:index`, "auth_basic_user_file"} {
		if !strings.Contains(r.wordpressConf(), want) {
			t.Errorf("missing %q in\n%s", want, r.wordpressConf())
		}
	}
}

func TestCompareWordPress(t *testing.T) {
	const page = "http://a.test/"
	good := wpPage{200, 20_000, false}
	for _, test := range []struct {
		before, after wpPage
		broken        bool
	}{
		{good, good, false}, {good, wpPage{500, 100, false}, true}, {good, wpPage{200, 20_000, true}, true},
		{good, wpPage{200, 0, false}, true}, {good, wpPage{}, true}, {good, wpPage{301, 0, false}, false},
		{wpPage{500, 100, true}, wpPage{500, 100, true}, false}, // non lo ha rotto l'aggiornamento
	} {
		got := compareWordPress(map[string]wpPage{page: test.before}, map[string]wpPage{page: test.after})
		if (got != "") != test.broken {
			t.Errorf("%v -> %v: %q", test.before, test.after, got)
		}
	}
}

func TestReplaceScript(t *testing.T) {
	script := replaceScript("https://a.test/", "http://b.test")
	for _, want := range []string{`'https://a.test' 'http://b.test'`, `'//a.test' '//b.test'`, `'https:\/\/a.test' 'http:\/\/b.test'`} {
		if !strings.Contains(script, want) {
			t.Errorf("missing %s in\n%s", want, script)
		}
	}
	// da http a https sullo stesso dominio "//a.test" non cambia
	if script := replaceScript("http://a.test", "https://a.test"); strings.Contains(script, `'//a.test'`) || !strings.Contains(script, `'http://a.test' 'https://a.test'`) {
		t.Error(script)
	}
}

func TestAutomaticWordPress(t *testing.T) {
	minor, major, next := "6.9.1", "7.0", "2.0"
	info := &wpInfo{Plugins: []wpUpdate{{Slug: "a", Update: &next}, {Slug: "b"}}}
	info.Core.Minor, info.Core.Major = &minor, &major
	if got := (wpAuto{Core: "minor"}).choose(info); got.Core != "minor" || len(got.Plugins) != 0 || !got.Point || !got.Check {
		t.Errorf("minor: %+v", got)
	}
	got := (wpAuto{Core: "all", Plugins: true}).choose(info)
	if got.Core != "all" || len(got.Plugins) != 1 {
		t.Errorf("all: %+v", got)
	}
	if !(wpAuto{Core: "none", Themes: true}).choose(info).empty() {
		t.Error("nothing to do")
	}
	key := got.key(info)
	later := "2.1"
	info.Plugins[0].Update = &later
	if got.key(info) == key {
		t.Error("a newer version must be tried again")
	}
}
