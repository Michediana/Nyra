package contract

import (
	"crypto/rand"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func startDocker(t *testing.T, extraEnv ...string) filesystem {
	t.Helper()
	root := t.TempDir()
	return filesystem{start(t, append([]string{"NYRA_COMPOSE_ROOT=" + filepath.Join(root, "compose")}, extraEnv...)...), root}
}

// find cerca in una lista del risultato l'elemento con il campo indicato.
func find(result any, list, key, value string) object {
	for _, item := range result.(object)[list].([]any) {
		if item.(object)[key] == value {
			return item.(object)
		}
	}
	return nil
}

// TestDockerReal usa il Docker vero, solo se NYRA_TEST_DOCKER=1. Crea risorse
// con un nome univoco e tocca solo quelle; scarica busybox:stable.
func TestDockerReal(t *testing.T) {
	if os.Getenv("NYRA_TEST_DOCKER") != "1" {
		t.Skip("set NYRA_TEST_DOCKER=1 to use the real docker")
	}
	t.Parallel()
	f := startDocker(t)
	name := "nyra-test-" + strings.ToLower(rand.Text()[:10])
	container := name + "-web-1"
	t.Cleanup(func() {
		for _, args := range [][]string{
			{"rm", "-f", container}, {"network", "rm", name + "_default"}, {"network", "rm", name},
			{"volume", "rm", name}, {"rmi", name + ":1"},
		} {
			exec.Command("docker", args...).Run() // di norma è già tutto rimosso
		}
	})
	job := func(role, opType string, payload object) object {
		t.Helper()
		started := f.ok(t, role, opType, payload).(object)
		return f.waitJob(t, "docker.job", started["jobId"])
	}
	succeeds := func(job object, kind, subject string) {
		t.Helper()
		if job["state"] != "success" || job["kind"] != kind || job["subject"] != subject || job["error"] != nil {
			t.Fatalf("unexpected job: %v", job)
		}
	}

	info := f.ok(t, "viewer", "docker.info", object{}).(object)
	if info["installed"] != true || info["daemonRunning"] != true || info["composeAvailable"] != true ||
		info["version"] == nil || info["message"] != nil || len(info["registries"].([]any)) == 0 {
		t.Fatalf("unexpected info: %v", info)
	}

	succeeds(job("operator", "docker.image.pull", object{"reference": "busybox:stable"}), "image.pull", "busybox:stable")
	if got := job("operator", "docker.image.pull", object{"reference": "localhost:1/nyra:missing"}); got["state"] != "error" || got["error"] == nil {
		t.Errorf("unexpected job: %v", got)
	}
	if out, err := exec.Command("docker", "tag", "busybox:stable", name+":1").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	image := find(f.ok(t, "viewer", "docker.image.list", object{}), "images", "repository", name)
	if image == nil || image["tag"] != "1" || image["id"] == "" || image["size"] == "" || image["createdSince"] == "" {
		t.Errorf("unexpected image: %v", image)
	}
	f.ok(t, "admin", "docker.image.remove", object{"reference": name + ":1"})
	f.fails(t, "admin", "docker.image.remove", object{"reference": name + ":1"}, "No such image")

	f.ok(t, "operator", "docker.network.create", object{"name": name})
	networks := f.ok(t, "viewer", "docker.network.list", object{})
	if network := find(networks, "networks", "name", name); network == nil || network["driver"] != "bridge" || network["builtin"] != false {
		t.Errorf("unexpected network: %v", network)
	}
	if network := find(networks, "networks", "name", "host"); network == nil || network["builtin"] != true {
		t.Errorf("unexpected host network: %v", network)
	}
	f.ok(t, "admin", "docker.network.remove", object{"name": name})

	// volumi: gestione e file manager, con il container helper vero
	f.ok(t, "operator", "docker.volume.create", object{"name": name})
	if volume := find(f.ok(t, "viewer", "docker.volume.list", object{}), "volumes", "name", name); volume == nil || volume["driver"] != "local" {
		t.Errorf("unexpected volume: %v", volume)
	}
	root := "/@volumes/" + name
	f.ok(t, "admin", "fs.mkdir", object{"path": root, "name": "dir"})
	f.ok(t, "admin", "fs.write", object{"path": root, "name": "it's $(id) è.txt", "contentBase64": b64("ciao")})
	f.ok(t, "admin", "fs.copy", object{"source": root + "/it's $(id) è.txt", "destinationDir": root + "/dir"})
	f.ok(t, "admin", "fs.rename", object{"path": root + "/dir/it's $(id) è.txt", "newName": "b"})
	if read := f.ok(t, "admin", "fs.read", object{"path": root + "/dir/b"}).(object); read["contentBase64"] != b64("ciao") {
		t.Errorf("unexpected content: %v", read)
	}
	files := f.ok(t, "admin", "fs.list", object{"path": root})
	if got := names(files); got != "dir,it's $(id) è.txt" {
		t.Errorf("unexpected entries: %s", got)
	}
	if file := files.(object)["entries"].([]any)[1].(object); file["size"] != 4.0 || file["permissions"] != "-rw-r--r--" {
		t.Errorf("unexpected metadata: %v", file)
	}
	f.fails(t, "admin", "fs.delete", object{"path": root + "/dir"}, "not empty")
	f.fails(t, "admin", "fs.mkdir", object{"path": root, "name": "dir"}, "already exists")
	f.fails(t, "admin", "fs.read", object{"path": root + "/missing"}, "not found")
	f.ok(t, "admin", "fs.delete", object{"path": root + "/dir/b"})
	f.ok(t, "admin", "docker.volume.remove", object{"name": name})
	f.fails(t, "admin", "fs.list", object{"path": root}, "volume "+name+" not found")

	// compose e container
	project := object{"name": name}
	content := `services:
  web:
    image: busybox:stable
    stop_signal: SIGKILL
    command: ["sh", "-c", "echo to-stdout; echo to-stderr >&2; sleep 300"]
`
	f.ok(t, "admin", "docker.compose.write", object{"name": name, "content": content})
	if read := f.ok(t, "operator", "docker.compose.read", project).(object); read["content"] != content {
		t.Errorf("unexpected content: %v", read)
	}
	status := func(want string) {
		t.Helper()
		got := find(f.ok(t, "viewer", "docker.compose.list", object{}), "projects", "name", name)
		if got == nil || got["status"] != want {
			t.Errorf("want status %q, got %v", want, got)
		}
	}
	status("inattivo")
	succeeds(job("operator", "docker.compose.action", object{"name": name, "action": "up"}), "compose.up", name)
	status("running(1)")
	f.fails(t, "admin", "docker.compose.delete", project, "in esecuzione")

	got := find(f.ok(t, "viewer", "docker.container.list", object{}), "containers", "name", container)
	if got == nil || got["state"] != "running" || got["image"] != "busybox:stable" || len(got["id"].(string)) != 12 {
		t.Errorf("unexpected container: %v", got)
	}
	stats := find(f.ok(t, "viewer", "docker.stats", object{}), "stats", "name", container)
	if stats == nil || stats["id"] != got["id"] || !strings.HasSuffix(stats["cpuPercent"].(string), "%") || stats["memUsage"] == "" {
		t.Errorf("unexpected stats: %v", stats)
	}
	logs := f.ok(t, "viewer", "docker.container.logs", object{"id": container}).(object)["logs"].(string)
	if !strings.Contains(logs, "to-stdout\n") || !strings.Contains(logs, "to-stderr\n") {
		t.Errorf("unexpected logs: %q", logs)
	}
	f.fails(t, "viewer", "docker.container.logs", object{"id": name + "-nope"}, "No such container")

	f.ok(t, "operator", "docker.container.action", object{"id": container, "action": "stop"})
	status("exited(1)")
	f.ok(t, "operator", "docker.container.action", object{"id": container, "action": "start"})
	succeeds(job("operator", "docker.compose.action", object{"name": name, "action": "restart"}), "compose.restart", name)
	f.ok(t, "admin", "docker.container.action", object{"id": container, "action": "remove"})
	succeeds(job("operator", "docker.compose.action", object{"name": name, "action": "down"}), "compose.down", name)
	f.ok(t, "admin", "docker.compose.delete", project)
	f.fails(t, "admin", "docker.compose.delete", project, "non trovato")
	f.fails(t, "operator", "docker.compose.read", project, "non trovato")
	f.fails(t, "operator", "docker.compose.action", object{"name": name, "action": "up"}, "non trovato")
}

// Senza docker nel PATH: il pannello deve poterlo dire, e i file compose
// restano gestibili.
func TestDockerNotInstalled(t *testing.T) {
	t.Parallel()
	empty := t.TempDir()
	f := startDocker(t, "PATH="+empty, "Path="+empty)
	info := f.ok(t, "viewer", "docker.info", object{}).(object)
	if info["installed"] != false || info["daemonRunning"] != false || info["version"] != nil ||
		!strings.Contains(info["message"].(string), "installato") || len(info["registries"].([]any)) != 0 {
		t.Errorf("unexpected info: %v", info)
	}
	f.fails(t, "viewer", "docker.container.list", object{}, "non risulta installato")
	f.fails(t, "viewer", "fs.list", object{"path": "/@volumes"}, "")
	f.fails(t, "admin", "docker.network.remove", object{"name": "bridge"}, "reti predefinite")

	f.ok(t, "admin", "docker.compose.write", object{"name": "b", "content": "services: {}"})
	f.ok(t, "admin", "docker.compose.write", object{"name": "a", "content": "x"})
	f.ok(t, "admin", "docker.compose.write", object{"name": "a", "content": "services: {}"})
	projects := f.ok(t, "viewer", "docker.compose.list", object{}).(object)["projects"].([]any)
	if len(projects) != 2 || projects[0].(object)["name"] != "a" || projects[0].(object)["status"] != "inattivo" {
		t.Errorf("unexpected projects: %v", projects)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(f.root, "compose/a/docker-compose.yml"))
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("compose files must be private: %v %v", info, err)
		}
	}
	f.ok(t, "admin", "docker.compose.delete", object{"name": "a"})
	f.fails(t, "viewer", "docker.job", object{"jobId": "nope"}, "job non trovato")
}

func TestDockerInvalidNames(t *testing.T) {
	t.Parallel()
	f := startDocker(t)
	for _, name := range []string{"", "--help", "a b", "a;b", "../a", "a\n"} {
		f.fails(t, "admin", "docker.volume.create", object{"name": name}, "invalid request")
		f.fails(t, "admin", "docker.image.pull", object{"reference": name}, "invalid request")
		f.fails(t, "admin", "docker.container.action", object{"id": name, "action": "stop"}, "invalid request")
		f.fails(t, "admin", "docker.compose.write", object{"name": name, "content": "x"}, "invalid request")
	}
	f.fails(t, "admin", "docker.container.action", object{"id": "a", "action": "exec"}, "invalid request")
}

// I nomi non esistono: se un controllo mancasse, non succederebbe comunque nulla.
func TestDockerRoles(t *testing.T) {
	t.Parallel()
	f := startDocker(t)
	name := object{"name": "nyra-test-missing"}
	admin := map[string]object{
		"docker.image.remove":     {"reference": "nyra-test-missing"},
		"docker.network.remove":   name,
		"docker.volume.remove":    name,
		"docker.compose.write":    {"name": "nyra-test-missing", "content": "x"},
		"docker.compose.delete":   name,
		"docker.container.action": {"id": "nyra-test-missing", "action": "remove"},
	}
	for opType, payload := range admin {
		f.fails(t, "operator", opType, payload, "requires the admin role")
		f.fails(t, "viewer", opType, payload, " role")
	}
	operator := map[string]object{
		"docker.image.pull":       {"reference": "nyra-test-missing"},
		"docker.network.create":   name,
		"docker.volume.create":    name,
		"docker.container.action": {"id": "nyra-test-missing", "action": "stop"},
		"docker.compose.action":   {"name": "nyra-test-missing", "action": "up"},
	}
	for opType, payload := range operator {
		f.fails(t, "viewer", opType, payload, "requires the operator role")
	}
}

// packageList elenca i pacchetti del sistema come "dpkg -l", anche dove c'è rpm.
const packageList = `{ dpkg -l 2>/dev/null || rpm -qa --qf 'ii  %{NAME}\n'; }`

func onRHEL() bool {
	_, err := exec.LookPath("dnf")
	return err == nil
}

// installTools è il comando che installa programmi usati solo dai controlli.
func installTools(debian, rhel string) string {
	return "{ if command -v dnf >/dev/null; then dnf -y install " + rhel +
		"; else apt-get update && apt-get -o DPkg::Lock::Timeout=300 install -y --no-install-recommends " + debian + "; fi; }"
}
