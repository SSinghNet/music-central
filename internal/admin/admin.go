package admin

import (
	"context"

	pb "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	metadatav1 "github.com/SSinghNet/music-contracts/gen/go/music/metadata/v1"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/SSinghNet/music-central/internal/account"
	"github.com/SSinghNet/music-central/internal/api"
	"github.com/SSinghNet/music-central/internal/auth"
	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/images"
	"github.com/SSinghNet/music-central/internal/resolve"
	"github.com/SSinghNet/music-central/internal/store"
)

type Service struct {
	pb.UnimplementedAdminServiceServer
	pool      *pgxpool.Pool
	queries   *db.Queries
	resolver  *resolve.Resolver
	metadata  metadatav1.MetadataServiceClient
	completer Completer
	lag       LagReader
	view      store.View
	images    *images.Library
}

type Completer interface {
	Complete(ctx context.Context, q *db.Queries, pendingItemID, releaseID uuid.UUID, score *int32) error
}

func NewService(pool *pgxpool.Pool, resolver *resolve.Resolver, metadata metadatav1.MetadataServiceClient, completer Completer, lag LagReader, view store.View, library *images.Library) *Service {
	return &Service{pool: pool, queries: db.New(pool), resolver: resolver, metadata: metadata, completer: completer, lag: lag, view: view, images: library}
}

func (s *Service) ListUsers(ctx context.Context, req *pb.ListUsersRequest) (*pb.ListUsersResponse, error) {
	page, err := api.ParsePage(req.GetPageSize(), req.GetPageToken())
	if err != nil {
		return nil, err
	}
	users, found, err := account.Users(ctx, s.queries, s.view, page)
	if err != nil {
		return nil, err
	}
	return &pb.ListUsersResponse{Users: users, NextPageToken: found.Next, TotalSize: found.Total}, nil
}

func (s *Service) CreateUser(ctx context.Context, req *pb.CreateUserRequest) (*pb.CreateUserResponse, error) {
	id, err := account.CreateUser(ctx, s.queries, account.NewUser{Username: req.GetUsername(), Password: req.GetPassword(), DisplayName: req.GetDisplayName()})
	if err != nil {
		return nil, err
	}
	user, err := account.User(ctx, s.queries, s.view, id)
	if err != nil {
		return nil, err
	}
	return &pb.CreateUserResponse{User: user}, nil
}

func (s *Service) UpdateUser(ctx context.Context, req *pb.UpdateUserRequest) (*pb.UpdateUserResponse, error) {
	id, err := api.ParseID("id", req.GetId())
	if err != nil {
		return nil, err
	}
	current, err := auth.CurrentUser(ctx)
	if err != nil {
		return nil, err
	}
	if req.GetDisabled() && id == current.ID {
		return nil, status.Error(codes.FailedPrecondition, "you cannot disable your own account")
	}
	if err := account.UpdateUser(ctx, s.pool, id, account.UserChange{
		Username: req.Username, DisplayName: req.DisplayName, Password: req.Password, Disabled: req.Disabled,
	}); err != nil {
		return nil, err
	}
	user, err := account.User(ctx, s.queries, s.view, id)
	if err != nil {
		return nil, err
	}
	return &pb.UpdateUserResponse{User: user}, nil
}

func (s *Service) DeleteUserReview(ctx context.Context, req *pb.DeleteUserReviewRequest) (*pb.DeleteUserReviewResponse, error) {
	id, err := api.ParseID("id", req.GetId())
	if err != nil {
		return nil, err
	}
	deleted, err := s.queries.DeleteReview(ctx, id)
	if err != nil {
		return nil, err
	}
	if deleted == 0 {
		return nil, api.NotFound("review")
	}
	return &pb.DeleteUserReviewResponse{}, nil
}
