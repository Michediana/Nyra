package stack

import (
	"slices"
	"testing"
)

func TestPublishedExtensions(t *testing.T) {
	var list []published
	for _, name := range []string{"php8.5-imagick", "php8.5-imagick", "php8.5-imagick-dbgsym", "php8.5-dev", "php8.5-http-dev",
		"php8.5-cgi", "php8.5-pdo-sqlsrv", "php8.4-yaml", "php8.5", "php8.5-Strana"} {
		list = append(list, published{name: name})
	}
	if got := publishedExtensions(list, "php8.5-"); !slices.Equal(got, []string{"imagick", "pdo-sqlsrv"}) {
		t.Errorf("unexpected extensions: %v", got)
	}
}

func TestRequiredExtensions(t *testing.T) {
	depends := "php8.5-memcached\n  Depends: <phpapi-20250925>\n    php8.5-cgi\n    php8.5-cli\n  Depends: php8.5-common\n" +
		"  Depends: libc6\n |Depends: php8.5-igbinary\n  Depends: php8.5-msgpack\n  Depends: php8.5-msgpack\n"
	got := requiredExtensions(depends, "php8.5-", []string{"php8.5-common", "php8.5-memcached"})
	if !slices.Equal(got, []string{"php8.5-igbinary", "php8.5-msgpack"}) {
		t.Errorf("unexpected dependencies: %v", got)
	}
}

func TestParseModules(t *testing.T) {
	modules, problems := parseModules("[PHP Modules]\nCore\nimagick\nZend OPcache\n\n[Zend Modules]\nXdebug\nZend OPcache\n\n" +
		"\nWarning: PHP Startup: Unable to load dynamic library 'x.so' in Unknown on line 0\n" +
		"PHP Warning:  PHP Startup: Unable to load dynamic library 'y.so' in Unknown on line 0\n")
	if !slices.Equal(modules, []string{"Core", "imagick", "Xdebug", "Zend OPcache"}) {
		t.Errorf("unexpected modules: %v", modules)
	}
	if len(problems) != 2 {
		t.Errorf("unexpected problems: %q", problems)
	}
}
