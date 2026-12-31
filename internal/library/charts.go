package library

import (
	"context"

	pb "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	"github.com/google/uuid"

	"github.com/SSinghNet/music-central/internal/api"
	"github.com/SSinghNet/music-central/internal/database/db"
)

func (s *Service) ListCharts(ctx context.Context, req *pb.ListChartsRequest) (*pb.ListChartsResponse, error) {
	year, tracks, err := chartChoices(req)
	if err != nil {
		return nil, err
	}
	page, err := api.ParsePage(req)
	if err != nil {
		return nil, err
	}
	found, err := api.List(page, func(limit, offset int32) ([]db.ChartRow, error) {
		return s.queries.Chart(ctx, db.ChartParams{Year: year, Tracks: tracks, RowLimit: limit, RowOffset: offset})
	}, func(row db.ChartRow) int32 { return row.Total })
	if err != nil {
		return nil, err
	}
	var releaseIDs []uuid.UUID
	for _, row := range found.Rows {
		releaseIDs = append(releaseIDs, row.ID)
	}
	releases, err := s.view.SummariesByID(ctx, s.queries, releaseIDs)
	if err != nil {
		return nil, err
	}
	resp := &pb.ListChartsResponse{NextPageToken: found.Next, TotalSize: found.Total}
	for _, row := range found.Rows {
		resp.Entries = append(resp.Entries, &pb.AverageChartEntry{
			Rank: row.Rank, Release: releases[row.ID], AverageScore: row.AverageScore, ReviewCount: row.ReviewCount,
		})
	}
	return resp, nil
}

func (s *Service) ListChartYears(ctx context.Context, req *pb.ListChartYearsRequest) (*pb.ListChartYearsResponse, error) {
	tracks, err := chartsTracks(req.GetKind())
	if err != nil {
		return nil, err
	}
	years, err := s.queries.ChartYears(ctx, tracks)
	if err != nil {
		return nil, err
	}
	return &pb.ListChartYearsResponse{Years: years}, nil
}
