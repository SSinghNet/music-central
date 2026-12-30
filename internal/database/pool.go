package database

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const fewestConnections = 16

type Pool struct {
	*pgxpool.Pool
	lookups *pgxpool.Pool
}

func Open(ctx context.Context, url string) (*Pool, error) {
	config, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, err
	}
	if !strings.Contains(url, "pool_max_conns") {
		config.MaxConns = max(config.MaxConns, fewestConnections)
	}
	forLookups := config.Copy()
	forLookups.MaxConns = max(1, config.MaxConns/2)
	config.MaxConns = max(1, config.MaxConns-forLookups.MaxConns)
	setUnlessChosen(config, "plan_cache_mode", "force_custom_plan")
	setUnlessChosen(forLookups, "plan_cache_mode", "force_generic_plan")
	main, err := connect(ctx, config)
	if err != nil {
		return nil, err
	}
	lookups, err := connect(ctx, forLookups)
	if err != nil {
		main.Close()
		return nil, err
	}
	return &Pool{Pool: main, lookups: lookups}, nil
}

func setUnlessChosen(config *pgxpool.Config, setting, value string) {
	if _, chosen := config.ConnConfig.RuntimeParams[setting]; !chosen {
		config.ConnConfig.RuntimeParams[setting] = value
	}
}

func connect(ctx context.Context, config *pgxpool.Config) (*pgxpool.Pool, error) {
	setUnlessChosen(config, "jit", "off")
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("connect to database: %w", err)
	}
	return pool, nil
}

func (p *Pool) Query(ctx context.Context, query string, args ...any) (pgx.Rows, error) {
	return p.poolFor(query).Query(ctx, query, args...)
}

func (p *Pool) QueryRow(ctx context.Context, query string, args ...any) pgx.Row {
	return p.poolFor(query).QueryRow(ctx, query, args...)
}

func (p *Pool) Ping(ctx context.Context) error {
	if err := p.Pool.Ping(ctx); err != nil {
		return err
	}
	return p.lookups.Ping(ctx)
}

func (p *Pool) Close() {
	p.lookups.Close()
	p.Pool.Close()
}

func (p *Pool) poolFor(query string) *pgxpool.Pool {
	if lookups[queryName(query)] {
		return p.lookups
	}
	return p.Pool
}
