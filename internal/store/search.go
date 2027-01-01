package store

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/SSinghNet/music-central/internal/database/db"
)

const (
	ignoredAroundWords = `"'.,:;!?/|…•·・、。&`
	mostSearchWords    = 10
)

func SearchPatterns(ctx context.Context, q *db.Queries, query string) ([]string, error) {
	typed := strings.Fields(query)
	if len(typed) == 0 {
		return []string{}, nil
	}
	patterns, err := q.SearchWords(ctx, withoutPunctuation(typed))
	if err != nil {
		return nil, err
	}
	patterns = slices.DeleteFunc(patterns, func(word string) bool { return word == "" })
	if len(patterns) == 0 {
		patterns = typed
	}
	patterns = narrowing(patterns)
	for i, word := range patterns {
		patterns[i] = "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(word) + "%"
	}
	return patterns, nil
}

func narrowing(words []string) []string {
	slices.SortStableFunc(words, func(a, b string) int { return cmp.Compare(len(b), len(a)) })
	var kept []string
	for _, word := range words {
		if len(kept) < mostSearchWords && !slices.ContainsFunc(kept, func(longer string) bool { return strings.Contains(longer, word) }) {
			kept = append(kept, word)
		}
	}
	return kept
}

func withoutPunctuation(typed []string) []string {
	var words []string
	hasLongWord := false
	for _, word := range typed {
		if word = strings.TrimFunc(word, isIgnoredAroundWords); word != "" {
			words = append(words, word)
			hasLongWord = hasLongWord || utf8.RuneCountInString(word) > 1
		}
	}
	if !hasLongWord {
		return typed
	}
	return words
}

func isIgnoredAroundWords(r rune) bool {
	return unicode.In(r, unicode.Pd, unicode.Ps, unicode.Pe, unicode.Pi, unicode.Pf) || strings.ContainsRune(ignoredAroundWords, r)
}
