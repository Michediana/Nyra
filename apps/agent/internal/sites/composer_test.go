package sites

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestComposerProjects(t *testing.T) {
	t.Setenv("NYRA_SITES_ROOT", t.TempDir())
	outside := t.TempDir()
	r := &record{Domain: "x.test", Root: t.TempDir()}
	write := func(name, content string) {
		t.Helper()
		file := filepath.Join(r.Root, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	paths := func() string {
		t.Helper()
		found, err := r.composerProjects()
		if err != nil {
			t.Fatal(err)
		}
		out := []string{}
		for _, project := range found {
			out = append(out, project.Path)
		}
		return strings.Join(out, ",")
	}

	if got, err := r.composerProjects(); err != nil || len(got) != 0 {
		t.Fatalf("an empty site has no projects: %v %v", got, err)
	}
	write("api/composer.json", `{"name":"a/b","require":{"php":"^8.2","ext-zip":"*","c/d":"1"}}`)
	write("api/composer.lock", "{}")
	write("api/vendor/c/composer.json", "{}")
	write("vendor/composer.json", "{}")
	write("packages/one/composer.json", "not json")
	write("a/b/c/composer.json", "{}") // troppo in profondità
	if got := paths(); got != "api,packages/one" {
		t.Errorf("got %q", got)
	}
	found, _ := r.composerProjects()
	if api := found[0]; api.Name != "a/b" || api.PHP != "^8.2" || api.Packages != 1 || !api.Lock || api.Vendor {
		t.Errorf("got %+v", api)
	}

	// il sito non può far leggere all'agent, che è root, file altrui
	if err := os.WriteFile(filepath.Join(outside, "composer.json"), []byte(`{"name":"secret/x"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if os.Symlink(outside, filepath.Join(r.Root, "link")) == nil {
		must := func(err error) {
			if err != nil {
				t.Fatal(err)
			}
		}
		must(os.Mkdir(filepath.Join(r.Root, "file"), 0o755))
		must(os.Symlink(filepath.Join(outside, "composer.json"), filepath.Join(r.Root, "file", "composer.json")))
		if got := paths(); got != "api,packages/one" {
			t.Errorf("a link outside the site was followed: %q", got)
		}
	}

	// con un progetto nella radice le sottocartelle sono parti sue
	write("composer.json", "{}")
	if got := paths(); got != "" {
		t.Errorf("got %q", got)
	}
	if found, _ := r.composerProjects(); len(found) != 1 {
		t.Errorf("got %v", found)
	}
}

func TestComposerCommand(t *testing.T) {
	if got := composerCommand("install", false); !strings.HasSuffix(got, "--no-dev --optimize-autoloader") {
		t.Error(got)
	}
	if got := composerCommand("update", true); strings.Contains(got, "--no-dev") || !strings.HasPrefix(got, "composer update ") {
		t.Error(got)
	}
}

func TestPHPCLISettings(t *testing.T) {
	for ini, want := range map[string]string{
		"disable_functions = exec":            "disable_functions = exec|",
		"a = 1\n[PHP]\nb = 2\n":               "a = 1\n[PHP]\nb = 2\n|",
		"a = 1\n;[PATH=/x]\nb = 2\n":          "a = 1\n;[PATH=/x]\nb = 2\n|",
		"a = 1\n [path = /x]\nb = 2\n[PHP]":   "a = 1\n| [path = /x]\nb = 2\n[PHP]",
		"[HOST=x]\na = 1\n[PATH=/x]\nb = 2\n": "|[HOST=x]\na = 1\n[PATH=/x]\nb = 2\n",
	} {
		if got := string(phpCLISettings([]byte(ini))); got != strings.Replace(want, "|", phpCLIDefaults, 1) {
			t.Errorf("%q became %q", ini, got)
		}
	}
}
