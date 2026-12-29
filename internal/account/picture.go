package account

import (
	"context"
	"slices"
	"strings"

	pb "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/SSinghNet/music-central/internal/api"
	"github.com/SSinghNet/music-central/internal/auth"
	"github.com/SSinghNet/music-central/internal/database"
	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/images"
)

var uploadTypes = []string{"image/jpeg", "image/png", "image/webp", "image/gif"}

func (s *Service) CreateUpload(ctx context.Context, req *pb.CreateUploadRequest) (*pb.CreateUploadResponse, error) {
	user, err := auth.CurrentUser(ctx)
	if err != nil {
		return nil, err
	}
	if s.images == nil {
		return nil, images.ErrNotSetUp
	}
	if !slices.Contains(uploadTypes, req.GetContentType()) {
		return nil, api.Invalid("content_type", "must be one of %s", strings.Join(uploadTypes, ", "))
	}
	if req.GetSizeBytes() < 1 || req.GetSizeBytes() > images.MaxBytes {
		return nil, api.Invalid("size_bytes", "must be from 1 to %d", images.MaxBytes)
	}
	if !user.Admin {
		if err := s.countUserAttempt(ctx, user.ID, uploads); err != nil {
			return nil, err
		}
	}
	upload, err := s.images.CreateUpload(ctx, user.ID, req.GetContentType(), int64(req.GetSizeBytes()))
	if err != nil {
		return nil, err
	}
	return &pb.CreateUploadResponse{
		UploadId: upload.ID.String(), UploadUrl: upload.URL, Headers: map[string]string{"Content-Type": req.GetContentType()},
		ExpiresAt: timestamppb.New(upload.ExpiresAt),
	}, nil
}

func (s *Service) SetPicture(ctx context.Context, req *pb.SetPictureRequest) (*pb.SetPictureResponse, error) {
	user, err := auth.CurrentUser(ctx)
	if err != nil {
		return nil, err
	}
	if s.images == nil {
		return nil, images.ErrNotSetUp
	}
	uploadID, err := api.ParseID("upload_id", req.GetUploadId())
	if err != nil {
		return nil, err
	}
	saved, err := s.images.SaveUpload(ctx, images.Picture, user.ID, uploadID)
	if err != nil {
		return nil, images.Explain("upload_id", err)
	}
	if err := replacePicture(ctx, s.pool, user.ID, saved.Key); err != nil {
		return nil, err
	}
	profile, err := Profile(ctx, s.queries, s.view, user.ID)
	if err != nil {
		return nil, err
	}
	return &pb.SetPictureResponse{Profile: profile}, nil
}

func (s *Service) DeletePicture(ctx context.Context, _ *pb.DeletePictureRequest) (*pb.DeletePictureResponse, error) {
	user, err := auth.CurrentUser(ctx)
	if err != nil {
		return nil, err
	}
	if s.images == nil {
		return nil, images.ErrNotSetUp
	}
	return &pb.DeletePictureResponse{}, replacePicture(ctx, s.pool, user.ID, "")
}

func RemovePicture(ctx context.Context, pool *pgxpool.Pool, userID uuid.UUID) error {
	return replacePicture(ctx, pool, userID, "")
}

func replacePicture(ctx context.Context, pool *pgxpool.Pool, userID uuid.UUID, key string) error {
	return database.InTransaction(ctx, pool, func(q *db.Queries) error {
		if key != "" {
			if err := images.Use(ctx, q, key); err != nil {
				return err
			}
		}
		previous, err := q.SetPicture(ctx, db.SetPictureParams{ID: userID, PictureKey: key})
		if err != nil {
			return api.OrNotFound(err, "user")
		}
		return images.Discard(ctx, q, previous)
	})
}
