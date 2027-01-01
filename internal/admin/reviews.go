package admin

import (
	"context"

	pb "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	"github.com/google/uuid"

	"github.com/SSinghNet/music-central/internal/api"
	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/store"
)

func (s *Service) ListReviews(ctx context.Context, req *pb.ListReviewsRequest) (*pb.ListReviewsResponse, error) {
	page, err := api.ParsePage(req)
	if err != nil {
		return nil, err
	}
	search, err := api.Text("q", req.GetQ(), 0, longestQuery)
	if err != nil {
		return nil, err
	}
	patterns, err := store.SearchPatterns(ctx, s.queries, search)
	if err != nil {
		return nil, err
	}
	found, err := api.List(page, func(limit, offset int32) ([]db.ListReviewsRow, error) {
		return s.queries.ListReviews(ctx, db.ListReviewsParams{Patterns: patterns, RowLimit: limit, RowOffset: offset})
	}, func(row db.ListReviewsRow) int32 { return row.Total })
	if err != nil {
		return nil, err
	}
	var ids []uuid.UUID
	for _, row := range found.Rows {
		ids = append(ids, row.ID)
	}
	reviews, err := s.view.ReviewExcerpts(ctx, s.queries, ids)
	if err != nil {
		return nil, err
	}
	return &pb.ListReviewsResponse{Reviews: reviews, NextPageToken: found.Next, TotalSize: found.Total}, nil
}
