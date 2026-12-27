package databasetest

import (
	"context"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SSinghNet/music-central/internal/database"
)

const urlVariable = "TEST_DATABASE_URL"

func URL(t testing.TB) string {
	t.Helper()
	address := os.Getenv(urlVariable)
	if address == "" {
		if os.Getenv("CI") != "" {
			t.Fatalf("%s is not set", urlVariable)
		}
		t.Skipf("%s is not set", urlVariable)
	}
	return address
}

func Create(ctx context.Context, server, template string) (address string, drop func() error, err error) {
	name := "test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	statement := "CREATE DATABASE " + name
	if template != "" {
		parsed, err := url.Parse(template)
		if err != nil {
			return "", nil, err
		}
		statement += " TEMPLATE " + strings.TrimPrefix(parsed.Path, "/")
	}
	if err := execute(ctx, server, statement); err != nil {
		return "", nil, err
	}
	parsed, err := url.Parse(server)
	if err != nil {
		return "", nil, err
	}
	parsed.Path = "/" + name
	return parsed.String(), func() error {
		return execute(context.WithoutCancel(ctx), server, "DROP DATABASE "+name+" WITH (FORCE)")
	}, nil
}

func Open(t testing.TB, template string) *pgxpool.Pool {
	t.Helper()
	address, drop, err := Create(t.Context(), URL(t), template)
	if err != nil {
		t.Fatal(err)
	}
	pool, err := database.Open(t.Context(), address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		pool.Close()
		if err := drop(); err != nil {
			t.Error(err)
		}
	})
	return pool
}

func execute(ctx context.Context, address, statement string) error {
	conn, err := pgx.Connect(ctx, address)
	if err != nil {
		return err
	}
	defer conn.Close(ctx)
	_, err = conn.Exec(ctx, statement)
	return err
}
