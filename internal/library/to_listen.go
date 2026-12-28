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

func (s *Service) SaveToListen(ctx context.Context, req *pb.SaveToListenRequest) (*pb.SaveToListenResponse, error) {
	user, err := auth.CurrentUser(ctx)
	if err != nil {
		return nil, err
	}
	releaseID, err := api.ParseID("release_id", req.GetReleaseId())
	if err != nil {
		return nil, err
	}
	err = s.queries.SaveToListen(ctx, db.SaveToListenParams{UserID: user.ID, ReleaseID: releaseID})
	if api.IsForeignKeyViolation(err) {
		return nil, api.NotFound("release")
	}
	if err != nil {
		return nil, err
	}
	return &pb.SaveToListenResponse{}, nil
}

func (s *Service) RemoveToListen(ctx context.Context, req *pb.RemoveToListenRequest) (*pb.RemoveToListenResponse, error) {
	user, err := auth.CurrentUser(ctx)
	if err != nil {
		return nil, err
	}
	releaseID, err := api.ParseID("release_id", req.GetReleaseId())
	if err != nil {
		return nil, err
	}
	deleted, err := s.queries.RemoveToListen(ctx, db.RemoveToListenParams{UserID: user.ID, ReleaseID: releaseID})
	if err := api.MustExist(deleted > 0, err, "to-listen entry"); err != nil {
		return nil, err
	}
	return &pb.RemoveToListenResponse{}, nil
}

func (s *Service) ListToListen(ctx context.Context, req *pb.ListToListenRequest) (*pb.ListToListenResponse, error) {
	user, err := auth.CurrentUser(ctx)
	if err != nil {
		return nil, err
	}
	page, err := api.ParsePage(req.GetPageSize(), req.GetPageToken())
	if err != nil {
		return nil, err
	}
	found, err := api.List(page, func(limit, offset int32) ([]db.ListToListenRow, error) {
		return s.queries.ListToListen(ctx, db.ListToListenParams{UserID: user.ID, RowLimit: limit, RowOffset: offset})
	}, func(row db.ListToListenRow) int32 { return row.Total })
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
	resp := &pb.ListToListenResponse{NextPageToken: found.Next, TotalSize: found.Total}
	for _, row := range found.Rows {
		resp.Releases = append(resp.Releases, &pb.ToListenRelease{Release: releases[row.ReleaseID], SavedAt: timestamppb.New(row.SavedAt)})
	}
	return resp, nil
}
