package auth

import (
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// AccessClaims are the claims carried by the short-lived access JWT.
type AccessClaims struct {
	jwt.RegisteredClaims
}

// errInvalidToken is returned for any token that fails strict validation.
var errInvalidToken = errors.New("invalid token")

// GenerateAccessToken signs a short-lived HS256 access JWT with subject
// (user ID), issuer, audience, expiry, issued-at, and a unique JTI.
func GenerateAccessToken(userID, issuer, audience string, secret []byte, ttl time.Duration) (string, error) {
	jti, err := RandomHex(16)
	if err != nil {
		return "", err
	}

	now := time.Now().UTC()
	claims := AccessClaims{
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   userID,
			ID:        jti,
			Issuer:    issuer,
			Audience:  jwt.ClaimStrings{audience},
			ExpiresAt: jwt.NewNumericDate(now.Add(ttl)),
			IssuedAt:  jwt.NewNumericDate(now),
		},
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString(secret)
}

// ValidateAccessToken strictly validates an access JWT: HS256 only, required
// expiry, expected issuer and audience, non-empty subject and JTI.
func ValidateAccessToken(tokenString, issuer, audience string, secret []byte) (*AccessClaims, error) {
	parser := jwt.NewParser(
		jwt.WithExpirationRequired(),
		jwt.WithIssuer(issuer),
		jwt.WithAudience(audience),
	)

	claims := &AccessClaims{}
	token, err := parser.ParseWithClaims(tokenString, claims, func(token *jwt.Token) (interface{}, error) {
		if token.Method.Alg() != jwt.SigningMethodHS256.Alg() {
			return nil, fmt.Errorf("unexpected signing method: %s", token.Method.Alg())
		}
		return secret, nil
	})
	if err != nil {
		return nil, err
	}

	if !token.Valid {
		return nil, errInvalidToken
	}
	if claims.Subject == "" || claims.ID == "" {
		return nil, errInvalidToken
	}
	return claims, nil
}
