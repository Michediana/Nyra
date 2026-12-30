package sites

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestPHPSettings(t *testing.T) {
	n := func(value int) *int { return &value }
	on := true
	all := phpSettings{MemoryMB: n(512), ExecutionSeconds: n(600), UploadMB: n(200), InputVars: n(20000), Processes: n(20), DisplayErrors: &on}
	want := `php_value[memory_limit] = 512M
php_value[max_execution_time] = 600
php_value[max_input_time] = 600
php_value[upload_max_filesize] = 200M
php_value[post_max_size] = 208M
php_value[max_input_vars] = 20000
php_flag[display_errors] = on
`
	if got := all.poolConf(""); got != want {
		t.Errorf("got %s", got)
	}
	custom := "; php_value[max_input_vars] = 1\nphp_admin_value[memory_limit] = 99M\n php_flag[display_errors]=off\n"
	if got := all.poolConf(custom); strings.Contains(got, "memory_limit") || strings.Contains(got, "display_errors") || !strings.Contains(got, "max_input_vars") {
		t.Errorf("the custom directives should win: %s", got)
	}
	empty, long := record{}, record{PHP: &all}
	if empty.php().poolConf("") != "" || empty.webTimeout() != 300 || empty.phpProcesses() != 10 {
		t.Error("the defaults changed")
	}
	if long.webTimeout() != 600 || long.phpProcesses() != 20 {
		t.Error("the settings are ignored")
	}
	for value, want := range map[string]int{"128M": 128, "2g": 2048, "1048576": 1, "2048K": 2} {
		if got := megabytes(value); got == nil || *got != want {
			t.Errorf("%s: %v", value, got)
		}
	}
	for _, value := range []string{"-1", "", "x"} {
		if megabytes(value) != nil {
			t.Errorf("%q is not a size", value)
		}
	}
}

func TestPHPOtherSettings(t *testing.T) {
	t.Setenv("NYRA_HOME", t.TempDir())
	t.Setenv("NYRA_SITES_ROOT", t.TempDir())
	server := installed(t, "php", "8.5", "8.5.1")
	if err := os.WriteFile(server.Config("php.ini"), []byte("disable_functions = exec\nsession.cookie_httponly = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := &record{Domain: "a.test", PHP: &phpSettings{Other: map[string]string{"disabled": "system, exec", "cookieHttpOnly": "off",
		"cookieSameSite": "-", "reporting": "E_ALL & ~E_DEPRECATED", "session": "7200"}}}
	want := `php_value[session.gc_maxlifetime] = 7200
php_flag[session.cookie_httponly] = off
php_value[session.cookie_samesite] = ""
php_value[error_reporting] = E_ALL & ~E_DEPRECATED
php_admin_value[disable_functions] = exec,system
`
	got, err := r.phpConf(server, "")
	if err != nil || got != want {
		t.Errorf("%v\n%s", err, got)
	}
	if _, err := translatePool(got, 10, "LSPHP"); err != nil {
		t.Error(err)
	}
	if got, _ := r.phpConf(server, "php_value[session.gc_maxlifetime] = 60\n"); strings.Contains(got, "gc_maxlifetime") {
		t.Errorf("the custom directives should win: %s", got)
	}
	// il pannello legge sempre other, anche vuoto
	if text, _ := json.Marshal(phpSettings{Other: map[string]string{}}); !strings.Contains(string(text), `"other":{}`) {
		t.Errorf("missing other: %s", text)
	}
	// quelle di tutto il server, o valori che aggiungerebbero altre direttive
	for key, value := range map[string]string{"opcache": "256", "inventata": "1", "disabled": "exec\nuser = root", "timezone": "UTC\nx=1", "session": "1"} {
		r.PHP.Other = map[string]string{key: value}
		if got, err := r.phpConf(server, ""); err == nil {
			t.Errorf("%s=%q was accepted: %s", key, value, got)
		}
	}
}

func TestTranslatePool(t *testing.T) {
	got, err := translatePool("; nota\nphp_value[memory_limit] = 512M\nphp_admin_flag[display_errors] = on\nenv[A] = \"x\\y\"\npm = ondemand\npm.max_children = 4 ; pochi\n", 10, "FrankenPHP")
	if err != nil {
		t.Fatal(err)
	}
	if ini := got.ini.String(); ini != "memory_limit = 512M\ndisplay_errors = on\n" {
		t.Errorf("unexpected php.ini: %s", ini)
	}
	if environment := got.environment.String(); environment != "Environment=\"A=x\\\\y\"\n" || got.processes != 4 || got.requests != 0 {
		t.Errorf("unexpected options: %s %d %d", environment, got.processes, got.requests)
	}
	for _, line := range []string{"slowlog = /x", "memory_limit = 1G", "env[A B] = 1", "env[A=B] = 1", "pm.max_children = 0", "boh", "php_value = 3"} {
		if _, err := translatePool(line, 10, "FrankenPHP"); err == nil {
			t.Errorf("%s was accepted", line)
		}
	}
}
