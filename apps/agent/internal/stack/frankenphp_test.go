package stack

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestLatestFrankenPHP(t *testing.T) {
	list := []published{
		{"php-zts-cli", "8.5.9-3"}, {"php-zts-cli", "8.5.14-1"}, {"php-zts-cli", "8.5.15~rc1-1"},
		{"frankenphp", "1.9.9+php85-4"}, {"frankenphp", "1.14.3+php85-2"}, {"frankenphp", "1.14.3+php85-10"},
		{"frankenphp", "1.15.0~beta1+php85-1"}, {"php-zts-gd", "8.5.99-1"},
	}
	got := latestFrankenPHP(list, source{})
	if got == nil || got.Version != "8.5.14-1.14.3" || got.Series != "8.5" || got.source.pin != "1.14.3+php85-10" {
		t.Errorf("unexpected version: %+v", got)
	}
	if got := latestFrankenPHP(list[2:], source{}); got != nil {
		t.Errorf("a prerelease of PHP is offered: %+v", got)
	}
	// si aggiorna quando cambia anche uno solo dei due
	for _, newer := range []string{"8.5.14-1.14.4", "8.5.15-1.14.3", "8.5.14-1.15.0"} {
		if compare(newer, "8.5.14-1.14.3") <= 0 {
			t.Errorf("%s is not newer", newer)
		}
	}
	for _, series := range frankenphpSeries {
		if _, err := frankenphpKeys.ReadFile("keys/frankenphp-" + series[:1] + series[2:] + ".asc"); err != nil {
			t.Error(err)
		}
	}
}

func TestGatherSettings(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) {
		if err := errors.Join(os.MkdirAll(filepath.Dir(dir+"/"+name), 0o755), os.WriteFile(dir+"/"+name, []byte(content), 0o644)); err != nil {
			t.Fatal(err)
		}
	}
	write("php.ini", "[PHP]\nengine = On\n")
	write("conf.d/session.ini", "[session]\n; nota\nsession.save_path = \"/var/x\"\nsession.name = A\n")
	write("conf.d/soap.ini", "; priority=30\nextension=soap\n\n[soap]\r\nsoap.wsdl_cache_ttl=1\r\n")
	if err := gatherSettings(dir+"/php.ini", dir+"/conf.d"); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"php.ini":            "[PHP]\nengine = On\n\n[session]\nsession.name = A\n\n[soap]\nsoap.wsdl_cache_ttl=1\n",
		"conf.d/session.ini": "",
		"conf.d/soap.ini":    "; priority=30\nextension=soap\n",
	} {
		if got, _ := os.ReadFile(dir + "/" + name); string(got) != want {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
	}
}

func TestRelativeRunpath(t *testing.T) {
	for path, want := range map[string]string{
		"/usr/bin/frankenphp":                                 "$ORIGIN/../php",
		"/usr/lib/php-zts/lib/libz.so.1":                      "$ORIGIN/.",
		"/usr/lib/php-zts/modules/gd-zts-85.so":               "$ORIGIN/../lib",
		"/usr/lib/php-zts/lib/krb5/plugins/preauth/pkinit.so": "$ORIGIN/../../..",
	} {
		got, err := relativeRunpath(path)
		if err != nil || got != want || len(got) > len(frankenphpLibraries) {
			t.Errorf("%s: got %q, %v; want %q", path, got, err, want)
		}
	}
}

// TestSetRunpath: ciò che non è un programma resta com'è.
func TestSetRunpath(t *testing.T) {
	for _, content := range []string{"", "#!", "testo con /usr/lib/php-zts/lib"} {
		path := filepath.Join(t.TempDir(), "file")
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := setRunpath(path, frankenphpLibraries, "$ORIGIN"); err != nil {
			t.Error(err)
		}
		if got, _ := os.ReadFile(path); string(got) != content {
			t.Errorf("changed: %q", got)
		}
	}
}
