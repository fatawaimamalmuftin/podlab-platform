package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
)

type Pool struct {
	*pgxpool.Pool
}

func Open(databaseURL string, maxOpenConns int) (*Pool, error) {
	if maxOpenConns < 1 {
		return nil, fmt.Errorf("max open connections must be positive")
	}

	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		// The parser error may contain parts of the DSN. Do not pass it to
		// startup logs, where it could expose database credentials.
		return nil, errors.New("invalid PostgreSQL connection configuration")
	}
	cfg.MaxConns = int32(maxOpenConns)

	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		return nil, errors.New("could not initialize PostgreSQL connection pool")
	}

	return &Pool{Pool: pool}, nil
}

func (p *Pool) Ping(ctx context.Context) error {
	return p.Pool.Ping(ctx)
}
