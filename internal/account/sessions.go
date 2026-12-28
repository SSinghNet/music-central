package account

import (
	"context"
	"time"

	pb "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/SSinghNet/music-central/internal/api"
	"github.com/SSinghNet/music-central/internal/auth"
	"github.com/SSinghNet/music-central/internal/database"
	"github.com/SSinghNet/music-central/internal/database/db"
)

var errUnknownSession = status.Error(codes.FailedPrecondition, "this access token does not say which session it belongs to, refresh it and try again")

func (s *Service) ListSessions(ctx context.Context, req *pb.ListSessionsRequest) (*pb.ListSessionsResponse, error) {
	user, err := auth.CurrentUser(ctx)
	if err != nil {
		return nil, err
	}
	page, err := api.ParsePage(req.GetPageSize(), req.GetPageToken())
	if err != nil {
		return nil, err
	}
	found, err := api.List(page, func(limit, offset int32) ([]db.ListSessionsRow, error) {
		return s.queries.ListSessions(ctx, db.ListSessionsParams{UserID: user.ID, RowLimit: limit, RowOffset: offset})
	}, func(row db.ListSessionsRow) int32 { return row.Total })
	if err != nil {
		return nil, err
	}
	resp := &pb.ListSessionsResponse{NextPageToken: found.Next, TotalSize: found.Total}
	for _, row := range found.Rows {
		resp.Sessions = append(resp.Sessions, &pb.Session{
			Id: row.SessionID.String(), CreatedAt: timestamppb.New(sessionStart(row.SessionID)), LastUsedAt: timestamppb.New(row.LastUsedAt),
			Current: row.SessionID == user.SessionID,
		})
	}
	return resp, nil
}

func (s *Service) EndSession(ctx context.Context, req *pb.EndSessionRequest) (*pb.EndSessionResponse, error) {
	user, err := auth.CurrentUser(ctx)
	if err != nil {
		return nil, err
	}
	id, err := api.ParseID("id", req.GetId())
	if err != nil {
		return nil, err
	}
	return &pb.EndSessionResponse{}, database.InTransaction(ctx, s.pool, func(q *db.Queries) error {
		if _, err := q.LockUser(ctx, user.ID); err != nil {
			return err
		}
		deleted, err := q.DeleteUserSession(ctx, db.DeleteUserSessionParams{UserID: user.ID, SessionID: id})
		return api.MustExist(deleted > 0, err, "session")
	})
}

func (s *Service) EndOtherSessions(ctx context.Context, _ *pb.EndOtherSessionsRequest) (*pb.EndOtherSessionsResponse, error) {
	user, err := auth.CurrentUser(ctx)
	if err != nil {
		return nil, err
	}
	if user.SessionID == uuid.Nil {
		return nil, errUnknownSession
	}
	resp := &pb.EndOtherSessionsResponse{}
	err = database.InTransaction(ctx, s.pool, func(q *db.Queries) error {
		if _, err := q.LockUser(ctx, user.ID); err != nil {
			return err
		}
		var err error
		resp.EndedCount, err = q.DeleteOtherSessions(ctx, db.DeleteOtherSessionsParams{UserID: user.ID, SessionID: user.SessionID})
		return err
	})
	if err != nil {
		return nil, err
	}
	return resp, nil
}

func sessionStart(id uuid.UUID) time.Time {
	return time.Unix(id.Time().UnixTime()).Truncate(time.Millisecond)
}
