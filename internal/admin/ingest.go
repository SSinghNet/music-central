package admin

import (
	"context"
	"log"
	"time"

	pb "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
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
