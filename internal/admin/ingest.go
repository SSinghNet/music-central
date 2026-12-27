package admin

import (
	"context"
	"log"
	"time"

	pb "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const lagTimeout = 5 * time.Second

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
	if s.lag == nil {
		return resp, nil
	}
	ctx, cancel := context.WithTimeout(ctx, lagTimeout)
	defer cancel()
	if resp.Lag, err = s.lag.Lag(ctx); err != nil {
		log.Printf("kafka lag: %v", err)
		return nil, status.Error(codes.Unavailable, "Kafka lag is not available, try again later")
	}
	return resp, nil
}
