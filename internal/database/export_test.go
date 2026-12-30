package database

import (
	"maps"
	"slices"

	"github.com/jackc/pgx/v5/pgxpool"
)

func (p *Pool) Lookups() *pgxpool.Pool { return p.lookups }

func LookupNames() []string { return slices.Sorted(maps.Keys(lookups)) }
