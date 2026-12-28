package library

import (
	"context"

	pb "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/SSinghNet/music-central/internal/api"
	"github.com/SSinghNet/music-central/internal/auth"
	"github.com/SSinghNet/music-central/internal/database/db"
)

func (s *Service) MarkListened(ctx context.Context, req *pb.MarkListenedRequest) (*pb.MarkListenedResponse, error) {
	user, err := auth.CurrentUser(ctx)
	if err != nil {
		return nil, err
	}
	releaseID, err := api.ParseID("release_id", req.GetReleaseId())
	if err != nil {
		return nil, err
	}
	err = s.queries.MarkListened(ctx, db.MarkListenedParams{UserID: user.ID, ReleaseID: releaseID})
	if api.IsForeignKeyViolation(err) {
		return nil, api.NotFound("release")
	}
	if err != nil {
		return nil, err
	}
	return &pb.MarkListenedResponse{}, nil
}

func (s *Service) UnmarkListened(ctx context.Context, req *pb.UnmarkListenedRequest) (*pb.UnmarkListenedResponse, error) {
	user, err := auth.CurrentUser(ctx)
	if err != nil {
		return nil, err
	}
	releaseID, err := api.ParseID("release_id", req.GetReleaseId())
	if err != nil {
		return nil, err
	}
	deleted, err := s.queries.UnmarkListened(ctx, db.UnmarkListenedParams{UserID: user.ID, ReleaseID: releaseID})
	if err := api.MustExist(deleted > 0, err, "listened mark"); err != nil {
		return nil, err
	}
	return &pb.UnmarkListenedResponse{}, nil
}

func (s *Service) ListListened(ctx context.Context, req *pb.ListListenedRequest) (*pb.ListListenedResponse, error) {
	user, err := auth.CurrentUser(ctx)
	if err != nil {
		return nil, err
	}
	page, err := api.ParsePage(req.GetPageSize(), req.GetPageToken())
	if err != nil {
		return nil, err
	}
	found, err := api.List(page, func(limit, offset int32) ([]db.ListListenedRow, error) {
		return s.queries.ListListened(ctx, db.ListListenedParams{UserID: user.ID, RowLimit: limit, RowOffset: offset})
	}, func(row db.ListListenedRow) int32 { return row.Total })
	if err != nil {
		return nil, err
	}
	var ids []uuid.UUID
	for _, row := range found.Rows {
		ids = append(ids, row.ReleaseID)
	}
	releases, err := s.view.SummariesByID(ctx, s.queries, ids)
	if err != nil {
		return nil, err
	}
	resp := &pb.ListListenedResponse{NextPageToken: found.Next, TotalSize: found.Total}
	for _, row := range found.Rows {
		resp.Releases = append(resp.Releases, &pb.ListenedRelease{Release: releases[row.ReleaseID], MarkedAt: timestamppb.New(row.ListenedAt), Reviewed: row.Reviewed, Marked: row.Marked})
	}
	return resp, nil
}
