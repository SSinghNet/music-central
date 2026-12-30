package admin

import (
	"context"

	pb "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	"github.com/google/uuid"

	"github.com/SSinghNet/music-central/internal/api"
	"github.com/SSinghNet/music-central/internal/auth"
	"github.com/SSinghNet/music-central/internal/database"
	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/images"
	"github.com/SSinghNet/music-central/internal/queue"
)

func (s *Service) UpdateArtist(ctx context.Context, req *pb.UpdateArtistRequest) (*pb.UpdateArtistResponse, error) {
	id, err := api.ParseID("id", req.GetId())
	if err != nil {
		return nil, err
	}
	change := db.UpdateArtistParams{ID: id, EditedFields: []string{}}
	for _, text := range []struct {
		field    string
		value    *string
		shortest int
		to       **string
	}{
		{"name", req.Name, 1, &change.Name},
		{"sort_name", req.SortName, 0, &change.SortName},
	} {
		if text.value == nil {
			continue
		}
		value, err := api.Text(text.field, *text.value, text.shortest, longestTitle)
		if err != nil {
			return nil, err
		}
		*text.to = &value
		change.EditedFields = append(change.EditedFields, text.field)
	}
	if req.Bio != nil {
		if change.BioText, change.BioSourceUrl, change.BioLicense, err = checkSourcedText("bio", req.Bio); err != nil {
			return nil, err
		}
		change.EditedFields = append(change.EditedFields, "bio")
	}
	updated, err := s.queries.UpdateArtist(ctx, change)
	if err := api.MustExist(updated > 0, err, "artist"); err != nil {
		return nil, err
	}
	artist, err := s.view.Artist(ctx, s.queries, id)
	if err != nil {
		return nil, err
	}
	return &pb.UpdateArtistResponse{Artist: artist}, nil
}

func (s *Service) SetArtistImage(ctx context.Context, req *pb.SetArtistImageRequest) (*pb.SetArtistImageResponse, error) {
	user, err := auth.CurrentUser(ctx)
	if err != nil {
		return nil, err
	}
	id, err := s.imageArtist(ctx, req.GetId())
	if err != nil {
		return nil, err
	}
	change, err := checkImageCredit(req.GetCredit())
	if err != nil {
		return nil, err
	}
	var source imageSource
	switch image := req.GetImage().(type) {
	case *pb.SetArtistImageRequest_UploadId:
		source.uploadID = &image.UploadId
	case *pb.SetArtistImageRequest_Url:
		source.url = &image.Url
	}
	saved, err := s.saveImage(ctx, images.Artist, user.ID, source)
	if err != nil {
		return nil, err
	}
	change.ID, change.ImageKey = id, saved.Key
	if err := s.changeArtistImage(ctx, change); err != nil {
		return nil, err
	}
	artist, err := s.view.Artist(ctx, s.queries, id)
	if err != nil {
		return nil, err
	}
	return &pb.SetArtistImageResponse{Artist: artist}, nil
}

func (s *Service) DeleteArtistImage(ctx context.Context, req *pb.DeleteArtistImageRequest) (*pb.DeleteArtistImageResponse, error) {
	id, err := s.imageArtist(ctx, req.GetId())
	if err != nil {
		return nil, err
	}
	return &pb.DeleteArtistImageResponse{}, s.changeArtistImage(ctx, db.SetArtistImageByHandParams{ID: id})
}

func (s *Service) imageArtist(ctx context.Context, raw string) (uuid.UUID, error) {
	if s.images == nil {
		return uuid.Nil, images.ErrNotSetUp
	}
	id, err := api.ParseID("id", raw)
	if err != nil {
		return uuid.Nil, err
	}
	exists, err := s.queries.ArtistExists(ctx, id)
	return id, api.MustExist(exists, err, "artist")
}

func (s *Service) changeArtistImage(ctx context.Context, change db.SetArtistImageByHandParams) error {
	return database.InTransaction(ctx, s.pool, func(q *db.Queries) error {
		current, err := q.LockArtistImage(ctx, change.ID)
		if err != nil {
			return api.OrNotFound(err, "artist")
		}
		if err := images.Discard(ctx, q, current.ImageKey); err != nil {
			return err
		}
		if change.ImageKey != "" {
			if err := images.Use(ctx, q, change.ImageKey); err != nil {
				return err
			}
		}
		if err := q.SetArtistImageByHand(ctx, change); err != nil {
			return err
		}
		return queue.Clear(ctx, q, queue.ArtistPhotos, change.ID)
	})
}

func checkImageCredit(credit *pb.ImageCredit) (change db.SetArtistImageByHandParams, err error) {
	if change.ImageAuthor, err = api.Text("credit.author", credit.GetAuthor(), 0, longestTitle); err != nil {
		return change, err
	}
	if change.ImageLicense, err = api.Text("credit.license", credit.GetLicense(), 0, longestLabel); err != nil {
		return change, err
	}
	for _, link := range []struct {
		field, value string
		to           *string
	}{
		{"credit.license_url", credit.GetLicenseUrl(), &change.ImageLicenseUrl},
		{"credit.source_url", credit.GetSourceUrl(), &change.ImagePageUrl},
	} {
		if link.value == "" {
			continue
		}
		if *link.to, err = checkURL(link.field, link.value); err != nil {
			return change, err
		}
	}
	return change, nil
}
