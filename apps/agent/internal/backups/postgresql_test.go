package backups

import "testing"

func TestSplitTOC(t *testing.T) {
	const list = ";\n; Archive created at 2026-12-30\n;     Format: CUSTOM\n;\n" +
		"6; 2615 16400 SCHEMA - negozio nyra:a:b\n" +
		"7; 2615 2200 SCHEMA - public nyra:a:b\n" +
		"2; 3079 16401 EXTENSION - pgcrypto \n" +
		"3400; 0 0 COMMENT - EXTENSION pgcrypto \n" +
		"3401; 0 0 COMMENT - SCHEMA negozio nyra:a:b\n" +
		"220; 1259 16439 TABLE public EXTENSION - finta nyra:a:b\n" +
		"3390; 0 16439 TABLE DATA public t nyra:a:b\n"
	admin, rest := splitTOC(list)
	if want := "6; 2615 16400 SCHEMA - negozio nyra:a:b\n2; 3079 16401 EXTENSION - pgcrypto \n"; admin != want {
		t.Errorf("loaded by the administrator:\n%s", admin)
	}
	if want := "3401; 0 0 COMMENT - SCHEMA negozio nyra:a:b\n220; 1259 16439 TABLE public EXTENSION - finta nyra:a:b\n" +
		"3390; 0 16439 TABLE DATA public t nyra:a:b\n"; rest != want {
		t.Errorf("loaded without privileges:\n%s", rest)
	}
}
