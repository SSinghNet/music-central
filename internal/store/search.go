package store

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/SSinghNet/music-central/internal/database/db"
)

func SearchPatterns(ctx context.Context, q *db.Queries, query string) ([]string, error) {
	words := strings.Fields(query)
	if len(words) == 0 {
		return []string{}, nil
	}
	patterns, err := q.SearchWords(ctx, words)
	if err != nil {
		return nil, err
	}
	for i, word := range patterns {
		patterns[i] = "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(word) + "%"
	}
	slices.SortStableFunc(patterns, func(a, b string) int { return cmp.Compare(len(b), len(a)) })
	return patterns, nil
}
