package sites

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestAppEnv(t *testing.T) {
	env := appEnv{{"KEY", "a \"b\" $HOME `x` \\n\nseconda riga"}, {"NODE_ENV", "staging"}, {"EMPTY", ""}}
	if err := env.check(); err != nil {
		t.Fatal(err)
	}
	want := "KEY=\"a \\\"b\\\" \\$HOME \\`x\\` \\\\n\nseconda riga\"\nNODE_ENV=\"staging\"\nEMPTY=\"\"\n"
	if got := env.file(); got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
	if strings.Contains(env.exports(), "NODE_ENV") {
		t.Error("a build must not get NODE_ENV")
	}
	if shell, err := exec.LookPath("sh"); err == nil {
		out, err := exec.Command(shell, "-c", appEnv{{"KEY", "it's $HOME\n\"x\" \\n"}}.exports()+`printf '%s' "$KEY"`).Output()
		if err != nil || string(out) != "it's $HOME\n\"x\" \\n" {
			t.Errorf("the shell sees %q (%v)", out, err)
		}
	}
	for _, wrong := range []appEnv{{{"PORT", "1"}}, {{"1A", ""}}, {{"A B", ""}}, {{"A=B", ""}}, {{"", ""}}, {{"A", "\x00"}}, {{"A", "x\ry"}}, {{"A", "1"}, {"A", "2"}}} {
		if wrong.check() == nil {
			t.Errorf("%v should be refused", wrong)
		}
	}
}

func TestStandby(t *testing.T) {
	port, spare := 20000, 20001
	r := &record{User: "site-a", ProxyPort: &port, App: &appSettings{SparePort: &spare, Stopped: true}}
	next := r.standby()
	if r.service() != "nyra-site-a.service" || next.service() != "nyra-site-a-2.service" || *next.ProxyPort != spare || *next.App.SparePort != port || !next.App.Stopped {
		t.Errorf("unexpected copy: %v %v", next, next.App)
	}
	if back := next.standby(); back.service() != r.service() || *back.ProxyPort != port || *r.ProxyPort != port || r.App.Slot != 0 {
		t.Error("the original changed")
	}
}

func TestProject(t *testing.T) {
	for _, test := range []struct {
		name, content string
		files         []string
		framework     string
		start         string
		install       string
		build         string
	}{
		{"next", `{"scripts":{"build":"next build","start":"next start"},"dependencies":{"next":"16"}}`, nil, "Next.js", "npm start", "npm install --no-audit --no-fund", "npm run build"},
		{"next senza start", `{"scripts":{"build":"next build"},"dependencies":{"next":"16"}}`, nil, "Next.js", "npx next start", "", "npm run build"},
		{"nuxt", `{"scripts":{"build":"nuxt build"},"devDependencies":{"nuxt":"5"}}`, []string{"pnpm-lock.yaml"}, "Nuxt", "node .output/server/index.mjs", "npx --yes pnpm@latest install", "npx --yes pnpm@latest run build"},
		{"nest", `{"scripts":{"start":"nest start","build":"nest build"},"dependencies":{"@nestjs/core":"12"}}`, nil, "NestJS", "node dist/main", "", "npm run build"},
		{"express", `{"scripts":{"start":"node src/index.js"},"dependencies":{"express":"5"}}`, nil, "Express", "node src/index.js", "", ""},
		{"script composto", `{"scripts":{"start":"node a.js && rm -rf x"}}`, nil, "", "npm start", "", ""},
		{"main", `{"main":"lib/app.js"}`, []string{"lib/app.js", "index.js"}, "", "node lib/app.js", "", ""},
		{"main pericoloso", `{"main":"$(id).js"}`, []string{"index.js"}, "", "node index.js", "", ""},
		{"yarn 4", `{"packageManager":"yarn@4.5.1+sha512.aa"}`, nil, "", "", "npx --yes --package=@yarnpkg/cli-dist@4.5.1 yarn install", ""},
		{"gestore inventato", `{"packageManager":"npm@1;id"}`, nil, "", "", "npm install --no-audit --no-fund", ""},
	} {
		root := t.TempDir()
		for name, content := range map[string]string{"package.json": test.content} {
			if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		for _, name := range test.files {
			os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0o755)
			os.WriteFile(filepath.Join(root, name), nil, 0o644)
		}
		p := (&record{Root: root}).project()
		if p == nil {
			t.Errorf("%s: not read", test.name)
			continue
		}
		text := func(value *string) string {
			if value == nil {
				return ""
			}
			return *value
		}
		if text(p.Framework) != test.framework || text(p.Start) != test.start || text(p.Build) != test.build || test.install != "" && p.Install != test.install {
			t.Errorf("%s: got %s, %s, %s, %s", test.name, text(p.Framework), text(p.Start), p.Install, text(p.Build))
		}
	}
	root := t.TempDir()
	if (&record{Root: root}).project() != nil {
		t.Error("there is no package.json")
	}
	outside := filepath.Join(t.TempDir(), "x.json")
	os.WriteFile(outside, []byte(`{"main":"index.js"}`), 0o644)
	if os.Symlink(outside, filepath.Join(root, "package.json")) == nil && (&record{Root: root}).project() != nil {
		t.Error("a link outside the site was followed")
	}
}
