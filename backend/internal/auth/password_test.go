package auth

import (
	"strings"
	"testing"
)

const testPassword = "correct-horse-battery-staple"

func TestHashPasswordRoundtrip(t *testing.T) {
	hash, err := HashPassword(testPassword)
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}

	if !strings.HasPrefix(hash, "$argon2id$v=19$") {
		t.Errorf("hash prefix = %q, want $argon2id$v=19$", hash[:min(len(hash), 20)])
	}
	if !strings.Contains(hash, "$m=19456,t=2,p=1$") {
		t.Errorf("hash params missing in %q", hash)
	}

	ok, err := VerifyPassword(hash, testPassword)
	if err != nil {
		t.Fatalf("VerifyPassword: %v", err)
	}
	if !ok {
		t.Fatal("VerifyPassword returned false for correct password")
	}

	ok, err = VerifyPassword(hash, "wrong-password")
	if err != nil {
		t.Fatalf("VerifyPassword: %v", err)
	}
	if ok {
		t.Fatal("VerifyPassword returned true for wrong password")
	}
}

func TestHashPasswordUniqueSalts(t *testing.T) {
	h1, err := HashPassword(testPassword)
	if err != nil {
		t.Fatal(err)
	}
	h2, err := HashPassword(testPassword)
	if err != nil {
		t.Fatal(err)
	}
	if h1 == h2 {
		t.Fatal("expected unique salts, got identical hashes")
	}
}

func TestVerifyPasswordRejectsInvalidHash(t *testing.T) {
	invalid := []string{
		"not-a-hash",
		"$argon2id$v=19$bad",
		"$argon2id$v=19$m=65536,t=2,p=1$c29tZXNhbHQ",
		"$argon2id$v=19$m=196608,t=2,p=1$c29tZXNhbHQ$AAAA",
		"",
	}
	for _, bad := range invalid {
		ok, err := VerifyPassword(bad, testPassword)
		if err == nil {
			t.Errorf("VerifyPassword(%q) expected error, got ok=%v", bad[:min(20, len(bad))], ok)
		}
		if ok {
			t.Errorf("VerifyPassword(%q) returned true", bad[:min(20, len(bad))])
		}
	}
}

func TestHashPasswordStructure(t *testing.T) {
	hash, err := HashPassword(testPassword)
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}

	// Must start with $
	if !strings.HasPrefix(hash, "$") {
		t.Fatalf("hash must start with $, got %q", hash[:min(5, len(hash))])
	}

	// Must have exact PHC format: $argon2id$v=19$m=19456,t=2,p=1$<salt>$<hash>
	parts := strings.Split(hash, "$")
	if len(parts) != 6 {
		t.Fatalf("hash must have 6 parts, got %d: %v", len(parts), parts)
	}
	if parts[0] != "" {
		t.Errorf("part 0 must be empty, got %q", parts[0])
	}
	if parts[1] != "argon2id" {
		t.Errorf("part 1 must be argon2id, got %q", parts[1])
	}
	if parts[2] != "v=19" {
		t.Errorf("part 2 must be v=19, got %q", parts[2])
	}
	if parts[3] != "m=19456,t=2,p=1" {
		t.Errorf("part 3 must be m=19456,t=2,p=1, got %q", parts[3])
	}
	if len(parts[4]) == 0 {
		t.Error("part 4 (salt) must not be empty")
	}
	if len(parts[5]) == 0 {
		t.Error("part 5 (hash) must not be empty")
	}
}

func TestVerifyPasswordExactParams(t *testing.T) {
	// Create a valid hash with correct params
	hash, err := HashPassword(testPassword)
	if err != nil {
		t.Fatal(err)
	}

	// Correct password must succeed
	ok, err := VerifyPassword(hash, testPassword)
	if err != nil {
		t.Fatalf("VerifyPassword correct: %v", err)
	}
	if !ok {
		t.Fatal("correct password rejected")
	}

	// Wrong password must fail
	ok, err = VerifyPassword(hash, "wrong")
	if err != nil {
		t.Fatalf("VerifyPassword wrong: %v", err)
	}
	if ok {
		t.Fatal("wrong password accepted")
	}
}

func TestVerifyPasswordRejectsMalformedParams(t *testing.T) {
	// Trailing characters in params
	malformed := []string{
		"$argon2id$v=19$m=19456,t=2,p=1extra$salt$hash",
		"$argon2id$v=19$m=19456,t=2,p=1 $salt$hash",
		"$argon2id$v=19$m=19456,t=2,p=1$salt$hash$extra",
		"$argon2id$v=19$m=19456,t=2$salt$hash",     // missing p
		"$argon2id$v=19$m=19456,p=1$salt$hash",     // missing t
		"$argon2id$v=19$t=2,p=1$salt$hash",         // missing m
		"$argon2id$v=19$p=1,m=19456,t=2$salt$hash", // wrong order
		"$argon2id$v=19$m=19456,t=2,p=2$salt$hash", // wrong p
		"$argon2id$v=19$m=19456,t=3,p=1$salt$hash", // wrong t
		"$argon2id$v=19$m=65536,t=2,p=1$salt$hash", // wrong m (extreme)
		"$argon2id$v=19$m=1,t=1,p=1$salt$hash",     // too low
	}
	for _, bad := range malformed {
		ok, err := VerifyPassword(bad, testPassword)
		if err == nil {
			t.Errorf("VerifyPassword(%q) expected error, got ok=%v", bad[:min(40, len(bad))], ok)
		}
		if ok {
			t.Errorf("VerifyPassword(%q) returned true", bad[:min(40, len(bad))])
		}
	}
}

func TestVerifyPasswordRejectsExtremeParamsQuickly(t *testing.T) {
	// These should fail fast without doing expensive Argon2 computation
	extreme := []string{
		"$argon2id$v=19$m=4294967295,t=2,p=1$salt$hash",     // max uint32 memory
		"$argon2id$v=19$m=19456,t=4294967295,p=1$salt$hash", // max uint32 iterations
		"$argon2id$v=19$m=19456,t=2,p=255$salt$hash",        // max uint8 parallelism
	}
	for _, bad := range extreme {
		ok, err := VerifyPassword(bad, testPassword)
		if err == nil {
			t.Errorf("VerifyPassword(%q) expected error, got ok=%v", bad[:min(50, len(bad))], ok)
		}
		if ok {
			t.Errorf("VerifyPassword(%q) returned true", bad[:min(50, len(bad))])
		}
	}
}

func TestRandomHex(t *testing.T) {
	a, err := RandomHex(32)
	if err != nil {
		t.Fatal(err)
	}
	b, err := RandomHex(32)
	if err != nil {
		t.Fatal(err)
	}
	if len(a) != 64 {
		t.Errorf("len = %d, want 64", len(a))
	}
	if a == b {
		t.Fatal("expected unique random values")
	}
	for _, s := range []string{a, b} {
		for _, r := range s {
			if !strings.ContainsRune("0123456789abcdef", r) {
				t.Errorf("non-hex character %q in %q", r, s)
			}
		}
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
