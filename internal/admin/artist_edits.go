package admin

import (
	"context"
	"slices"

	pb "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"

	"github.com/SSinghNet/music-central/internal/api"
	"github.com/SSinghNet/music-central/internal/database"
	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/images"
	"github.com/SSinghNet/music-central/internal/queue"
)

const imageField = "image"

type artistField struct {
	field pb.ArtistField
	name  string
}

var artistFields = []artistField{
	{pb.ArtistField_ARTIST_FIELD_NAME, "name"},
	{pb.ArtistField_ARTIST_FIELD_SORT_NAME, "sort_name"},
	{pb.ArtistField_ARTIST_FIELD_BIO, "bio"},
	{pb.ArtistField_ARTIST_FIELD_IMAGE, imageField},
}

func (s *Service) ListArtistEdits(ctx context.Context, req *pb.ListArtistEditsRequest) (*pb.ListArtistEditsResponse, error) {
	id, err := api.ParseID("id", req.GetId())
	if err != nil {
		return nil, err
	}
	edited, err := s.queries.ListArtistEdits(ctx, id)
	if err != nil {
		return nil, api.OrNotFound(err, "artist")
	}
	resp := &pb.ListArtistEditsResponse{}
	for _, known := range artistFields {
		if slices.Contains(edited, known.name) {
			resp.Fields = append(resp.Fields, known.field)
		}
	}
	return resp, nil
}

func (s *Service) ResetArtistFields(ctx context.Context, req *pb.ResetArtistFieldsRequest) (*pb.ResetArtistFieldsResponse, error) {
	id, err := api.ParseID("id", req.GetId())
	if err != nil {
		return nil, err
	}
	names, err := artistFieldNames(req.GetFields())
	if err != nil {
		return nil, err
	}
	err = database.InTransaction(ctx, s.pool, func(q *db.Queries) error {
		current, err := q.LockArtistImage(ctx, id)
		if err != nil {
			return api.OrNotFound(err, "artist")
		}
		if current.ImageEdited && slices.Contains(names, imageField) {
			if err := images.Discard(ctx, q, current.ImageKey); err != nil {
				return err
			}
			if err := q.ClearArtistImage(ctx, id); err != nil {
				return err
			}
		}
		if err := q.ResetArtistFields(ctx, db.ResetArtistFieldsParams{ID: id, Fields: names}); err != nil {
			return err
		}
		return queue.Clear(ctx, q, queue.ArtistDetails, id)
	})
	if err != nil {
		return nil, err
	}
	artist, err := s.view.Artist(ctx, s.queries, id)
	if err != nil {
		return nil, err
	}
	return &pb.ResetArtistFieldsResponse{Artist: artist}, nil
}

func artistFieldNames(fields []pb.ArtistField) ([]string, error) {
	if len(fields) == 0 {
		return nil, api.Invalid("fields", "must not be empty")
	}
	names := make([]string, 0, len(fields))
	for _, field := range fields {
		at := slices.IndexFunc(artistFields, func(known artistField) bool { return known.field == field })
		if at < 0 {
			return nil, api.Invalid("fields", "has an unknown field")
		}
		names = append(names, artistFields[at].name)
	}
	return names, nil
}
