package admin

import (
	"context"

	pb "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/SSinghNet/music-central/internal/api"
	"github.com/SSinghNet/music-central/internal/auth"
	"github.com/SSinghNet/music-central/internal/database"
	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/images"
)

const (
	addedByAdmin  = "admin"
	coverNotFound = "cover"
)

var coverSources = map[string]pb.CoverSource{
	"cover_art_archive": pb.CoverSource_COVER_SOURCE_COVER_ART_ARCHIVE,
	addedByAdmin:        pb.CoverSource_COVER_SOURCE_ADMIN,
}

func (s *Service) ListCovers(ctx context.Context, req *pb.ListCoversRequest) (*pb.ListCoversResponse, error) {
	releaseID, err := s.coverRelease(ctx, req.GetReleaseId())
	if err != nil {
		return nil, err
	}
	rows, err := s.queries.ListCovers(ctx, releaseID)
	if err != nil {
		return nil, err
	}
	resp := &pb.ListCoversResponse{}
	for _, row := range rows {
		resp.Covers = append(resp.Covers, s.coverMessage(db.GetCoverRow(row)))
	}
	return resp, nil
}

func (s *Service) AddCover(ctx context.Context, req *pb.AddCoverRequest) (*pb.AddCoverResponse, error) {
	user, err := auth.CurrentUser(ctx)
	if err != nil {
		return nil, err
	}
	releaseID, err := s.coverRelease(ctx, req.GetReleaseId())
	if err != nil {
		return nil, err
	}
	key, err := s.saveCover(ctx, user.ID, req)
	if err != nil {
		return nil, err
	}
	var cover db.GetCoverRow
	err = s.changeCovers(ctx, releaseID, func(q *db.Queries) error {
		id, err := images.AddCover(ctx, q, releaseID, addedByAdmin, key, req.GetShown())
		if err != nil {
			return err
		}
		cover, err = q.GetCover(ctx, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &pb.AddCoverResponse{Cover: s.coverMessage(cover)}, nil
}

func (s *Service) saveCover(ctx context.Context, userID uuid.UUID, req *pb.AddCoverRequest) (string, error) {
	switch image := req.GetImage().(type) {
	case *pb.AddCoverRequest_UploadId:
		uploadID, err := api.ParseID("upload_id", image.UploadId)
		if err != nil {
			return "", err
		}
		key, err := s.images.SaveUpload(ctx, images.Cover, userID, uploadID)
		return key, images.Explain("upload_id", err)
	case *pb.AddCoverRequest_Url:
		address, err := api.Text("url", image.Url, 1, longestURL)
		if err != nil {
			return "", err
		}
		if err := images.CheckURL(address); err != nil {
			return "", api.Invalid("url", "%v", err)
		}
		key, err := s.images.SaveURL(ctx, images.Cover, address)
		return key, images.Explain("url", err)
	default:
		return "", api.Invalid("image", "is required: give an upload_id or a url")
	}
}

func (s *Service) ShowCover(ctx context.Context, req *pb.ShowCoverRequest) (*pb.ShowCoverResponse, error) {
	releaseID, id, err := s.coverIDs(ctx, req)
	if err != nil {
		return nil, err
	}
	var cover db.GetCoverRow
	err = s.changeCovers(ctx, releaseID, func(q *db.Queries) error {
		if err := q.HideCovers(ctx, releaseID); err != nil {
			return err
		}
		shown, err := q.ShowCover(ctx, db.ShowCoverParams{ID: id, ReleaseID: releaseID})
		if err := api.MustExist(shown > 0, err, coverNotFound); err != nil {
			return err
		}
		cover, err = q.GetCover(ctx, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &pb.ShowCoverResponse{Cover: s.coverMessage(cover)}, nil
}

func (s *Service) DeleteCover(ctx context.Context, req *pb.DeleteCoverRequest) (*pb.DeleteCoverResponse, error) {
	releaseID, id, err := s.coverIDs(ctx, req)
	if err != nil {
		return nil, err
	}
	return &pb.DeleteCoverResponse{}, s.changeCovers(ctx, releaseID, func(q *db.Queries) error {
		key, err := q.DeleteCover(ctx, db.DeleteCoverParams{ID: id, ReleaseID: releaseID})
		if err != nil {
			return api.OrNotFound(err, coverNotFound)
		}
		if err := images.Discard(ctx, q, key); err != nil {
			return err
		}
		return q.ShowNewestCoverIfNone(ctx, releaseID)
	})
}

func (s *Service) coverRelease(ctx context.Context, raw string) (uuid.UUID, error) {
	if s.images == nil {
		return uuid.Nil, images.ErrNotSetUp
	}
	id, err := api.ParseID("release_id", raw)
	if err != nil {
		return uuid.Nil, err
	}
	exists, err := s.queries.ReleaseExists(ctx, id)
	return id, api.MustExist(exists, err, "release")
}

func (s *Service) coverIDs(ctx context.Context, req interface {
	GetReleaseId() string
	GetCoverId() string
}) (releaseID, id uuid.UUID, err error) {
	if releaseID, err = s.coverRelease(ctx, req.GetReleaseId()); err != nil {
		return uuid.Nil, uuid.Nil, err
	}
	id, err = api.ParseID("cover_id", req.GetCoverId())
	return releaseID, id, err
}

func (s *Service) changeCovers(ctx context.Context, releaseID uuid.UUID, change func(*db.Queries) error) error {
	return database.InTransaction(ctx, s.pool, func(q *db.Queries) error {
		if _, err := q.LockRelease(ctx, releaseID); err != nil {
			return api.OrNotFound(err, "release")
		}
		return change(q)
	})
}

func (s *Service) coverMessage(row db.GetCoverRow) *pb.Cover {
	return &pb.Cover{
		Id: row.ID.String(), Url: s.view.ImageURL(row.ObjectKey), Source: coverSources[row.Source], Shown: row.Shown, CreatedAt: timestamppb.New(row.CreatedAt),
	}
}
