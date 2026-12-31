package library

import (
	"context"
	"fmt"

	pb "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	"github.com/google/uuid"

	"github.com/SSinghNet/music-central/internal/account"
	"github.com/SSinghNet/music-central/internal/api"
	"github.com/SSinghNet/music-central/internal/auth"
	"github.com/SSinghNet/music-central/internal/database"
	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/store"
)

const longestReview = 50_000

type Service struct {
	pb.UnimplementedLibraryServiceServer
	pool    *database.Pool
	queries *db.Queries
	view    store.View
}

func NewService(pool *database.Pool, view store.View) *Service {
	return &Service{pool: pool, queries: db.New(pool), view: view}
}

func (s *Service) PutReview(ctx context.Context, req *pb.PutReviewRequest) (*pb.PutReviewResponse, error) {
	user, err := auth.CurrentUser(ctx)
	if err != nil {
		return nil, err
	}
	releaseID, err := api.ParseID("release_id", req.GetReleaseId())
	if err != nil {
		return nil, err
	}
	if req.Score == nil {
		return nil, api.Invalid("score", "is required")
	}
	if *req.Score < 0 || *req.Score > 100 {
		return nil, api.Invalid("score", "must be from 0 to 100")
	}
	text, err := api.Text("text_markdown", req.GetTextMarkdown(), 0, longestReview)
	if err != nil {
		return nil, err
	}
	row, err := s.queries.PutReview(ctx, db.PutReviewParams{
		ID: uuid.Must(uuid.NewV7()), UserID: user.ID, ReleaseID: releaseID, Score: *req.Score, TextMarkdown: text,
	})
	if api.IsForeignKeyViolation(err) {
		return nil, api.NotFound("release")
	}
	if err != nil {
		return nil, err
	}
	reviews, err := s.reviews(ctx, []db.Review{row})
	if err != nil {
		return nil, err
	}
	return &pb.PutReviewResponse{Review: reviews[0]}, nil
}

func (s *Service) DeleteReview(ctx context.Context, req *pb.DeleteReviewRequest) (*pb.DeleteReviewResponse, error) {
	user, err := auth.CurrentUser(ctx)
	if err != nil {
		return nil, err
	}
	releaseID, err := api.ParseID("release_id", req.GetReleaseId())
	if err != nil {
		return nil, err
	}
	deleted, err := s.queries.DeleteUserReleaseReview(ctx, db.DeleteUserReleaseReviewParams{UserID: user.ID, ReleaseID: releaseID})
	if err != nil {
		return nil, err
	}
	if deleted == 0 {
		return nil, api.NotFound("review")
	}
	return &pb.DeleteReviewResponse{}, nil
}

func (s *Service) GetReview(ctx context.Context, req *pb.GetReviewRequest) (*pb.GetReviewResponse, error) {
	id, err := api.ParseID("id", req.GetId())
	if err != nil {
		return nil, err
	}
	found, err := s.view.ReviewsByID(ctx, s.queries, []uuid.UUID{id})
	if err != nil {
		return nil, err
	}
	review, exists := found[id]
	if !exists {
		return nil, api.NotFound("review")
	}
	return &pb.GetReviewResponse{Review: review}, nil
}

func (s *Service) ListReleaseReviews(ctx context.Context, req *pb.ListReleaseReviewsRequest) (*pb.ListReleaseReviewsResponse, error) {
	id, err := api.ParseID("release_id", req.GetReleaseId())
	if err != nil {
		return nil, err
	}
	page, err := api.ParsePage(req)
	if err != nil {
		return nil, err
	}
	exists, err := s.queries.ReleaseExists(ctx, id)
	if err := api.MustExist(exists, err, "release"); err != nil {
		return nil, err
	}
	found, err := api.List(page, func(limit, offset int32) ([]db.ListReleaseReviewsRow, error) {
		return s.queries.ListReleaseReviews(ctx, db.ListReleaseReviewsParams{ReleaseID: id, RowLimit: limit, RowOffset: offset})
	}, func(row db.ListReleaseReviewsRow) int32 { return row.Total })
	if err != nil {
		return nil, err
	}
	var rows []db.Review
	for _, row := range found.Rows {
		rows = append(rows, row.Review)
	}
	reviews, err := s.reviews(ctx, rows)
	if err != nil {
		return nil, err
	}
	return &pb.ListReleaseReviewsResponse{Reviews: reviews, NextPageToken: found.Next, TotalSize: found.Total}, nil
}

func (s *Service) ListRecentReviews(ctx context.Context, req *pb.ListRecentReviewsRequest) (*pb.ListRecentReviewsResponse, error) {
	page, err := api.ParsePage(req)
	if err != nil {
		return nil, err
	}
	found, err := api.List(page, func(limit, offset int32) ([]db.ListRecentReviewsRow, error) {
		return s.queries.ListRecentReviews(ctx, db.ListRecentReviewsParams{RowLimit: limit, RowOffset: offset})
	}, func(row db.ListRecentReviewsRow) int32 { return row.Total })
	if err != nil {
		return nil, err
	}
	var rows []db.Review
	for _, row := range found.Rows {
		rows = append(rows, row.Review)
	}
	reviews, err := s.reviews(ctx, rows)
	if err != nil {
		return nil, err
	}
	return &pb.ListRecentReviewsResponse{Reviews: reviews, NextPageToken: found.Next, TotalSize: found.Total}, nil
}

func (s *Service) GetUser(ctx context.Context, req *pb.GetUserRequest) (*pb.GetUserResponse, error) {
	id, err := api.ParseID("id", req.GetId())
	if err != nil {
		return nil, err
	}
	profile, err := account.Profile(ctx, s.queries, s.view, id)
	if err != nil {
		return nil, err
	}
	return &pb.GetUserResponse{Profile: profile}, nil
}

func (s *Service) GetUserByUsername(ctx context.Context, req *pb.GetUserByUsernameRequest) (*pb.GetUserByUsernameResponse, error) {
	profile, err := account.ProfileByUsername(ctx, s.queries, s.view, req.GetUsername())
	if err != nil {
		return nil, err
	}
	return &pb.GetUserByUsernameResponse{Profile: profile}, nil
}

func (s *Service) ListUserReviews(ctx context.Context, req *pb.ListUserReviewsRequest) (*pb.ListUserReviewsResponse, error) {
	id, page, err := s.userPage(ctx, req)
	if err != nil {
		return nil, err
	}
	found, err := api.List(page, func(limit, offset int32) ([]db.ListUserReviewsRow, error) {
		return s.queries.ListUserReviews(ctx, db.ListUserReviewsParams{UserID: id, RowLimit: limit, RowOffset: offset})
	}, func(row db.ListUserReviewsRow) int32 { return row.Total })
	if err != nil {
		return nil, err
	}
	var rows []db.Review
	for _, row := range found.Rows {
		rows = append(rows, row.Review)
	}
	reviews, err := s.reviews(ctx, rows)
	if err != nil {
		return nil, err
	}
	return &pb.ListUserReviewsResponse{Reviews: reviews, NextPageToken: found.Next, TotalSize: found.Total}, nil
}

func (s *Service) ListUserCharts(ctx context.Context, req *pb.ListUserChartsRequest) (*pb.ListUserChartsResponse, error) {
	year, tracks, err := chartChoices(req)
	if err != nil {
		return nil, err
	}
	id, page, err := s.userPage(ctx, req)
	if err != nil {
		return nil, err
	}
	found, err := api.List(page, func(limit, offset int32) ([]db.UserChartRow, error) {
		return s.queries.UserChart(ctx, db.UserChartParams{
			UserID: id, Year: year, Tracks: tracks,
			RowLimit: limit, RowOffset: offset,
		})
	}, func(row db.UserChartRow) int32 { return row.Total })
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
	resp := &pb.ListUserChartsResponse{NextPageToken: found.Next, TotalSize: found.Total}
	for _, row := range found.Rows {
		resp.Entries = append(resp.Entries, &pb.ChartEntry{Rank: row.Rank, Release: releases[row.ID], Score: row.Score})
	}
	return resp, nil
}

func (s *Service) ListUserChartYears(ctx context.Context, req *pb.ListUserChartYearsRequest) (*pb.ListUserChartYearsResponse, error) {
	tracks, err := chartsTracks(req.GetKind())
	if err != nil {
		return nil, err
	}
	id, err := api.ParseID("user_id", req.GetUserId())
	if err != nil {
		return nil, err
	}
	exists, err := s.queries.UserExists(ctx, id)
	if err := api.MustExist(exists, err, "user"); err != nil {
		return nil, err
	}
	years, err := s.queries.UserChartYears(ctx, db.UserChartYearsParams{UserID: id, Tracks: tracks})
	if err != nil {
		return nil, err
	}
	return &pb.ListUserChartYearsResponse{Years: years}, nil
}

func chartChoices(req interface {
	GetYear() int32
	GetKind() pb.ChartKind
}) (year string, tracks bool, err error) {
	if req.GetYear() < 1 || req.GetYear() > 9999 {
		return "", false, api.Invalid("year", "is required and must be from 1 to 9999")
	}
	tracks, err = chartsTracks(req.GetKind())
	return fmt.Sprintf("%04d", req.GetYear()), tracks, err
}

func chartsTracks(kind pb.ChartKind) (bool, error) {
	if _, known := pb.ChartKind_name[int32(kind)]; !known {
		return false, api.Invalid("kind", "must be album or track")
	}
	return kind == pb.ChartKind_CHART_KIND_TRACK, nil
}

func (s *Service) reviews(ctx context.Context, rows []db.Review) ([]*pb.Review, error) {
	return s.view.Reviews(ctx, s.queries, rows)
}

func (s *Service) userPage(ctx context.Context, req interface {
	api.PageRequest
	GetUserId() string
}) (uuid.UUID, api.Page, error) {
	id, err := api.ParseID("user_id", req.GetUserId())
	if err != nil {
		return uuid.Nil, api.Page{}, err
	}
	page, err := api.ParsePage(req)
	if err != nil {
		return uuid.Nil, api.Page{}, err
	}
	exists, err := s.queries.UserExists(ctx, id)
	return id, page, api.MustExist(exists, err, "user")
}
