package database

import (
	"context"
	"embed"
	"errors"
	"io/fs"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"

	"github.com/SSinghNet/music-central/internal/database/db"
)

const (
	mostAttempts     = 3
	deadlockDetected = "40P01"
)

//go:embed migrations/*.sql
var migrations embed.FS

func InTransaction(ctx context.Context, pool *Pool, work func(*db.Queries) error) error {
	for attempt := 1; ; attempt++ {
		err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error { return work(db.New(tx)) })
		var failure *pgconn.PgError
		if attempt == mostAttempts || !errors.As(err, &failure) || failure.Code != deadlockDetected {
			return err
		}
	}
}

func InSnapshot(ctx context.Context, pool *Pool, work func(*db.Queries) error) error {
	options := pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}
	return pgx.BeginTxFunc(ctx, pool, options, func(tx pgx.Tx) error { return work(db.New(tx)) })
}

func Migrate(ctx context.Context, pool *Pool) error {
	provider, err := Migrations(pool)
	if err != nil {
		return err
	}
	defer provider.Close()
	_, err = provider.Up(ctx)
	return err
}

func Migrations(pool *Pool) (*goose.Provider, error) {
	files, err := fs.Sub(migrations, "migrations")
	if err != nil {
		return nil, err
	}
	locker, err := lock.NewPostgresSessionLocker()
	if err != nil {
		return nil, err
	}
	return goose.NewProvider(goose.DialectPostgres, stdlib.OpenDBFromPool(pool.Pool), files, goose.WithSessionLocker(locker))
}
