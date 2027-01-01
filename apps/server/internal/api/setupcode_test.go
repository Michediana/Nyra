package api

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"nyra/server/internal/store"
)

func TestSetupCode(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "nyra.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	file := filepath.Join(t.TempDir(), "setup-code")
	code, err := SetupCode(t.Context(), st, file)
	if err != nil || len(code) != 19 {
		t.Fatalf("codice inatteso: %q %v", code, err)
	}
	if again, _ := SetupCode(t.Context(), st, file); again != code {
		t.Errorf("un riavvio non deve cambiare il codice: %q, prima %q", again, code)
	}
	if !validSetupCode(code, " "+strings.ToLower(strings.ReplaceAll(code, "-", ""))+"\n") {
		t.Error("trattini, spazi e minuscole non devono contare")
	}
	for _, wrong := range []string{"", "-", code[:18], code + "A"} {
		if validSetupCode(code, wrong) || validSetupCode("", wrong) {
			t.Errorf("accettato %q", wrong)
		}
	}
	if _, err := st.CreateFirstAdmin(t.Context(), "1", "admin", "x"); err != nil {
		t.Fatal(err)
	}
	if code, err := SetupCode(t.Context(), st, file); code != "" || err != nil {
		t.Errorf("con un admin il codice non serve: %q %v", code, err)
	}
	if _, err := os.Stat(file); err == nil {
		t.Error("il file doveva sparire")
	}
}
