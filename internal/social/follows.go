package social

import (
	"context"

	pb "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/SSinghNet/music-central/internal/api"
	"github.com/SSinghNet/music-central/internal/auth"
	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/store"
)

type Service struct {
	pb.UnimplementedSocialServiceServer
	pool     *pgxpool.Pool
	queries  *db.Queries
	view     store.View
	counting api.Slots
}

func NewService(pool *pgxpool.Pool, view store.View) *Service {
	return &Service{pool: pool, queries: db.New(pool), view: view, counting: api.NewSlots(concurrentStatistics)}
}

func (s *Service) FollowUser(ctx context.Context, req *pb.FollowUserRequest) (*pb.FollowUserResponse, error) {
	me, other, err := s.meAndOther(ctx, req.GetUserId())
	if err != nil {
		return nil, err
	}
	if me == other {
		return nil, status.Error(codes.FailedPrecondition, "you cannot follow yourself")
	}
	err = s.queries.FollowUser(ctx, db.FollowUserParams{FollowerID: me, FollowedID: other})
	if err != nil {
		return nil, err
	}
	return &pb.FollowUserResponse{}, nil
}

func (s *Service) UnfollowUser(ctx context.Context, req *pb.UnfollowUserRequest) (*pb.UnfollowUserResponse, error) {
	me, other, err := s.meAndOther(ctx, req.GetUserId())
	if err != nil {
		return nil, err
	}
	if err := s.queries.UnfollowUser(ctx, db.UnfollowUserParams{FollowerID: me, FollowedID: other}); err != nil {
		return nil, err
	}
	return &pb.UnfollowUserResponse{}, nil
}

func (s *Service) GetFollowState(ctx context.Context, req *pb.GetFollowStateRequest) (*pb.GetFollowStateResponse, error) {
	me, other, err := s.meAndOther(ctx, req.GetUserId())
	if err != nil {
		return nil, err
	}
	state, err := s.queries.FollowState(ctx, db.FollowStateParams{UserID: me, OtherID: other})
	if err != nil {
		return nil, err
	}
	return &pb.GetFollowStateResponse{Following: state.Following, FollowedBy: state.FollowedBy}, nil
}

func (s *Service) ListFollowing(ctx context.Context, req *pb.ListFollowingRequest) (*pb.ListFollowingResponse, error) {
	users, found, err := s.listUsers(ctx, req, func(id uuid.UUID, page api.Page) (api.Listing[uuid.UUID], error) {
		return api.ListIDs(page, func(limit, offset int32) ([]db.ListFollowingIDsRow, error) {
			return s.queries.ListFollowingIDs(ctx, db.ListFollowingIDsParams{UserID: id, RowLimit: limit, RowOffset: offset})
		})
	})
	if err != nil {
		return nil, err
	}
	return &pb.ListFollowingResponse{Users: users, NextPageToken: found.Next, TotalSize: found.Total}, nil
}

func (s *Service) ListFollowers(ctx context.Context, req *pb.ListFollowersRequest) (*pb.ListFollowersResponse, error) {
	users, found, err := s.listUsers(ctx, req, func(id uuid.UUID, page api.Page) (api.Listing[uuid.UUID], error) {
		return api.ListIDs(page, func(limit, offset int32) ([]db.ListFollowerIDsRow, error) {
			return s.queries.ListFollowerIDs(ctx, db.ListFollowerIDsParams{UserID: id, RowLimit: limit, RowOffset: offset})
		})
	})
	if err != nil {
		return nil, err
	}
	return &pb.ListFollowersResponse{Users: users, NextPageToken: found.Next, TotalSize: found.Total}, nil
}

func (s *Service) listUsers(ctx context.Context, req interface {
	GetUserId() string
	GetPageSize() int32
	GetPageToken() string
}, find func(uuid.UUID, api.Page) (api.Listing[uuid.UUID], error)) ([]*pb.UserSummary, api.Listing[uuid.UUID], error) {
	none := api.Listing[uuid.UUID]{}
	id, err := s.existingUser(ctx, req.GetUserId())
	if err != nil {
		return nil, none, err
	}
	page, err := api.ParsePage(req.GetPageSize(), req.GetPageToken())
	if err != nil {
		return nil, none, err
	}
	found, err := find(id, page)
	if err != nil {
		return nil, none, err
	}
	byID, err := s.view.Users(ctx, s.queries, found.Rows)
	if err != nil {
		return nil, none, err
	}
	var users []*pb.UserSummary
	for _, id := range found.Rows {
		if user, exists := byID[id]; exists {
			users = append(users, user)
		}
	}
	return users, found, nil
}

func (s *Service) meAndOther(ctx context.Context, rawID string) (me, other uuid.UUID, err error) {
	user, err := auth.CurrentUser(ctx)
	if err != nil {
		return uuid.Nil, uuid.Nil, err
	}
	other, err = s.existingUser(ctx, rawID)
	return user.ID, other, err
}

func (s *Service) existingUser(ctx context.Context, rawID string) (uuid.UUID, error) {
	id, err := api.ParseID("user_id", rawID)
	if err != nil {
		return uuid.Nil, err
	}
	exists, err := s.queries.UserExists(ctx, id)
	return id, api.MustExist(exists, err, "user")
}
