package auth

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const (
	testSecret   = "test-secret-0123456789abcdef0123456789abcdef" // 40 bytes
	testIssuer   = "podlab"
	testAudience = "podlab-api"
	testUserID   = "user-123"
)

func generateTestToken(t *testing.T, claims func(*jwt.RegisteredClaims), signOpts ...func(*jwt.Token)) string {
	t.Helper()
	rc := &jwt.RegisteredClaims{
		Subject:   testUserID,
		ID:        "jti-test",
		Issuer:    testIssuer,
		Audience:  jwt.ClaimStrings{testAudience},
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(15 * time.Minute)),
		IssuedAt:  jwt.NewNumericDate(time.Now()),
	}
	if claims != nil {
		claims(rc)
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, rc)
	for _, opt := range signOpts {
		opt(token)
	}
	signed, err := token.SignedString([]byte(testSecret))
	if err != nil {
		t.Fatalf("SignedString: %v", err)
	}
	return signed
}

func withNoneMethod(token *jwt.Token) {
	token.Method = jwt.SigningMethodNone
}

func withHS384Method(token *jwt.Token) {
	token.Method = jwt.SigningMethodHS384
}

// generateUnsignedNoneToken creates a token with "none" algorithm (no signature).
func generateUnsignedNoneToken(t *testing.T) string {
	t.Helper()
	rc := &jwt.RegisteredClaims{
		Subject:   testUserID,
		ID:        "jti-test",
		Issuer:    testIssuer,
		Audience:  jwt.ClaimStrings{testAudience},
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(15 * time.Minute)),
		IssuedAt:  jwt.NewNumericDate(time.Now()),
	}
	token := jwt.NewWithClaims(jwt.SigningMethodNone, rc)
	signed, err := token.SignedString(jwt.UnsafeAllowNoneSignatureType)
	if err != nil {
		t.Fatalf("SignedString: %v", err)
	}
	return signed
}

// generateHS384Token creates a token signed with HS384.
func generateHS384Token(t *testing.T) string {
	t.Helper()
	rc := &jwt.RegisteredClaims{
		Subject:   testUserID,
		ID:        "jti-test",
		Issuer:    testIssuer,
		Audience:  jwt.ClaimStrings{testAudience},
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(15 * time.Minute)),
		IssuedAt:  jwt.NewNumericDate(time.Now()),
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS384, rc)
	signed, err := token.SignedString([]byte(testSecret))
	if err != nil {
		t.Fatalf("SignedString: %v", err)
	}
	return signed
}

func TestGenerateAndValidateAccessToken(t *testing.T) {
	signed := generateTestToken(t, nil)

	claims, err := ValidateAccessToken(signed, testIssuer, testAudience, []byte(testSecret))
	if err != nil {
		t.Fatalf("ValidateAccessToken: %v", err)
	}
	if claims.Subject != testUserID {
		t.Errorf("subject = %q, want %q", claims.Subject, testUserID)
	}
	if claims.ID == "" {
		t.Error("expected non-empty JTI")
	}
	if claims.Issuer != testIssuer {
		t.Errorf("issuer = %q, want %q", claims.Issuer, testIssuer)
	}
	found := false
	for _, aud := range claims.Audience {
		if aud == testAudience {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("audience = %v, want %q", claims.Audience, testAudience)
	}
	if claims.ExpiresAt == nil {
		t.Error("expected expiry to be set")
	}
}

func TestValidateRejectsExpiredToken(t *testing.T) {
	signed := generateTestToken(t, func(rc *jwt.RegisteredClaims) {
		rc.ExpiresAt = jwt.NewNumericDate(time.Now().Add(-time.Minute))
	})

	if _, err := ValidateAccessToken(signed, testIssuer, testAudience, []byte(testSecret)); err == nil {
		t.Fatal("expected validation error for expired token")
	}
}

func TestValidateRejectsMissingExpiry(t *testing.T) {
	signed := generateTestToken(t, func(rc *jwt.RegisteredClaims) {
		rc.ExpiresAt = nil
	})

	if _, err := ValidateAccessToken(signed, testIssuer, testAudience, []byte(testSecret)); err == nil {
		t.Fatal("expected validation error for token without expiry")
	}
}

func TestValidateRejectsWrongSecret(t *testing.T) {
	signed := generateTestToken(t, nil)

	if _, err := ValidateAccessToken(signed, testIssuer, testAudience, []byte("wrong-secret-0123456789abcdef0123")); err == nil {
		t.Fatal("expected validation error for wrong secret")
	}
}

func TestValidateRejectsWrongIssuer(t *testing.T) {
	signed := generateTestToken(t, func(rc *jwt.RegisteredClaims) { rc.Issuer = "other-issuer" })

	if _, err := ValidateAccessToken(signed, testIssuer, testAudience, []byte(testSecret)); err == nil {
		t.Fatal("expected validation error for wrong issuer")
	}
}

func TestValidateRejectsWrongAudience(t *testing.T) {
	signed := generateTestToken(t, func(rc *jwt.RegisteredClaims) { rc.Audience = jwt.ClaimStrings{"other-audience"} })

	if _, err := ValidateAccessToken(signed, testIssuer, testAudience, []byte(testSecret)); err == nil {
		t.Fatal("expected validation error for wrong audience")
	}
}

func TestValidateRejectsNonHS256Method(t *testing.T) {
	signed := generateUnsignedNoneToken(t)

	_, err := ValidateAccessToken(signed, testIssuer, testAudience, []byte(testSecret))
	if err == nil {
		t.Fatal("expected validation error for non-HS256 method")
	}
	if !errors.Is(err, errInvalidToken) && !strings.Contains(err.Error(), "unexpected signing method") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestValidateRejectsHS384Method(t *testing.T) {
	signed := generateHS384Token(t)

	_, err := ValidateAccessToken(signed, testIssuer, testAudience, []byte(testSecret))
	if err == nil {
		t.Fatal("expected validation error for HS384 method")
	}
	if !errors.Is(err, errInvalidToken) && !strings.Contains(err.Error(), "unexpected signing method") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestValidateRejectsMissingSubject(t *testing.T) {
	signed := generateTestToken(t, func(rc *jwt.RegisteredClaims) { rc.Subject = "" })

	if _, err := ValidateAccessToken(signed, testIssuer, testAudience, []byte(testSecret)); err == nil {
		t.Fatal("expected validation error for missing subject")
	}
}

func TestValidateRejectsMissingJTI(t *testing.T) {
	signed := generateTestToken(t, func(rc *jwt.RegisteredClaims) { rc.ID = "" })

	if _, err := ValidateAccessToken(signed, testIssuer, testAudience, []byte(testSecret)); err == nil {
		t.Fatal("expected validation error for missing JTI")
	}
}

func TestGenerateAccessTokenUniqueJTI(t *testing.T) {
	a, err := GenerateAccessToken(testUserID, testIssuer, testAudience, []byte(testSecret), 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	b, err := GenerateAccessToken(testUserID, testIssuer, testAudience, []byte(testSecret), 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if a == b {
		t.Fatal("expected unique tokens due to JTI")
	}
}
