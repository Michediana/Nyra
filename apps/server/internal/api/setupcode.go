package api

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"io/fs"
	"os"
	"strings"

	"nyra/server/internal/store"
)

// SetupCodeFile sta nella cartella dei dati.
const SetupCodeFile = "setup-code"

// SetupCode prepara il codice chiesto per creare il primo admin: senza, su un
// server pubblico lo creerebbe il primo che apre il pannello. Sta in un file
// leggibile solo da chi amministra la macchina, che sparisce quando non serve più.
func SetupCode(ctx context.Context, st *store.Store, file string) (string, error) {
	exists, err := st.HasUsers(ctx)
	if err != nil {
		return "", err
	}
	if exists {
		return "", removeSetupCode(file)
	}
	content, err := os.ReadFile(file)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	if code := strings.TrimSpace(string(content)); len(plainCode(code)) >= 16 {
		return code, nil
	}
	text := rand.Text() // 5 bit per carattere: 16 sono 80 bit
	code := text[:4] + "-" + text[4:8] + "-" + text[8:12] + "-" + text[12:16]
	if err := removeSetupCode(file); err != nil { // potrebbe avere altri permessi
		return "", err
	}
	return code, os.WriteFile(file, []byte(code+"\n"), 0o600)
}

func removeSetupCode(file string) error {
	if err := os.Remove(file); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func plainCode(code string) string {
	return strings.ToUpper(strings.NewReplacer("-", "", " ", "", "\n", "", "\r", "", "\t", "").Replace(code))
}

// validSetupCode rifiuta tutto se un codice non c'è.
func validSetupCode(want, got string) bool {
	want, got = plainCode(want), plainCode(got)
	return want != "" && subtle.ConstantTimeCompare([]byte(want), []byte(got)) == 1
}
