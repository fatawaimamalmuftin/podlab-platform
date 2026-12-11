package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"podlab/internal/auth"
	"podlab/internal/platform/postgres"
	"podlab/internal/repository"
)

const (
	minPasswordLength = 12
	maxPasswordBytes  = 128
)

var (
	ErrInvalidCredentials = errors.New("invalid credentials")
	ErrNotFound           = errors.New("not found")

	errPasswordTooShort    = errors.New("password must be at least 12 characters")
	errPasswordTooLong     = errors.New("password must not exceed 128 bytes")
	errEmailRequired       = errors.New("email is required")
	errEmailInvalid        = errors.New("email is invalid")
	errDisplayNameRequired = errors.New("display name is required")
)

// UserDTO is the safe user representation returned to clients. It never
// contains the password hash.
type UserDTO struct {
	ID          string `json:"id"`
	Email       string `json:"email"`
	DisplayName string `json:"display_name"`
	Role        string `json:"role"`
}

// AuthService is the authentication business logic interface.
type AuthService interface {
	Register(ctx context.Context, email, displayName, password string) (*UserDTO, error)
	Login(ctx context.Context, email, password string) (*UserDTO, string, string, error)
	Refresh(ctx context.Context, refreshToken string) (string, string, error)
	Logout(ctx context.Context, refreshToken string) error
	Me(ctx context.Context, userID string) (*UserDTO, error)
}

type authService struct {
	users         *repository.UserRepository
	wallets       *repository.WalletRepository
	refreshTokens *repository.RefreshTokenRepository
	db            *postgres.Pool
	issuer        string
	audience      string
	secret        []byte
	accessTTL     time.Duration
	refreshTTL    time.Duration
}

func NewAuthService(db *postgres.Pool, secret, issuer, audience string, accessTTL, refreshTTL time.Duration) AuthService {
	return &authService{
		users:         repository.NewUserRepository(db),
		wallets:       repository.NewWalletRepository(db),
		refreshTokens: repository.NewRefreshTokenRepository(db),
		db:            db,
		secret:        []byte(secret),
		issuer:        issuer,
		audience:      audience,
		accessTTL:     accessTTL,
		refreshTTL:    refreshTTL,
	}
}

func (s *authService) Register(ctx context.Context, email, displayName, password string) (*UserDTO, error) {
	normalizedEmail := strings.ToLower(strings.TrimSpace(email))
	if normalizedEmail == "" {
		return nil, errEmailRequired
	}
	if !strings.Contains(normalizedEmail, "@") {
		return nil, errEmailInvalid
	}

	displayName = strings.TrimSpace(displayName)
	if displayName == "" {
		return nil, errDisplayNameRequired
	}

	if utf8.RuneCountInString(password) < minPasswordLength {
		return nil, errPasswordTooShort
	}
	if len(password) > maxPasswordBytes {
		return nil, errPasswordTooLong
	}

	passwordHash, err := auth.HashPassword(password)
	if err != nil {
		return nil, err
	}

	// Create the user and their empty wallet in one transaction: if wallet
	// creation fails, account creation rolls back too.
	tx, err := s.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	user, err := s.users.Create(ctx, tx, normalizedEmail, displayName, passwordHash)
	if err != nil {
		return nil, err
	}
	if _, err := s.wallets.CreateForUser(ctx, tx, user.ID); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		// A concurrent duplicate registration can surface here as a unique
		// violation; keep the duplicate-email error contract stable.
		if errors.Is(err, pgx.ErrTxClosed) {
			return nil, err
		}
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, repository.ErrDuplicateEmail
		}
		return nil, err
	}
	return toUserDTO(user), nil
}

func (s *authService) Login(ctx context.Context, email, password string) (*UserDTO, string, string, error) {
	normalizedEmail := strings.ToLower(strings.TrimSpace(email))

	user, err := s.users.FindByEmail(ctx, normalizedEmail)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			// Even out timing when the email is unknown: verify against a dummy
			// hash so the failure path looks similar to a wrong password.
			// Salt (16 bytes, raw base64): UG9kTGFiRHVtbXlTYWx0MQ
			// Hash (32 bytes, raw base64): AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA
			_, _ = auth.VerifyPassword("$argon2id$v=19$m=19456,t=2,p=1$UG9kTGFiRHVtbXlTYWx0MQ$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", password)
			return nil, "", "", ErrInvalidCredentials
		}
		return nil, "", "", err
	}

	ok, err := auth.VerifyPassword(user.PasswordHash, password)
	if err != nil || !ok {
		return nil, "", "", ErrInvalidCredentials
	}

	accessToken, err := auth.GenerateAccessToken(user.ID, s.issuer, s.audience, s.secret, s.accessTTL)
	if err != nil {
		return nil, "", "", err
	}

	refreshToken, err := auth.RandomHex(32)
	if err != nil {
		return nil, "", "", err
	}

	tokenHash := hashToken(refreshToken)
	family, err := auth.RandomHex(16)
	if err != nil {
		return nil, "", "", err
	}
	expiresAt := time.Now().UTC().Add(s.refreshTTL)

	if err := s.refreshTokens.Create(ctx, s.db, user.ID, tokenHash, family, expiresAt); err != nil {
		return nil, "", "", err
	}

	return toUserDTO(user), accessToken, refreshToken, nil
}

func (s *authService) Refresh(ctx context.Context, refreshToken string) (string, string, error) {
	tokenHash := hashToken(refreshToken)

	tx, err := s.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return "", "", err
	}
	defer tx.Rollback(ctx)

	rt, err := s.refreshTokens.FindByHashForUpdate(ctx, tx, tokenHash)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return "", "", ErrInvalidCredentials
		}
		return "", "", err
	}

	if rt.Revoked {
		// Reuse of a revoked token: revoke all still-active tokens in the
		// family, then reject.
		if revErr := s.refreshTokens.RevokeActiveInFamily(ctx, tx, rt.Family); revErr != nil {
			return "", "", revErr
		}
		if err := tx.Commit(ctx); err != nil {
			return "", "", err
		}
		return "", "", ErrInvalidCredentials
	}

	if time.Now().UTC().After(rt.ExpiresAt) {
		return "", "", ErrInvalidCredentials
	}

	newRefreshToken, err := auth.RandomHex(32)
	if err != nil {
		return "", "", err
	}
	newHash := hashToken(newRefreshToken)
	newExpires := time.Now().UTC().Add(s.refreshTTL)

	if err := s.refreshTokens.MarkRevoked(ctx, tx, rt.TokenHash, newHash); err != nil {
		return "", "", err
	}
	if err := s.refreshTokens.Create(ctx, tx, rt.UserID, newHash, rt.Family, newExpires); err != nil {
		return "", "", err
	}

	accessToken, err := auth.GenerateAccessToken(rt.UserID, s.issuer, s.audience, s.secret, s.accessTTL)
	if err != nil {
		return "", "", err
	}

	if err := tx.Commit(ctx); err != nil {
		return "", "", err
	}
	return accessToken, newRefreshToken, nil
}

func (s *authService) Logout(ctx context.Context, refreshToken string) error {
	if refreshToken == "" {
		return nil
	}
	tokenHash := hashToken(refreshToken)
	if err := s.refreshTokens.MarkRevoked(ctx, s.db, tokenHash, ""); err != nil && !errors.Is(err, repository.ErrNotFound) {
		return err
	}
	return nil
}

func (s *authService) Me(ctx context.Context, userID string) (*UserDTO, error) {
	user, err := s.users.FindByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	return toUserDTO(user), nil
}

func toUserDTO(user *repository.User) *UserDTO {
	return &UserDTO{
		ID:          user.ID,
		Email:       user.Email,
		DisplayName: user.DisplayName,
		Role:        user.Role,
	}
}

// hashToken returns the SHA-256 digest of a token as lowercase hex.
func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
