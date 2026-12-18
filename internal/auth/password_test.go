package auth

import (
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"testing"

	"golang.org/x/crypto/argon2"
)

// hashWith returns the base64 argon2id key for password with explicit parameters.
func hashWith(t *testing.T, password, salt string, time, memory uint32, threads uint8, keyLen uint32) string {
	t.Helper()
	key := argon2.IDKey([]byte(password), []byte(salt), time, memory, threads, keyLen)
	return base64.RawStdEncoding.EncodeToString(key)
}

func TestHashPasswordFormat(t *testing.T) {
	encoded, err := hashPassword("correct horse battery staple 1!")
	if err != nil {
		t.Fatalf("hashPassword: %v", err)
	}
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 {
		t.Fatalf("hash %q has %d parts, want 6", encoded, len(parts))
	}
	wantParams := fmt.Sprintf("m=%d,t=%d,p=%d", argonMemory, argonTime, argonThreads)
	if parts[1] != "argon2id" || parts[2] != "v=19" || parts[3] != wantParams {
		t.Errorf("hash header = %q, want $argon2id$v=19$%s", strings.Join(parts[:4], "$"), wantParams)
	}
}

func TestHashPasswordUsesRandomSalt(t *testing.T) {
	a, err := hashPassword("same password 1!")
	if err != nil {
		t.Fatal(err)
	}
	b, err := hashPassword("same password 1!")
	if err != nil {
		t.Fatal(err)
	}
	if a == b {
		t.Errorf("two hashes of the same password are equal: %q", a)
	}
}

func TestVerifyPassword(t *testing.T) {
	const password = "Tr0ub4dor&3-extra"
	encoded, err := hashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name     string
		password string
		want     bool
	}{
		{"correct", password, true},
		{"wrong", "Tr0ub4dor&4-extra", false},
		{"empty", "", false},
		{"case differs", strings.ToUpper(password), false},
		{"trailing space", password + " ", false},
		{"prefix", password[:len(password)-1], false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := verifyPassword(tt.password, encoded)
			if err != nil {
				t.Fatalf("verifyPassword: %v", err)
			}
			if got != tt.want {
				t.Errorf("verifyPassword(%q) = %v, want %v", tt.password, got, tt.want)
			}
		})
	}
}

// A hash made with other argon2 parameters must still verify, since the
// parameters are read from the hash itself.
func TestVerifyPasswordReadsParamsFromHash(t *testing.T) {
	// Salt is base64("somesaltsomesalt"); params differ from the package defaults.
	const encoded = "$argon2id$v=19$m=16,t=1,p=1$c29tZXNhbHRzb21lc2FsdA$"
	key := hashWith(t, "password", "somesaltsomesalt", 1, 16, 1, 16)
	ok, err := verifyPassword("password", encoded+key)
	if err != nil || !ok {
		t.Errorf("verifyPassword with custom params = %v, %v; want true, nil", ok, err)
	}
}

func TestVerifyPasswordInvalidHash(t *testing.T) {
	valid, err := hashPassword("whatever password 1!")
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(valid, "$")
	with := func(i int, v string) string {
		p := append([]string(nil), parts...)
		p[i] = v
		return strings.Join(p, "$")
	}
	tests := []struct {
		name    string
		encoded string
	}{
		{"empty", ""},
		{"too few parts", "$argon2id$v=19$m=1,t=1,p=1$salt"},
		{"too many parts", valid + "$extra"},
		{"wrong algorithm", with(1, "argon2i")},
		{"bcrypt hash", "$2a$10$N9qo8uLOickgx2ZMRZoMyeIjZAgcfl7p92ldGxad68LJZdL17lhWy"},
		{"bad version format", with(2, "version=19")},
		{"unsupported version", with(2, "v=16")},
		{"bad params", with(3, "m=x,t=1,p=1")},
		{"missing params", with(3, "")},
		{"bad salt base64", with(4, "!!!")},
		{"bad key base64", with(5, "!!!")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ok, err := verifyPassword("whatever password 1!", tt.encoded)
			if !errors.Is(err, ErrInvalidHash) {
				t.Errorf("verifyPassword(_, %q) error = %v, want ErrInvalidHash", tt.encoded, err)
			}
			if ok {
				t.Errorf("verifyPassword(_, %q) = true on invalid hash", tt.encoded)
			}
		})
	}
}

func TestVerifyPasswordStrength(t *testing.T) {
	tests := []struct {
		name     string
		password string
		want     error
	}{
		{"strong", "correct-horse-42", nil},
		{"exactly min length", strings.Repeat("a", minPasswordLen-2) + "1!", nil},
		{"one under min length", strings.Repeat("a", minPasswordLen-3) + "1!", ErrWeakPassword},
		{"empty", "", ErrWeakPassword},
		{"no digit", "abcdefghijk!", ErrWeakPassword},
		{"no letter", "12345678901!", ErrWeakPassword},
		{"no symbol", "abcdefghij12", ErrWeakPassword},
		{"spaces are not symbols", "abcdefghij 1", ErrWeakPassword},
		{"symbol category counts", "abcdefghij1$", nil},
		{"math symbol counts", "abcdefghij1+", nil},
		{"non-latin letters", "пароль-надежный7", nil},
		{"min length counts runes not bytes", strings.Repeat("ç", minPasswordLen-2) + "1!", nil},
		{"multibyte under min length", strings.Repeat("ç", minPasswordLen-3) + "1!", ErrWeakPassword},
		{"exactly max length", "a1!" + strings.Repeat("x", maxPasswordLen-3), nil},
		{"one over max length", "a1!" + strings.Repeat("x", maxPasswordLen-2), ErrPasswordTooLong},
		{"max length counts runes not bytes", "a1!" + strings.Repeat("ç", maxPasswordLen-3), nil},
		{"multibyte one over max length", "a1!" + strings.Repeat("ç", maxPasswordLen-2), ErrPasswordTooLong},
		{"too long and weak", strings.Repeat("a", maxPasswordLen+1), ErrPasswordTooLong},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := verifyPasswordStrength(tt.password); !errors.Is(err, tt.want) {
				t.Errorf("verifyPasswordStrength(%q) = %v, want %v", tt.password, err, tt.want)
			}
		})
	}
}
