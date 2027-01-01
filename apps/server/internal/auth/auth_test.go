package auth

import (
	"testing"
	"time"
)

func TestPassword(t *testing.T) {
	// creato da @node-rs/argon2, usato dalla versione Node del server
	const legacy = "$argon2id$v=19$m=19456,t=2,p=1$IvN6oVT41bH8dECs7liHxA$dcJ4mvj1Zv1sG7QfKNtyX/mm0S62RyURwuqRRQQ3WSI"
	for _, hash := range []string{legacy, HashPassword("password-di-prova")} {
		if ok, err := VerifyPassword(hash, "password-di-prova"); !ok || err != nil {
			t.Errorf("password corretta rifiutata: %v %v", ok, err)
		}
		if ok, _ := VerifyPassword(hash, "sbagliata"); ok {
			t.Error("password sbagliata accettata")
		}
	}
	if ok, err := VerifyPassword(NoUserHash, ""); ok || err != nil {
		t.Errorf("l'hash di chi non esiste deve essere leggibile e non valere: %v %v", ok, err)
	}
	if _, err := VerifyPassword("non-un-hash", "x"); err == nil {
		t.Error("hash malformato accettato")
	}
}

func TestTOTP(t *testing.T) {
	// vettori di RFC 6238, ridotti a 6 cifre
	const secret = "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"
	for unix, code := range map[int64]string{59: "287082", 1111111109: "081804", 20000000000: "353130"} {
		if !VerifyTOTP(secret, code, time.Unix(unix, 0)) {
			t.Errorf("codice %s rifiutato", code)
		}
		if !VerifyTOTP(secret, code, time.Unix(unix+30, 0)) {
			t.Errorf("codice %s rifiutato con l'orologio avanti di 30 secondi", code)
		}
		if VerifyTOTP(secret, code, time.Unix(unix+60, 0)) {
			t.Errorf("codice %s scaduto accettato", code)
		}
	}
	if VerifyTOTP(secret, "", time.Unix(59, 0)) || VerifyTOTP("", "287082", time.Unix(59, 0)) {
		t.Error("codice o segreto vuoto accettato")
	}
}
