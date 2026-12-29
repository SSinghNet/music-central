package catalog

import (
	"context"

	pb "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"

	"github.com/SSinghNet/music-central/internal/api"
	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/store"
)

func (s *Service) ListRecordLabels(ctx context.Context, req *pb.ListRecordLabelsRequest) (*pb.ListRecordLabelsResponse, error) {
	page, err := api.ParsePage(req)
	if err != nil {
		return nil, err
	}
	if _, known := pb.RecordLabelSort_name[int32(req.GetSort())]; !known {
		return nil, api.Invalid("sort", "is unknown")
	}
	mostReleases := req.GetSort() == pb.RecordLabelSort_RECORD_LABEL_SORT_MOST_RELEASES
	found, err := api.ListIDs(page, func(limit, offset int32) ([]db.ListRecordLabelIDsRow, error) {
		return s.queries.ListRecordLabelIDs(ctx, db.ListRecordLabelIDsParams{MostReleases: mostReleases, RowLimit: limit, RowOffset: offset})
	})
	if err != nil {
		return nil, err
	}
	labels, err := store.RecordLabels(ctx, s.queries, found.Rows)
	if err != nil {
		return nil, err
	}
	return &pb.ListRecordLabelsResponse{RecordLabels: labels, NextPageToken: found.Next, TotalSize: found.Total}, nil
}

func (s *Service) GetRecordLabel(ctx context.Context, req *pb.GetRecordLabelRequest) (*pb.GetRecordLabelResponse, error) {
	id, err := api.ParseID("id", req.GetId())
	if err != nil {
		return nil, err
	}
	if id, err = s.queries.ResolveRecordLabel(ctx, id); err != nil {
		return nil, api.OrNotFound(err, "record label")
	}
	label, err := store.RecordLabel(ctx, s.queries, id)
	if err != nil {
		return nil, err
	}
	details, err := store.RecordLabelDetails(ctx, s.queries, id)
	if err != nil {
		return nil, err
	}
	return &pb.GetRecordLabelResponse{RecordLabel: label, Details: details}, nil
}

func (s *Service) ListRecordLabelReleases(ctx context.Context, req *pb.ListRecordLabelReleasesRequest) (*pb.ListRecordLabelReleasesResponse, error) {
	id, err := api.ParseID("id", req.GetId())
	if err != nil {
		return nil, err
	}
	page, err := api.ParsePage(req)
	if err != nil {
		return nil, err
	}
	if id, err = s.queries.ResolveRecordLabel(ctx, id); err != nil {
		return nil, api.OrNotFound(err, "record label")
	}
	releases, found, err := s.list(ctx, db.ListReleaseIDsParams{RecordLabelID: &id}, req.GetTypes(), req.GetSort(), page)
	if err != nil {
		return nil, err
	}
	return &pb.ListRecordLabelReleasesResponse{Releases: releases, NextPageToken: found.Next, TotalSize: found.Total}, nil
}
