package contract

import (
	"net/http"
	"net/http/cgi"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// gitServer è un agent con nginx, PHP e Node.js, accanto a un finto GitHub: un
// utente che espone le sue repository via HTTP, HTTPS con token e SSH.
type gitServer struct {
	filesystem
	t         *testing.T
	dir       string // dir/work è la copia di chi sviluppa
	php, node string
}

const publicRepo = "http://127.0.0.1:8070/sito.git"

// startGit: NYRA_TEST_GIT=1, solo in una macchina usa e getta con systemd, come
// root: installa le app, crea un utente e aggiunge un certificato a quelli del
// sistema. I due test vanno in macchine diverse, o uno dopo l'altro.
func startGit(t *testing.T) gitServer {
	t.Helper()
	if os.Getenv("NYRA_TEST_GIT") != "1" {
		t.Skip("set NYRA_TEST_GIT=1 in a disposable machine")
	}
	f := startDocker(t)
	dir := t.TempDir()
	must(t, os.Chmod(filepath.Dir(dir), 0o755))
	must(t, os.Chmod(dir, 0o755))
	g := gitServer{filesystem: f, t: t, dir: dir}
	shell := g.shell
	install := func(app string) string {
		t.Helper()
		for _, item := range f.ok(t, "viewer", "stack.list", object{}).(object)["instances"].([]any) {
			if instance := item.(object); instance["app"] == app { // da un giro precedente
				return instance["series"].(string)
			}
		}
		for _, item := range f.ok(t, "viewer", "stack.versions", object{"app": app}).(object)["versions"].([]any) {
			if version := item.(object); version["support"] == "stable" || version["support"] == "lts" {
				f.succeed(t, "stack.install", object{"app": app, "version": version["version"]})
				return version["series"].(string)
			}
		}
		t.Fatalf("no version of %s", app)
		return ""
	}
	install("nginx")
	g.php, g.node = install("php"), install("node")

	// git si installa dal pannello
	if got := f.ok(t, "viewer", "site.git.get", object{}).(object); got["supported"] != true {
		if got["installable"] != true {
			t.Fatalf("git cannot be installed: %v", got)
		}
		job := f.ok(t, "admin", "site.git.install", object{}).(object)
		if got := f.waitJob(t, "site.job", job["jobId"]); got["state"] != "success" {
			t.Fatal(got["log"])
		}
	}
	shell("{ test -x /usr/sbin/sshd && test -x /usr/bin/openssl; } || " + installTools("openssh-server openssh-client openssl", "openssh-server openssh-clients openssl") + "; systemctl start ssh || systemctl start sshd")

	// le repository: un utente a parte, che espone le sue via SSH e HTTP
	shell(`userdel -r hoster 2>/dev/null; useradd -m -s /bin/bash hoster; usermod -p '*' hoster; mkdir -p ~hoster/.ssh; chown hoster: ~hoster/.ssh; chmod 700 ~hoster/.ssh; chmod 755 ~hoster
git config --global --add safe.directory '*'; git config --global user.name Anna; git config --global user.email a@a.test; git config --global init.defaultBranch main; git config --global protocol.file.allow always
cd ` + dir + ` && git init -q lib && cd lib && echo libreria >lib.txt && git add . && git commit -qm lib && git clone -q --bare . /home/hoster/lib.git
cd ` + dir + ` && git init -q work && cd work && echo uno >index.html && echo via >tolto.txt && mkdir docs && echo d >docs/a.md && git add . && git commit -qm 'primo commit' && git tag v1
git clone -q --bare . /home/hoster/sito.git && git remote add origin /home/hoster/sito.git && chown -R hoster: /home/hoster`)
	backend := &cgi.Handler{Path: shell("git --exec-path") + "/git-http-backend", Env: []string{"GIT_PROJECT_ROOT=/home/hoster", "GIT_HTTP_EXPORT_ALL=1", "HOME=/root"}}
	go http.ListenAndServe("127.0.0.1:8070", backend)
	shell(`cd ` + dir + ` && openssl req -x509 -newkey rsa:2048 -nodes -keyout tls.key -out tls.crt -days 2 -subj /CN=git.test -addext subjectAltName=DNS:git.test 2>/dev/null
if command -v update-ca-trust >/dev/null; then cp tls.crt /etc/pki/ca-trust/source/anchors/nyra-test.crt && update-ca-trust; else cp tls.crt /usr/local/share/ca-certificates/nyra-test.crt && update-ca-certificates >/dev/null 2>&1; fi; echo '127.0.0.1 git.test' >>/etc/hosts`)
	go http.ListenAndServeTLS("127.0.0.1:8443", dir+"/tls.crt", dir+"/tls.key", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, password, _ := r.BasicAuth(); user != "anna" || password != `s'egr$eto` {
			w.Header().Set("WWW-Authenticate", `Basic realm="x"`)
			w.WriteHeader(401)
			return
		}
		backend.ServeHTTP(w, r)
	}))

	return g
}

func (g gitServer) run(script string) (string, error) {
	out, err := exec.Command("bash", "-c", script).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func (g gitServer) shell(script string) string {
	g.t.Helper()
	out, err := g.run(script)
	if err != nil {
		g.t.Fatalf("%s: %v\n%s", script, err, out)
	}
	return out
}

func (g gitServer) commit(script, message string) string {
	g.t.Helper()
	return g.shell("cd " + g.dir + "/work && " + script + " && git add -A && git commit -qm '" + message + "' && git push -q origin HEAD && chown -R hoster: /home/hoster && git rev-parse HEAD")
}

func (g gitServer) wait(id any) object {
	g.t.Helper()
	for deadline := time.Now().Add(3 * time.Minute); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		job := g.ok(g.t, "viewer", "site.git.deployment", object{"jobId": id}).(object)
		if job["state"] != "running" && job["state"] != "queued" {
			return job
		}
	}
	g.t.Fatal("the deployment never finished")
	return nil
}

func (g gitServer) expect(id any, state, log string) object {
	g.t.Helper()
	job := g.wait(id)
	if job["state"] != state || !strings.Contains(job["log"].(string), log) {
		g.t.Fatalf("want %s with %q, got %v %v\n%s", state, log, job["state"], job["error"], job["log"])
	}
	return job
}

func (g gitServer) repo(domain string) object {
	g.t.Helper()
	return g.ok(g.t, "admin", "site.git.get", object{"domain": domain}).(object)["repositories"].([]any)[0].(object)
}

func (g gitServer) last(domain string) object {
	g.t.Helper()
	return g.repo(domain)["deployments"].([]any)[0].(object)
}

func (g gitServer) save(payload object) object {
	g.t.Helper()
	return g.ok(g.t, "admin", "site.git.save", payload).(object)
}

func (g gitServer) file(path, want string) {
	g.t.Helper()
	if got, err := os.ReadFile(path); err != nil || strings.TrimSpace(string(got)) != want {
		g.t.Errorf("%s: want %q, got %q %v", path, want, got, err)
	}
}

func (g gitServer) gone(path string) {
	g.t.Helper()
	if _, err := os.Lstat(path); err == nil {
		g.t.Errorf("%s should not exist", path)
	}
}

// TestGitReal: deploy, webhook, versioni precedenti, script, coda e isolamento.
func TestGitReal(t *testing.T) {
	g := startGit(t)
	php := g.php
	f, dir, run, shell, commit, wait, expect := g.filesystem, g.dir, g.run, g.shell, g.commit, g.wait, g.expect
	repo, last, save, file, gone := g.repo, g.last, g.save, g.file, g.gone
	_, _, _, _, _ = dir, run, commit, wait, last
	const site = "a.test"
	root := "/nyra/www/" + site
	webhook := func(token any, want string, refs ...string) {
		t.Helper()
		got := f.ok(t, "viewer", "site.git.webhook", object{"token": token, "event": "push", "provider": "GitHub", "refs": append([]string{}, refs...)}).(object)
		if !strings.Contains(got["message"].(string), want) {
			t.Errorf("webhook: want %q, got %v", want, got)
		}
	}

	// --- repository pubblica
	f.ok(t, "admin", "site.create", object{"domain": site, "kind": "php", "phpVersion": php})
	const public = publicRepo
	refs := f.ok(t, "admin", "site.git.refs", object{"url": public}).(object)
	if refs["defaultBranch"] != "main" || len(refs["branches"].([]any)) != 1 || refs["tags"].([]any)[0] != "v1" {
		t.Errorf("unexpected refs: %v", refs)
	}
	f.fails(t, "admin", "site.git.refs", object{"url": "http://127.0.0.1:8070/niente.git"}, "Repository non trovata")
	must(t, os.WriteFile(root+"/.env", []byte("SEGRETO=1"), 0o600))
	saved := save(object{"domain": site, "url": public, "branch": "main", "deploy": true, "ignoredPaths": []string{"docs", "*.md"}})
	id := saved["id"]
	expect(saved["jobId"], "success", "primo commit")
	file(root+"/index.html", "uno")
	file(root+"/.env", "SEGRETO=1")
	gone(root + "/.git")
	owner := shell("stat -c %U " + root)
	if got := shell("stat -c %U " + root + "/docs/a.md"); got != owner || owner == "root" {
		t.Errorf("unexpected owner: %s", got)
	}
	if got := shell("curl -s -H 'Host: a.test' http://127.0.0.1/index.html"); got != "uno" {
		t.Errorf("nginx answers %q", got)
	}
	if got := f.ok(t, "operator", "site.git.get", object{"domain": site}).(object)["repositories"].([]any)[0].(object); got["webhookToken"] != nil || got["script"] != nil {
		t.Error("an operator can read the webhook or the script")
	}
	if got := shell("stat -c %a /nyra/panel/sites/a.test/git.json"); got != "600" {
		t.Errorf("git.json is %s", got)
	}

	// --- webhook
	token := repo(site)["webhookToken"]
	webhook(token, "altro ramo", "refs/heads/dev")
	second := commit("echo due >index.html && rm tolto.txt && echo mio >.gitignore", "secondo")
	webhook(token, "deploy avviato", "refs/heads/main")
	expect(last(site)["id"], "success", "secondo")
	file(root+"/index.html", "due")
	gone(root + "/tolto.txt")
	file(root+"/.env", "SEGRETO=1")
	webhook(token, "deploy avviato") // ramo sconosciuto
	expect(last(site)["id"], "skipped", "già pubblicata")
	commit("echo x >docs/a.md && echo x >LEGGIMI.md", "solo documenti")
	webhook(token, "deploy avviato", "refs/heads/main")
	expect(last(site)["id"], "skipped", "percorsi da ignorare")
	file(root+"/docs/a.md", "d")
	if got := repo(site); len(got["webhooks"].([]any)) != 4 || got["deployedCommit"] != second || len(got["commits"].([]any)) != 3 {
		t.Errorf("unexpected repository: %v", got)
	}
	f.ok(t, "admin", "site.git.webhook.reset", object{"domain": site, "id": id})
	f.fails(t, "viewer", "site.git.webhook", object{"token": token, "event": "push", "provider": "x", "refs": []string{}}, "webhook non trovato")
	token = repo(site)["webhookToken"]

	// --- solo scaricamento, e spento
	settings := object{"domain": site, "id": id, "url": public, "branch": "main", "mode": "manual"}
	save(settings)
	third := commit("echo tre >index.html", "terzo")
	webhook(token, "a mano", "refs/heads/main")
	expect(last(site)["id"], "success", "terzo")
	file(root+"/index.html", "due")
	if got := repo(site)["commits"].([]any)[0].(object); got["id"] != third || got["author"] != "Anna" {
		t.Errorf("unexpected commit: %v", got)
	}
	settings["mode"] = "off"
	save(settings)
	webhook(token, "spenti", "refs/heads/main")
	deploy := func(payload object) any {
		t.Helper()
		payload["domain"], payload["id"] = site, id
		return f.ok(t, "operator", "site.git.deploy", payload).(object)["jobId"]
	}
	expect(deploy(object{}), "success", "terzo")
	file(root+"/index.html", "tre")

	// --- ritorno a una versione precedente, e file cambiati a mano
	must(t, os.WriteFile(root+"/index.html", []byte("a mano"), 0o644))
	first := shell("cd " + dir + "/work && git rev-parse v1")
	expect(deploy(object{"commit": first}), "success", "primo commit")
	file(root+"/index.html", "uno")
	file(root+"/tolto.txt", "via")
	expect(deploy(object{"commit": strings.Repeat("a", 40)}), "error", "non si può più scaricare")
	settings["branch"] = "v1" // un tag
	save(settings)
	expect(deploy(object{}), "success", "primo commit")
	settings["branch"] = "inesistente"
	save(settings)
	expect(deploy(object{}), "error", "non c'è un ramo o un tag")
	settings["branch"] = "main"

	// --- script: utente del sito, versioni del sito, e niente altro del server
	settings["script"] = `set -u
id -un
php -r 'echo "PHP ", PHP_MAJOR_VERSION, ".", PHP_MINOR_VERSION, "\n";' 2>/dev/null
node -e 'console.log("node ok")'
echo "$NYRA_BRANCH $NYRA_TRIGGER $PWD"
echo "l'apice, \$ e \"virgolette\""
cat >/dev/null # lo stdin è vuoto
echo costruito >build.txt
for path in /nyra/panel/sites/a.test/git.json /nyra/etc/x /etc/x /nyra/www/b.test/x /tmp/nyra-key /tmp/nyra-login; do
  if cat "$path" >/dev/null 2>&1 || touch "$path" 2>/dev/null && [ "${path#/tmp}" = "$path" ]; then echo "APERTO $path"; fi
done
(sleep 300 &) # non deve restare acceso
`
	f.ok(t, "admin", "site.create", object{"domain": "b.test", "kind": "static"})
	save(settings)
	log := expect(deploy(object{}), "success", owner)["log"].(string)
	for _, want := range []string{"PHP " + php, "node ok", "main user " + root, `l'apice, $ e "virgolette"`} {
		if !strings.Contains(log, want) {
			t.Errorf("missing %q in:\n%s", want, log)
		}
	}
	if strings.Contains(log, "APERTO") {
		t.Errorf("the script reaches too much:\n%s", log)
	}
	file(root+"/build.txt", "costruito")
	if got, _ := run("pgrep -u " + owner + " sleep"); got != "" {
		t.Error("a process of the script is still running")
	}
	settings["script"] = "echo prima\nfalse\necho dopo"
	save(settings)
	if log := expect(deploy(object{}), "error", "prima")["log"].(string); strings.Contains(log, "dopo\n") {
		t.Errorf("the script went on after an error:\n%s", log)
	}

	// --- coda e annullamento
	settings["script"] = "echo partito; sleep 120"
	save(settings)
	running := deploy(object{})
	for !strings.Contains(f.ok(t, "viewer", "site.git.deployment", object{"jobId": running}).(object)["log"].(string), "partito\n") {
		time.Sleep(100 * time.Millisecond)
	}
	queued := deploy(object{})
	if queued == running || deploy(object{}) != queued {
		t.Error("a waiting deployment should be reused")
	}
	if got := last(site); got["id"] != queued || got["state"] != "queued" {
		t.Errorf("unexpected deployment: %v", got)
	}
	f.ok(t, "operator", "site.git.cancel", object{"jobId": queued})
	expect(queued, "error", "annullato")
	begin := time.Now()
	f.ok(t, "operator", "site.git.cancel", object{"jobId": running})
	expect(running, "error", "annullato")
	if time.Since(begin) > 15*time.Second {
		t.Error("cancelling takes too long")
	}
	if got, _ := run("pgrep -u " + owner + " sleep"); got != "" {
		t.Error("the cancelled script is still running")
	}

	// --- eliminare un sito interrompe il suo deploy
	running = deploy(object{})
	time.Sleep(time.Second)
	f.ok(t, "admin", "site.delete", object{"domain": site, "deleteFiles": true})
	gone(root)
	gone("/nyra/panel/sites/a.test")
	if got, _ := run("pgrep -u " + owner); got != "" {
		t.Error("the deleted site still has processes")
	}
	if got := shell("systemctl list-units --all --no-legend 'nyra-git-*' | wc -l"); got != "0" {
		t.Errorf("%s units are left", got)
	}
}

// TestGitAccessReal: deploy key, sottomoduli, token, app Node.js e git push.
func TestGitAccessReal(t *testing.T) {
	g := startGit(t)
	node := g.node
	f, dir, run, shell, commit, wait, expect := g.filesystem, g.dir, g.run, g.shell, g.commit, g.wait, g.expect
	repo, last, save, file, gone := g.repo, g.last, g.save, g.file, g.gone
	_, _, _, _, _ = dir, run, commit, wait, last
	const site, public = "a.test", publicRepo
	root := "/nyra/www/" + site
	f.ok(t, "admin", "site.create", object{"domain": site, "kind": "static"})
	f.ok(t, "admin", "site.create", object{"domain": "b.test", "kind": "static"})
	owner := shell("stat -c %U " + root)
	expect(save(object{"domain": site, "url": public, "branch": "main", "deploy": true})["jobId"], "success", "primo commit")

	// --- deploy key via SSH, in una sottocartella, con un sottomodulo
	commit("git submodule add -q /home/hoster/lib.git vendor/lib && git config -f .gitmodules submodule.vendor/lib.url ../lib.git", "sottomodulo")
	key := f.ok(t, "admin", "site.git.key.create", object{}).(object)
	ssh := object{"url": "ssh://hoster@127.0.0.1/home/hoster/sito.git", "auth": "key", "keyId": key["keyId"]}
	f.fails(t, "admin", "site.git.refs", ssh, "ha rifiutato la deploy key")
	must(t, os.WriteFile("/home/hoster/.ssh/authorized_keys", []byte(key["publicKey"].(string)+"\n"), 0o644))
	f.ok(t, "admin", "site.git.refs", ssh)
	f.fails(t, "admin", "site.git.save", object{"domain": site, "url": public, "branch": "main"}, "in questa cartella")
	byKey := object{"domain": site, "branch": "main", "path": "temi/nuovo", "deploy": true}
	for name, value := range ssh {
		byKey[name] = value
	}
	saved := save(byKey)
	expect(saved["jobId"], "success", "sottomodulo")
	file(root+"/temi/nuovo/index.html", "uno")
	file(root+"/temi/nuovo/vendor/lib/lib.txt", "libreria")
	// la chiave creata è stata consumata, quella salvata si riusa senza rimandarla
	f.fails(t, "admin", "site.git.refs", ssh, "scaduta")
	f.ok(t, "admin", "site.git.refs", object{"url": ssh["url"], "auth": "key", "domain": site, "id": saved["id"]})
	if got := shell("grep -rl --exclude-dir=server 'OPENSSH PRIVATE KEY' /nyra /tmp /run /var/tmp 2>/dev/null || true"); got != "/nyra/panel/sites/a.test/git.json" {
		t.Errorf("the private key is in %s", got)
	}
	f.ok(t, "admin", "site.git.remove", object{"domain": site, "id": saved["id"]})
	file(root+"/temi/nuovo/index.html", "uno")
	gone("/nyra/data/sites/" + owner + "/git/" + saved["id"].(string) + ".git")

	// --- token via HTTPS
	private := object{"url": "https://git.test:8443/sito.git", "auth": "token", "username": "anna", "token": "sbagliato"}
	f.fails(t, "admin", "site.git.refs", private, "token non validi")
	f.fails(t, "admin", "site.git.refs", object{"url": private["url"]}, "privata")
	private["token"] = `s'egr$eto`
	f.ok(t, "admin", "site.git.refs", private)
	private["domain"], private["branch"], private["deploy"] = "b.test", "main", true
	saved = save(private)
	expect(saved["jobId"], "success", "sottomodulo")
	file("/nyra/www/b.test/index.html", "uno")
	if got := shell("grep -rlF --exclude-dir=server \"s'egr\" /nyra /tmp /run 2>/dev/null || true"); got != "/nyra/panel/sites/b.test/git.json" {
		t.Errorf("the token is in %s", got)
	}
	if strings.Contains(toJSON(repo("b.test")), "egr$eto") {
		t.Error("the token can be read back")
	}

	// --- app Node.js: si riavvia da sola dopo il deploy
	shell(`cd ` + dir + ` && git init -q app && cd app && echo 'require("http").createServer((q,r)=>r.end("versione 1")).listen(process.env.PORT,process.env.HOST)' >server.js && echo '{"name":"a","version":"1.0.0","scripts":{"build":"node -p 6*7 >build.txt"}}' >package.json && git add . && git commit -qm app && git clone -q --bare . /home/hoster/app.git && git remote add origin /home/hoster/app.git && chown -R hoster: /home/hoster`)
	f.ok(t, "admin", "site.create", object{"domain": "n.test", "kind": "node", "nodeVersion": node, "startCommand": "node server.js"})
	saved = save(object{"domain": "n.test", "url": "http://127.0.0.1:8070/app.git", "branch": "main", "deploy": true, "script": "npm install --no-audit --no-fund\nnpm run build --if-present"})
	expect(saved["jobId"], "success", "Riavvio l'app")
	file("/nyra/www/n.test/build.txt", "42")
	if got := shell("curl -s -H 'Host: n.test' http://127.0.0.1/"); got != "versione 1" {
		t.Errorf("the app answers %q", got)
	}

	// --- repository su questo server, aggiornata con git push
	f.ok(t, "admin", "site.create", object{"domain": "p.test", "kind": "static"})
	access := f.ok(t, "admin", "site.ssh.key.add", object{"domain": "p.test", "name": "io"}).(object)
	must(t, os.WriteFile(dir+"/push.key", []byte(access["privateKey"].(string)), 0o600))
	account := f.ok(t, "viewer", "site.ssh.get", object{"domain": "p.test"}).(object)["username"].(string)
	save(object{"domain": "p.test", "source": "push", "branch": "main", "script": "echo fatto >script.txt"})
	push := func(branch string) string {
		t.Helper()
		return shell("cd " + dir + "/app && GIT_SSH_COMMAND='ssh -i " + dir + "/push.key -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null' git push -f ssh://" +
			account + "@127.0.0.1" + repo("p.test")["pushPath"].(string) + " HEAD:" + branch + " 2>&1")
	}
	if got := push("main"); !strings.Contains(got, "Nyra ha ricevuto il push") {
		t.Errorf("unexpected answer to the push: %s", got)
	}
	pushed := func(count int) {
		t.Helper()
		for deadline := time.Now().Add(20 * time.Second); len(repo("p.test")["deployments"].([]any)) < count; time.Sleep(200 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("the push did not start a deployment")
			}
		}
		if got := wait(last("p.test")["id"]); got["state"] != "success" || got["trigger"] != "push" {
			t.Fatalf("unexpected deployment: %v", got)
		}
	}
	pushed(1)
	file("/nyra/www/p.test/script.txt", "fatto")
	shell("cd " + dir + "/app && echo due >due.txt && git add . && git commit -qm due")
	push("altro")
	time.Sleep(5 * time.Second)
	gone("/nyra/www/p.test/due.txt")
	push("main")
	pushed(2)
	file("/nyra/www/p.test/due.txt", "due")
	// togliere l'accesso SSH non rompe gli script di deploy
	f.ok(t, "admin", "site.ssh.key.remove", object{"domain": "p.test", "fingerprint": access["fingerprint"]})
	save(object{"domain": "p.test", "id": repo("p.test")["id"], "branch": "main", "script": "node -v"})
	expect(f.ok(t, "operator", "site.git.deploy", object{"domain": "p.test", "id": repo("p.test")["id"]}).(object)["jobId"], "success", "\nv")
}
