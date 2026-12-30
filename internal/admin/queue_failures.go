package admin

import (
	"context"

	pb "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/SSinghNet/music-central/internal/api"
	"github.com/SSinghNet/music-central/internal/database"
	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/queue"
)

const mostRetried = 100

func (s *Service) ListQueueFailures(ctx context.Context, req *pb.ListQueueFailuresRequest) (*pb.ListQueueFailuresResponse, error) {
	name, err := queueNamed(req.GetKind())
	if err != nil {
		return nil, err
	}
	page, err := api.ParsePage(req)
	if err != nil {
		return nil, err
	}
	if name == queue.Covers {
		return s.missingCovers(ctx, page)
	}
	found, err := api.List(page, func(limit, offset int32) ([]db.ListQueueFailuresRow, error) {
		return s.queries.ListQueueFailures(ctx, db.ListQueueFailuresParams{Queue: string(name), RowLimit: limit, RowOffset: offset})
	}, func(row db.ListQueueFailuresRow) int32 { return row.Total })
	if err != nil {
		return nil, err
	}
	resp := &pb.ListQueueFailuresResponse{NextPageToken: found.Next, TotalSize: found.Total}
	for _, row := range found.Rows {
		resp.Failures = append(resp.Failures, &pb.QueueFailure{
			Id: row.ItemID.String(), Name: row.Name, ReleaseId: idOrEmpty(row.ReleaseID), ArtistId: idOrEmpty(row.ArtistID),
			RecordLabelId: idOrEmpty(row.RecordLabelID), Error: row.Error, FailedAt: timestamppb.New(row.FailedAt),
		})
	}
	return resp, nil
}

func (s *Service) missingCovers(ctx context.Context, page api.Page) (*pb.ListQueueFailuresResponse, error) {
	found, err := api.List(page, func(limit, offset int32) ([]db.ListMissingCoversRow, error) {
		return s.queries.ListMissingCovers(ctx, db.ListMissingCoversParams{RowLimit: limit, RowOffset: offset})
	}, func(row db.ListMissingCoversRow) int32 { return row.Total })
	if err != nil {
		return nil, err
	}
	resp := &pb.ListQueueFailuresResponse{NextPageToken: found.Next, TotalSize: found.Total}
	for _, row := range found.Rows {
		resp.Failures = append(resp.Failures, &pb.QueueFailure{
			Id: row.ID.String(), Name: row.Name, ReleaseId: idOrEmpty(row.ReleaseID), PendingItemId: row.ID.String(),
			Error: row.Error, FailedAt: timestamppb.New(row.FailedAt),
		})
	}
	return resp, nil
}

func (s *Service) RetryQueueFailures(ctx context.Context, req *pb.RetryQueueFailuresRequest) (*pb.RetryQueueFailuresResponse, error) {
	name, err := queueNamed(req.GetKind())
	if err != nil {
		return nil, err
	}
	if req.GetAll() == (len(req.GetIds()) > 0) {
		return nil, api.Invalid("ids", "must be given, or all must be true, but not both")
	}
	if len(req.GetIds()) > mostRetried {
		return nil, api.Invalid("ids", "must have at most %d values", mostRetried)
	}
	var ids []uuid.UUID
	for _, raw := range req.GetIds() {
		id, err := api.ParseID("ids", raw)
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	var retried int64
	err = database.InTransaction(ctx, s.pool, func(q *db.Queries) (err error) {
		retried, err = queue.Retry(ctx, q, name, ids, req.GetAll())
		return err
	})
	if err != nil {
		return nil, err
	}
	return &pb.RetryQueueFailuresResponse{RetriedCount: int32(retried)}, nil
}

func queueNamed(kind pb.BackgroundQueueKind) (queue.Name, error) {
	for _, known := range backgroundQueues {
		if known.kind == kind {
			return known.name, nil
		}
	}
	return "", api.Invalid("kind", "must be one of the background queues")
}

func idOrEmpty(id *uuid.UUID) string {
	if id == nil {
		return ""
	}
	return id.String()
}
