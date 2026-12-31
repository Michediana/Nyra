package stack

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestCompareRPM(t *testing.T) {
	for _, order := range [][2]string{ // il primo è più vecchio
		{"1.9", "1.10"}, {"1.0~rc1", "1.0"}, {"1.0", "1.0^git1"}, {"1.0^git1", "1.0.1"}, {"1.0a", "1.0.1"}, {"1.0", "1.0.1"},
		{"4.el9", "4.el9_5.4"}, {"4.el9_5.4", "4.el9_5.10"}, {"007", "8"},
	} {
		if compareRPM(order[0], order[1]) >= 0 || compareRPM(order[1], order[0]) <= 0 {
			t.Errorf("%s is not older than %s", order[0], order[1])
		}
	}
	if compareRPM("1.0-1", "1.0_1") != 0 || compareRPM("1.05", "1.5") != 0 {
		t.Error("separators and leading zeros do not count")
	}
}

const primary = `<?xml version="1.0"?>
<metadata xmlns="http://linux.duke.edu/metadata/common" xmlns:rpm="http://linux.duke.edu/metadata/rpm" packages="2">
<package type="rpm"><name>app</name><arch>ARCH</arch><version epoch="0" ver="1.2.3" rel="1.el9"/>
<time file="2" build="1700000000"/><location href="Packages/app-1.2.3-1.el9.rpm"/>
<format><rpm:provides><rpm:entry name="app"/></rpm:provides><rpm:requires><rpm:entry name="libx.so.1()(64bit)"/></rpm:requires></format></package>
<package type="rpm"><name>app</name><arch>s390x</arch><version epoch="0" ver="1.2.3" rel="1.el9"/><location href="x"/></package>
</metadata>`

func TestParseRPMIndex(t *testing.T) {
	list, err := parseRPMIndex(strings.NewReader(strings.ReplaceAll(primary, "ARCH", rpmArch())), "https://repo.test")
	if err != nil || len(list) != 1 {
		t.Fatalf("got %+v, %v", list, err)
	}
	p := list[0]
	if p.id() != "app-1.2.3-1.el9."+rpmArch() || p.url != "https://repo.test/Packages/app-1.2.3-1.el9.rpm" || p.built != 1700000000 ||
		len(p.requires) != 1 || p.requires[0] != "libx.so.1()(64bit)" {
		t.Errorf("unexpected package: %+v", p)
	}
}

func TestNewRPMSetPrefersStable(t *testing.T) {
	list := []rpmPackage{{name: "x", version: "2.0"}, {name: "x", version: "2.1~rc1"}, {name: "x", version: "1.0"}, {name: "y", version: "1.0~rc1"}, {name: "y", version: "1.0~rc2"}}
	if set := newRPMSet(list, ""); set["x"].version != "2.0" || set["y"].version != "1.0~rc2" {
		t.Errorf("chosen: %v", set)
	}
}

func TestChooseRPM(t *testing.T) {
	item := func(name, version, provides, requires string) rpmPackage {
		return rpmPackage{name: name, version: version, release: "1", provides: strings.Fields(provides), requires: strings.Fields(requires)}
	}
	list := []rpmPackage{
		item("app", "1.0", "", "libold.so"), item("app", "2.0", "", "app-libs liba.so libskip.so"), item("app", "3.0", "", ""),
		item("app-libs", "2.0", "liba.so", "libb.so"), item("app-libs", "3.0", "liba.so", ""),
		item("app-memcached", "9", "", "app-igbinary libm.so"), item("app-igbinary", "5", "", ""), item("app-devel", "2.0", "libm.so", ""),
	}
	app := &recipe{Name: "App", packages: always("^app(-libs)?$"), skip: regexp.MustCompile("^libskip"), extensions: func(string) string { return "app-" }}
	wanted := Version{Version: "2.0", source: source{pin: "2.0-1"}}
	chosen, missing, err := chooseRPM(app, wanted, []string{"memcached"}, list)
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, p := range chosen {
		names = append(names, p.name+"="+p.version)
	}
	if got := strings.Join(names, " "); got != "app=2.0 app-libs=2.0 app-memcached=9 app-igbinary=5" {
		t.Errorf("chosen: %s", got)
	}
	if got := strings.Join(missing, " "); got != "libb.so libm.so" {
		t.Errorf("missing: %s", got)
	}
	if _, _, err := chooseRPM(app, wanted, []string{"nope"}, list); err == nil {
		t.Error("an unknown extension was accepted")
	}
	wanted.source.pin = "9-9"
	if _, _, err := chooseRPM(app, wanted, nil, list); err == nil {
		t.Error("a version no longer published was accepted")
	}
}

func TestFrankenPHPKeep(t *testing.T) {
	keep := frankenphpKeep("8.5")
	for version, want := range map[string]bool{"1.14.3_85": true, "1.14.3_84": false, "6.4.0_85.12+ext": true, "8.5.14": true, "8.4.29": false, "2.15.4": true, "8.5.15~rc1": false, "3.2.17~rc1_85": true, "3.2.17~rc1_84": false, "3.2.17_85.12+ext~rc1": true, "3.4.0_85~rc7": false} {
		if got := keep(rpmPackage{name: "php-zts-x", version: version, release: "1"}); got != want {
			t.Errorf("%s: %v", version, got)
		}
	}
}

func TestMoveSettings(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{
		"etc/php.ini":              "[PHP]\n",
		"etc/php.d/20-gd.ini":      "extension=gd\ngd.jpeg_ignore_warning=1\n",
		"etc/php.d/01-ioncube.ini": "zend_extension = \"/opt/remi/php84/root/usr/lib64/php/modules/ioncube_loader_lin_8.4.so\"\n",
	} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := moveSettings(dir+"/etc", dir+"/lib/8.4", dir+"/conf/8.4"); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"lib/8.4/php.ini-production":             "gd.jpeg_ignore_warning=1",
		"conf/8.4/mods-available/20-gd.ini":      "extension=gd\n",
		"conf/8.4/mods-available/01-ioncube.ini": "zend_extension = ioncube_loader_lin_8.4.so\n",
	} {
		if got, err := os.ReadFile(filepath.Join(dir, name)); err != nil || !strings.Contains(string(got), want) {
			t.Errorf("%s: %q %v", name, got, err)
		}
	}
}
