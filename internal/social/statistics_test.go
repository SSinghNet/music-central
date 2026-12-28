package social

import (
	"context"
	"errors"
	"testing"
	"time"

	pb "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	"github.com/google/uuid"

	"github.com/SSinghNet/music-central/internal/store"
)

func TestStatisticsLeaveConnectionsForOtherCalls(t *testing.T) {
	service := NewService(nil, store.View{})
	for range concurrentStatistics {
		if _, err := service.counting.Take(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	if _, err := service.GetUserStatistics(ctx, &pb.GetUserStatisticsRequest{UserId: uuid.NewString()}); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v", err)
	}
}
