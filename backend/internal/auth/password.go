package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strings"

	"golang.org/x/crypto/argon2"
)

// Argon2id parameters follow the OWASP minimum configuration:
// 19 MiB memory, 2 iterations, 1 degree of parallelism, 16-byte salt,
// 32-byte output.
const (
	Argon2Memory      = 19 * 1024 // 19 MiB in KiB
	Argon2Iterations  = 2
	Argon2Parallelism = 1
	Argon2SaltLength  = 16
	Argon2KeyLength   = 32
	argon2Version     = 19
)

var errInvalidHash = errors.New("invalid password hash")

// HashPassword returns a PHC-encoded argon2id hash of the password with a
// random 16-byte salt:
// $argon2id$v=19$m=19456,t=2,p=1$<base64 salt>$<base64 hash>
func HashPassword(password string) (string, error) {
	salt := make([]byte, Argon2SaltLength)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return "", err
	}

	hash := argon2.IDKey([]byte(password), salt, Argon2Iterations, Argon2Memory, Argon2Parallelism, Argon2KeyLength)
	return encodeHash(salt, hash), nil
}

// VerifyPassword checks a password against a PHC-encoded argon2id hash.
func VerifyPassword(encodedHash, password string) (bool, error) {
	params, salt, hash, err := parseHash(encodedHash)
	if err != nil {
		return false, errInvalidHash
	}

	computed := argon2.IDKey([]byte(password), salt, params.iterations, params.memory, params.parallelism, uint32(len(hash)))
	if subtle.ConstantTimeCompare(computed, hash) != 1 {
		return false, nil
	}
	return true, nil
}

// RandomHex returns n random bytes encoded as hexadecimal.
func RandomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := io.ReadFull(rand.Reader, b); err != nil {
		return "", err
	}
	return hexEncode(b), nil
}

type argon2Params struct {
	memory      uint32
	iterations  uint32
	parallelism uint8
}

func encodeHash(salt, hash []byte) string {
	return fmt.Sprintf(
		"$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2Version,
		Argon2Memory,
		Argon2Iterations,
		Argon2Parallelism,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(hash),
	)
}

func parseHash(encodedHash string) (argon2Params, []byte, []byte, error) {
	parts := strings.Split(encodedHash, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" || parts[2] != fmt.Sprintf("v=%d", argon2Version) {
		return argon2Params{}, nil, nil, errInvalidHash
	}

	paramsPart := parts[3]
	expectedParams := fmt.Sprintf("m=%d,t=%d,p=%d", Argon2Memory, Argon2Iterations, Argon2Parallelism)
	if paramsPart != expectedParams {
		return argon2Params{}, nil, nil, errInvalidHash
	}

	var p argon2Params
	if _, err := fmt.Sscanf(paramsPart, "m=%d,t=%d,p=%d", &p.memory, &p.iterations, &p.parallelism); err != nil {
		return argon2Params{}, nil, nil, errInvalidHash
	}
	if p.memory != Argon2Memory || p.iterations != Argon2Iterations || p.parallelism != Argon2Parallelism {
		return argon2Params{}, nil, nil, errInvalidHash
	}

	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(salt) != Argon2SaltLength {
		return argon2Params{}, nil, nil, errInvalidHash
	}

	hash, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(hash) != Argon2KeyLength {
		return argon2Params{}, nil, nil, errInvalidHash
	}

	return p, salt, hash, nil
}

func hexEncode(b []byte) string {
	const chars = "0123456789abcdef"
	out := make([]byte, len(b)*2)
	for i, v := range b {
		out[i*2] = chars[v>>4]
		out[i*2+1] = chars[v&0x0f]
	}
	return string(out)
}
