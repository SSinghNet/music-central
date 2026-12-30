package admin

import (
	"context"
	"log"
	"time"

	pb "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/SSinghNet/music-central/internal/database/db"
)

const lagTimeout = 5 * time.Second

var backgroundQueues = []struct {
	name string
	kind pb.BackgroundQueueKind
}{
	{"artist_details", pb.BackgroundQueueKind_BACKGROUND_QUEUE_KIND_ARTIST_DETAILS},
	{"release_labels", pb.BackgroundQueueKind_BACKGROUND_QUEUE_KIND_RELEASE_LABELS},
	{"label_details", pb.BackgroundQueueKind_BACKGROUND_QUEUE_KIND_LABEL_DETAILS},
	{"covers", pb.BackgroundQueueKind_BACKGROUND_QUEUE_KIND_COVERS},
	{"small_covers", pb.BackgroundQueueKind_BACKGROUND_QUEUE_KIND_SMALL_COVERS},
	{"artist_photos", pb.BackgroundQueueKind_BACKGROUND_QUEUE_KIND_ARTIST_PHOTOS},
}

type LagReader interface {
	Lag(ctx context.Context) ([]*pb.TopicLag, error)
}

func (s *Service) GetIngestStatus(ctx context.Context, _ *pb.GetIngestStatusRequest) (*pb.GetIngestStatusResponse, error) {
	pending, err := s.queries.AdminPendingCounts(ctx)
	if err != nil {
		return nil, err
	}
	resp := &pb.GetIngestStatusResponse{RetryingCount: pending.Retrying, EscalatedCount: pending.Escalated}
	sources, err := s.queries.NewMusicSourceCounts(ctx)
	if err != nil {
		return nil, err
	}
	for _, row := range sources {
		resp.Sources = append(resp.Sources, &pb.SourceCount{Source: row.Source, Releases: row.Releases})
	}
	queues, err := s.queries.BackgroundQueues(ctx)
	if err != nil {
		return nil, err
	}
	counted := map[string]db.BackgroundQueuesRow{}
	for _, row := range queues {
		counted[row.Queue] = row
	}
	for _, queue := range backgroundQueues {
		row := counted[queue.name]
		status := &pb.BackgroundQueue{Kind: queue.kind, Done: row.Done, Waiting: row.Waiting, Retrying: row.Retrying}
		if row.Retrying > 0 {
			status.NextRetryAt = timestamppb.New(row.NextRetryAt)
		}
		resp.Queues = append(resp.Queues, status)
	}
	if s.lag == nil {
		resp.LagUnavailable = true
		return resp, nil
	}
	ctx, cancel := context.WithTimeout(ctx, lagTimeout)
	defer cancel()
	lag, err := s.lag.Lag(ctx)
	if err != nil {
		log.Printf("kafka lag: %v", err)
		resp.LagUnavailable = true
		return resp, nil
	}
	resp.Lag = lag
	return resp, nil
}
