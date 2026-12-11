package repository

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// ErrDuplicateEmail is returned when a registration uses an existing email.
var ErrDuplicateEmail = errors.New("email already registered")

// ErrNotFound is returned when a row does not exist.
var ErrNotFound = errors.New("not found")

// User is the safe user record. PasswordHash is only populated by lookup
// queries used during authentication and never returned to clients.
type User struct {
	ID           string
	Email        string
	PasswordHash string
	DisplayName  string
	Role         string
}

// UserRepository persists and looks up users.
type UserRepository struct {
	db executor
}

func NewUserRepository(db executor) *UserRepository {
	return &UserRepository{db: db}
}

func (r *UserRepository) Create(ctx context.Context, ex executor, email, displayName, passwordHash string) (*User, error) {
	const q = `
INSERT INTO users (email, display_name, password_hash, role)
VALUES ($1, $2, $3, 'user')
RETURNING id, email, display_name, role`

	var u User
	err := ex.QueryRow(ctx, q, email, displayName, passwordHash).Scan(
		&u.ID, &u.Email, &u.DisplayName, &u.Role,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, ErrDuplicateEmail
		}
		return nil, err
	}
	return &u, nil
}

func (r *UserRepository) FindByEmail(ctx context.Context, email string) (*User, error) {
	const q = `
SELECT id, email, password_hash, display_name, role
FROM users
WHERE email = $1`

	return r.scanUser(ctx, q, email)
}

func (r *UserRepository) FindByID(ctx context.Context, id string) (*User, error) {
	const q = `
SELECT id, email, password_hash, display_name, role
FROM users
WHERE id = $1`

	return r.scanUser(ctx, q, id)
}

func (r *UserRepository) scanUser(ctx context.Context, q string, arg any) (*User, error) {
	var u User
	err := r.db.QueryRow(ctx, q, arg).Scan(
		&u.ID, &u.Email, &u.PasswordHash, &u.DisplayName, &u.Role,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &u, nil
}
