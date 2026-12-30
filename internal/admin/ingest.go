package admin

import (
	"context"
	"log"
	"time"

	pb "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/queue"
)

const lagTimeout = 5 * time.Second

var backgroundQueues = []struct {
	name queue.Name
	kind pb.BackgroundQueueKind
}{
	{queue.ArtistDetails, pb.BackgroundQueueKind_BACKGROUND_QUEUE_KIND_ARTIST_DETAILS},
	{queue.ReleaseLabels, pb.BackgroundQueueKind_BACKGROUND_QUEUE_KIND_RELEASE_LABELS},
	{queue.LabelDetails, pb.BackgroundQueueKind_BACKGROUND_QUEUE_KIND_LABEL_DETAILS},
	{queue.Covers, pb.BackgroundQueueKind_BACKGROUND_QUEUE_KIND_COVERS},
	{queue.SmallCovers, pb.BackgroundQueueKind_BACKGROUND_QUEUE_KIND_SMALL_COVERS},
	{queue.ArtistPhotos, pb.BackgroundQueueKind_BACKGROUND_QUEUE_KIND_ARTIST_PHOTOS},
	{queue.ReleaseDetails, pb.BackgroundQueueKind_BACKGROUND_QUEUE_KIND_RELEASE_DETAILS},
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
	if resp.Queues, err = s.backgroundQueues(ctx); err != nil {
		return nil, err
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

func (s *Service) backgroundQueues(ctx context.Context) ([]*pb.BackgroundQueue, error) {
	rows, err := s.queries.BackgroundQueues(ctx)
	if err != nil {
		return nil, err
	}
	failures, err := s.queries.CountQueueFailures(ctx)
	if err != nil {
		return nil, err
	}
	counted, failed := map[string]db.BackgroundQueuesRow{}, map[string]int32{}
	for _, row := range rows {
		counted[row.Queue] = row
	}
	for _, row := range failures {
		failed[row.Queue] = row.Failed
	}
	var queues []*pb.BackgroundQueue
	for _, known := range backgroundQueues {
		name := string(known.name)
		row := counted[name]
		status := &pb.BackgroundQueue{Kind: known.kind, Done: row.Done, Waiting: row.Waiting, Retrying: row.Retrying, Failed: failed[name]}
		if row.Retrying > 0 {
			status.NextRetryAt = timestamppb.New(row.NextRetryAt)
		}
		queues = append(queues, status)
	}
	return queues, nil
}
