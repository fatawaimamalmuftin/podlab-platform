package repository

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// RefreshToken is a stored refresh token, represented only by its SHA-256
// hash. The plain token never touches the database.
type RefreshToken struct {
	ID         string
	UserID     string
	TokenHash  string
	Family     string
	Revoked    bool
	ReplacedBy string
	ExpiresAt  time.Time
}

// RefreshTokenRepository persists and rotates refresh tokens.
type RefreshTokenRepository struct {
	db executor
}

func NewRefreshTokenRepository(db executor) *RefreshTokenRepository {
	return &RefreshTokenRepository{db: db}
}

func (r *RefreshTokenRepository) Create(ctx context.Context, ex executor, userID, tokenHash, family string, expiresAt time.Time) error {
	const q = `
INSERT INTO refresh_tokens (user_id, token_hash, family, expires_at)
VALUES ($1, $2, $3, $4)`

	_, err := ex.Exec(ctx, q, userID, tokenHash, family, expiresAt)
	return err
}

// FindByHashForUpdate locks the refresh token row for the rotation transaction.
func (r *RefreshTokenRepository) FindByHashForUpdate(ctx context.Context, ex executor, tokenHash string) (*RefreshToken, error) {
	const q = `
SELECT id, user_id, token_hash, family, revoked, COALESCE(replaced_by, ''), expires_at
FROM refresh_tokens
WHERE token_hash = $1
FOR UPDATE`

	return r.scanRefreshToken(ctx, ex, q, tokenHash)
}

func (r *RefreshTokenRepository) MarkRevoked(ctx context.Context, ex executor, tokenHash, replacedBy string) error {
	const q = `
UPDATE refresh_tokens
SET revoked = TRUE, replaced_by = $2
WHERE token_hash = $1`

	_, err := ex.Exec(ctx, q, tokenHash, replacedBy)
	return err
}

// RevokeActiveInFamily revokes every non-expired, non-revoked token in the
// family. Used when a revoked token is presented for reuse (token theft /
// double rotation).
func (r *RefreshTokenRepository) RevokeActiveInFamily(ctx context.Context, ex executor, family string) error {
	const q = `
UPDATE refresh_tokens
SET revoked = TRUE
WHERE family = $1
  AND revoked = FALSE
  AND expires_at > NOW()`

	_, err := ex.Exec(ctx, q, family)
	return err
}

func (r *RefreshTokenRepository) scanRefreshToken(ctx context.Context, ex executor, q string, arg any) (*RefreshToken, error) {
	var rt RefreshToken
	err := ex.QueryRow(ctx, q, arg).Scan(
		&rt.ID, &rt.UserID, &rt.TokenHash, &rt.Family, &rt.Revoked, &rt.ReplacedBy, &rt.ExpiresAt,
	)
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &rt, nil
}
