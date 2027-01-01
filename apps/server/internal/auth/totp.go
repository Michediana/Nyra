package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net/url"
	"time"
)

const (
	totpPeriod        = 30
	recoveryCodeCount = 8
)

var totpEncoding = base32.StdEncoding.WithPadding(base32.NoPadding)

func NewTOTPSecret() string {
	secret := make([]byte, 20)
	rand.Read(secret)
	return totpEncoding.EncodeToString(secret)
}

func TOTPURI(username, secret string) string {
	return fmt.Sprintf("otpauth://totp/Nyra:%s?secret=%s&issuer=Nyra", url.PathEscape(username), secret)
}

// VerifyTOTP controlla un codice a 6 cifre secondo RFC 6238. Valgono anche il
// precedente e il successivo: l'orologio del telefono può essere un po' sfasato.
func VerifyTOTP(secret, code string, now time.Time) bool {
	key, err := totpEncoding.DecodeString(secret)
	if err != nil || len(key) == 0 {
		return false
	}
	valid := 0
	for _, step := range []int64{-1, 0, 1} {
		mac := hmac.New(sha1.New, key)
		binary.Write(mac, binary.BigEndian, uint64(now.Unix()/totpPeriod+step))
		sum := mac.Sum(nil)
		offset := sum[len(sum)-1] & 0x0f
		value := binary.BigEndian.Uint32(sum[offset:]) & 0x7fffffff
		expected := fmt.Sprintf("%06d", value%1_000_000)
		valid |= subtle.ConstantTimeCompare([]byte(expected), []byte(code))
	}
	return valid == 1
}

func NewRecoveryCodes() []string {
	codes := make([]string, recoveryCodeCount)
	for i := range codes {
		raw := make([]byte, 5)
		rand.Read(raw)
		text := hex.EncodeToString(raw)
		codes[i] = text[:5] + "-" + text[5:]
	}
	return codes
}
