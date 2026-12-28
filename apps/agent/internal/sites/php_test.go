package sites

import (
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
