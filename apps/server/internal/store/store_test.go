package store

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestReopenKeepsData(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nyra.db")
	for i := range 2 { // la seconda apertura non deve ripetere le migrazioni
		st, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		created, err := st.CreateFirstAdmin(t.Context(), "id", "admin", "hash")
		if err != nil || created != (i == 0) {
			t.Fatalf("apertura %d: creato=%v err=%v", i, created, err)
		}
		st.Close()
	}
}

func TestExpiredSession(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "nyra.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	st.CreateFirstAdmin(t.Context(), "id", "admin", "hash")
	token, err := st.CreateSession(t.Context(), "id", "::1", "test")
	if err != nil {
		t.Fatal(err)
	}
	if user, _, err := st.UserBySession(t.Context(), token); err != nil || user.Username != "admin" {
		t.Fatalf("%v %v", user, err)
	}
	if _, err := st.db.Exec(`UPDATE sessions SET expires_at = 1`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.UserBySession(t.Context(), token); !errors.Is(err, ErrNotFound) {
		t.Errorf("sessione scaduta accettata: %v", err)
	}
}

func TestFailedLoginsDoNotPushOutSuccessfulOnes(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "nyra.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.RecordLogin(t.Context(), &User{ID: "1", Username: "mario"}, Login{Outcome: LoginOK})
	for range keptLogins + 5 {
		if err := s.RecordLogin(t.Context(), nil, Login{Outcome: LoginUnknownUser}); err != nil {
			t.Fatal(err)
		}
	}
	var failed int
	s.db.QueryRow(`SELECT count(*) FROM logins WHERE outcome <> 'ok'`).Scan(&failed)
	logins, err := s.Logins(t.Context(), "")
	if err != nil || failed != keptLogins || len(logins) != 51 || logins[50].Outcome != LoginOK {
		t.Errorf("falliti %d, mostrati %d: %v", failed, len(logins), err)
	}
}
