package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

// Kept low on purpose for small VPS and NAS boxes.
const (
	argonMemory    = 19 * 1024 // KiB
	argonTime      = 2
	argonThreads   = 1
	argonKeyLen    = 32
	argonSaltLen   = 16
	minPasswordLen = 6
	maxPasswordLen = 256
)

// Password errors:
//   - ErrInvalidHash: a stored hash is not in the format hashPassword writes,
//     which means corrupt data rather than a wrong password.
//   - ErrWeakPassword: a new password has fewer than 6 characters, or lacks a
//     letter, a digit or a symbol.
//   - ErrPasswordTooLong: a new password has more than 256 characters.
var (
	ErrInvalidHash     = errors.New("password: invalid hash format")
	ErrWeakPassword    = errors.New("password: weak password")
	ErrPasswordTooLong = errors.New("password: password too long")
)

// hashPassword returns a self-describing string:
// $argon2id$v=19$m=19456,t=2,p=1$<salt>$<hash>
func hashPassword(password string) (string, error) {
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	b64 := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, argonMemory, argonTime, argonThreads,
		b64.EncodeToString(salt), b64.EncodeToString(key)), nil
}

// verifyPassword checks password against a hash made by hashPassword.
func verifyPassword(password, encoded string) (bool, error) {
	n := utf8.RuneCountInString(password)
	if n < minPasswordLen || n > maxPasswordLen {
		return false, nil // cannot match any stored password
	}
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false, ErrInvalidHash
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return false, ErrInvalidHash
	}
	var mem, t uint32
	var p uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &mem, &t, &p); err != nil {
		return false, ErrInvalidHash
	}
	b64 := base64.RawStdEncoding
	salt, err := b64.DecodeString(parts[4])
	if err != nil {
		return false, ErrInvalidHash
	}
	want, err := b64.DecodeString(parts[5])
	if err != nil {
		return false, ErrInvalidHash
	}
	//nolint:gosec // G115: want is decoded from a stored hash, far below 4 GiB.
	got := argon2.IDKey([]byte(password), salt, t, mem, p, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

// CheckPassword returns why password cannot be that of an account: ErrWeakPassword or
// ErrPasswordTooLong, or nil. The installer asks it while the password is typed.
func CheckPassword(password string) error {
	var letter, digit, symbol bool
	for _, l := range password {
		switch {
		case unicode.IsLetter(l):
			letter = true
		case unicode.IsDigit(l):
			digit = true
		case unicode.IsPunct(l), unicode.IsSymbol(l):
			symbol = true
		}
	}
	n := utf8.RuneCountInString(password)
	if n > maxPasswordLen {
		return ErrPasswordTooLong
	}
	if n < minPasswordLen || !letter || !digit || !symbol {
		return ErrWeakPassword
	}
	return nil
}
