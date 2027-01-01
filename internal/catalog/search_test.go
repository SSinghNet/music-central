package catalog

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	pb "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/SSinghNet/music-central/internal/store"
)

func TestASearchGivesUpWhenOthersTakeTooLong(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		service := NewService(nil, store.View{})
		for range searchesAtOnce {
			if _, err := service.searching.Take(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
		started := time.Now()
		if _, err := service.Search(t.Context(), &pb.SearchRequest{Q: "a"}); status.Code(err) != codes.Unavailable || time.Since(started) != longestSearchWait {
			t.Errorf("after %s: %v", time.Since(started), err)
		}
		ctx, leave := context.WithCancel(t.Context())
		leave()
		if _, err := service.Search(ctx, &pb.SearchRequest{Q: "a"}); err != context.Canceled {
			t.Errorf("a client that left: %v", err)
		}
	})
}
