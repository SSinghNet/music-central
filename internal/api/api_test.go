package api

import (
	"testing"

	pb "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
)

func TestOnlyWebAddressesAreKept(t *testing.T) {
	for _, address := range []string{"https://example.com", "http://example.com/a?b=c#d", "HTTPS://example.com"} {
		if got := WebURLOrNone(address); got != address {
			t.Errorf("%q became %q", address, got)
		}
	}
	for _, address := range []string{
		"", "javascript:alert(1)", "JavaScript://example.com/%0aalert(1)", "java\nscript:alert(1)", "data:text/html,x",
		"//example.com", "/path", "example.com", "https:", "https:///path", "ftp://example.com",
	} {
		if got := WebURLOrNone(address); got != "" {
			t.Errorf("%q was kept as %q", address, got)
		}
	}
}

func TestTheLastReachablePageHasNoNextPage(t *testing.T) {
	full := func(limit, _ int32) ([]int32, error) { return make([]int32, limit), nil }
	for offset, more := range map[int32]bool{0: true, maxOffset - 25: true, maxOffset - 24: false, maxOffset: false} {
		found, err := List(Page{Limit: 25, Offset: offset}, full, func(int32) int32 { return 2 * maxOffset })
		if err != nil || len(found.Rows) != 25 || (found.Next != "") != more {
			t.Errorf("offset %d: %d rows, next = %q, %v", offset, len(found.Rows), found.Next, err)
		}
		if _, err := ParsePage(&pb.ListArtistsRequest{PageToken: found.Next}); err != nil {
			t.Errorf("offset %d: the next page is refused: %v", offset, err)
		}
	}
}
