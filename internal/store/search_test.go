package store

import (
	"slices"
	"strings"
	"testing"
)

func TestOnlyWordsThatNarrowASearchAreKept(t *testing.T) {
	for query, want := range map[string]string{
		"a":                                  "a",
		"a a a":                              "a",
		"kid a":                              "kid a",
		"radio radiohead head":               "radiohead",
		"ok computer":                        "computer ok",
		"1a 2b 3c 4d 5e 6f 7g 8h 9i 10j 11k": "10j 11k 1a 2b 3c 4d 5e 6f 7g 8h",
	} {
		if got := narrowing(strings.Fields(query)); !slices.Equal(got, strings.Fields(want)) {
			t.Errorf("%q became %q", query, got)
		}
	}
}
