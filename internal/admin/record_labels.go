package admin

import (
	"context"

	pb "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/SSinghNet/music-central/internal/api"
	"github.com/SSinghNet/music-central/internal/database"
	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/store"
)

func (s *Service) UpdateRecordLabel(ctx context.Context, req *pb.UpdateRecordLabelRequest) (*pb.UpdateRecordLabelResponse, error) {
	id, err := api.ParseID("id", req.GetId())
	if err != nil {
		return nil, err
	}
	if req.Name != nil {
		name, err := api.Text("name", req.GetName(), 0, longestTitle)
		if err != nil {
			return nil, err
		}
		if err := s.nameRecordLabel(ctx, id, name); err != nil {
			return nil, err
		}
	}
	label, err := store.RecordLabel(ctx, s.queries, id)
	if err != nil {
		return nil, err
	}
	return &pb.UpdateRecordLabelResponse{RecordLabel: label}, nil
}

func (s *Service) MergeRecordLabel(ctx context.Context, req *pb.MergeRecordLabelRequest) (*pb.MergeRecordLabelResponse, error) {
	from, err := api.ParseID("id", req.GetId())
	if err != nil {
		return nil, err
	}
	to, err := api.ParseID("into_record_label_id", req.GetIntoRecordLabelId())
	if err != nil {
		return nil, err
	}
	if from == to {
		return nil, api.Invalid("into_record_label_id", "must be a different label")
	}
	var label *pb.RecordLabel
	err = database.InTransaction(ctx, s.pool, func(q *db.Queries) error {
		if err := store.MergeRecordLabels(ctx, q, from, to); err != nil {
			return err
		}
		label, err = store.RecordLabel(ctx, q, to)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &pb.MergeRecordLabelResponse{RecordLabel: label}, nil
}

func (s *Service) nameRecordLabel(ctx context.Context, id uuid.UUID, name string) error {
	if name == "" {
		reset, err := s.queries.ResetRecordLabelName(ctx, id)
		if err != nil || reset > 0 {
			return err
		}
		if _, err := s.queries.ResolveRecordLabel(ctx, id); err != nil {
			return api.OrNotFound(err, "record label")
		}
		return api.Invalid("name", "must not be empty for a label that is not from MusicBrainz")
	}
	renamed, err := s.queries.RenameRecordLabel(ctx, db.RenameRecordLabelParams{ID: id, Name: name})
	if api.IsUniqueViolation(err) {
		return status.Error(codes.AlreadyExists, "a label with this name already exists, merge them instead")
	}
	return api.MustExist(renamed > 0, err, "record label")
}
