// Package auth verifica password e codici 2FA.
package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"runtime/debug"
	"strings"
	"sync"

	"golang.org/x/crypto/argon2"
)

// Stessi parametri con cui sono stati creati gli hash esistenti.
const (
	argonMemory  = 19456 // KiB
	argonTime    = 2
	argonThreads = 1
	argonKeyLen  = 32
)

// argonMu: ogni calcolo occupa 19 MiB, quindi se ne esegue uno alla volta.
var argonMu sync.Mutex

func deriveKey(password string, salt []byte, time, memory uint32, threads uint8, length uint32) []byte {
	argonMu.Lock()
	defer argonMu.Unlock()
	key := argon2.IDKey([]byte(password), salt, time, memory, threads, length)
	// i login sono rari: conviene restituire subito quella memoria al sistema
	debug.FreeOSMemory()
	return key
}

func HashPassword(password string) string {
	salt := make([]byte, 16)
	rand.Read(salt)
	key := deriveKey(password, salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, argonMemory, argonTime,
		argonThreads, base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key))
}

// NoUserHash si verifica quando l'utente non esiste: così la risposta ci mette
// quanto con uno vero, e il tempo non rivela quali username esistono.
var NoUserHash = fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, argonMemory, argonTime,
	argonThreads, base64.RawStdEncoding.EncodeToString(make([]byte, 16)),
	base64.RawStdEncoding.EncodeToString(make([]byte, argonKeyLen)))

func VerifyPassword(hash, password string) (bool, error) {
	parts := strings.Split(hash, "$")
	if len(parts) != 6 || parts[1] != "argon2id" || parts[2] != fmt.Sprintf("v=%d", argon2.Version) {
		return false, errors.New("formato dell'hash non supportato")
	}
	var memory, time uint32
	var threads uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memory, &time, &threads); err != nil {
		return false, err
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false, err
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil {
		return false, err
	}
	got := deriveKey(password, salt, time, memory, threads, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}
