package store

import (
	"context"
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
	return patterns, nil
}
