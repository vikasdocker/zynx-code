package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"strings"

	"golang.org/x/crypto/scrypt"
)

func RandomHex(nBytes int) (string, error) {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil { return "", err }
	return hex.EncodeToString(b), nil
}

func UID(prefix string) (string, error) {
	h, err := RandomHex(12)
	if err != nil { return "", err }
	return prefix + "_" + h, nil
}

func HashPassword(password string, salt ...string) (string, error) {
	s := ""
	if len(salt) > 0 && salt[0] != "" { s = salt[0] } else {
		var err error
		s, err = RandomHex(16) // 16 bytes -> 32 hex chars, same as Node
		if err != nil { return "", err }
	}
	// Node passes salt as string (utf8 bytes of the hex string), not decoded hex.
	dk, err := scrypt.Key([]byte(password), []byte(s), 16384, 8, 1, 64)
	if err != nil { return "", err }
	return s + ":" + hex.EncodeToString(dk), nil
}

func VerifyPassword(password, stored string) bool {
	parts := strings.SplitN(stored, ":", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" { return false }
	salt, hashHex := parts[0], parts[1]
	want, err := hex.DecodeString(hashHex)
	if err != nil { return false }
	dk, err := scrypt.Key([]byte(password), []byte(salt), 16384, 8, 1, 64)
	if err != nil { return false }
	if len(dk) != len(want) { return false }
	return subtle.ConstantTimeCompare(dk, want) == 1
}

func HashToken(t string) string {
	sum := sha256.Sum256([]byte(t))
	return hex.EncodeToString(sum[:])
}

func NewAPIToken() (token, hash, prefix string, err error) {
	raw, err := RandomHex(24)
	if err != nil { return "", "", "", err }
	token = "zynx_" + raw
	hash = HashToken(token)
	prefix = token
	if len(prefix) > 12 { prefix = prefix[:12] }
	return token, hash, prefix, nil
}

func NewSessionToken() (string, error) { return RandomHex(32) }

func SanitizeUser(u interface{}) map[string]any {
	// generic helper not used; keep typed helpers in api
	return nil
}

func ValidatePassword(password string) error {
	if len(password) < 6 { return fmt.Errorf("Password must be at least 6 characters") }
	return nil
}
