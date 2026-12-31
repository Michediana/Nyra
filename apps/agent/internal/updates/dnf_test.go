package updates

import "testing"

func TestParseDNF(t *testing.T) {
	list := parseDNF("curl|x86_64|0:7.76.1-31.el9_6\nkernel-core|x86_64|5.14.0-600.el9\nzlib|x86_64|1.2.11-41.el9\nzlib|x86_64|1.2.11-41.el9\n",
		"\nkernel-core|x86_64|5.14.0-599.el9\n",
		"curl|x86_64|7.76.1-29.el9_4\nzlib|i686|1.2.11-39.el9\ngpg-pubkey|(none)|1-2\n")
	if len(list) != 3 {
		t.Fatalf("got %+v", list)
	}
	if first := list[0]; first.Name != "kernel-core" || !first.Security || first.Current != nil {
		t.Errorf("security first: %+v", first)
	}
	if curl := list[1]; curl.Next != "7.76.1-31.el9_6" || curl.Current == nil || *curl.Current != "7.76.1-29.el9_4" || curl.Security {
		t.Errorf("curl: %+v", curl)
	}
	if zlib := list[2]; zlib.Current != nil {
		t.Errorf("another architecture is not the installed one: %+v", zlib)
	}
}
