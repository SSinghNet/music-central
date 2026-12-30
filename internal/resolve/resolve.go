package resolve

import (
	"context"
	"errors"

	centralv1 "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	metadatav1 "github.com/SSinghNet/music-contracts/gen/go/music/metadata/v1"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/store"
)

type Save func(ctx context.Context, q *db.Queries) (uuid.UUID, error)

type Resolver struct {
	metadata metadatav1.MetadataServiceClient
}

func New(metadata metadatav1.MetadataServiceClient) *Resolver { return &Resolver{metadata: metadata} }

var ErrIncomplete = errors.New("a release group ID or a recording ID is required")

func (r *Resolver) Fetch(ctx context.Context, reference *centralv1.MusicBrainzReference, editionNote string) (Save, error) {
	if reference.GetRecordingId() != "" {
		return r.fetchTrack(ctx, reference)
	}
	if reference.GetReleaseGroupId() == "" {
		return nil, ErrIncomplete
	}
	resp, err := r.metadata.GetRelease(ctx, &metadatav1.GetReleaseRequest{Id: reference.GetReleaseGroupId(), EditionId: reference.GetEditionId()})
	if err != nil {
		return nil, err
	}
	edition := store.Edition{Note: editionNote}
	if reference.GetEditionId() != "" {
		edition.ID = resp.GetRelease().GetEdition().GetId()
	}
	return func(ctx context.Context, q *db.Queries) (uuid.UUID, error) {
		return store.SaveAlbum(ctx, q, resp.GetRelease(), edition)
	}, nil
}

func Saved(ctx context.Context, q *db.Queries, reference *centralv1.MusicBrainzReference) (Save, error) {
	_, err := store.SavedRelease(ctx, q, reference)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context, q *db.Queries) (uuid.UUID, error) {
		id, err := store.SavedRelease(ctx, q, reference)
		if errors.Is(err, pgx.ErrNoRows) {
			return uuid.Nil, ErrReleaseGone
		}
		return id, err
	}, nil
}

func (r *Resolver) fetchTrack(ctx context.Context, reference *centralv1.MusicBrainzReference) (Save, error) {
	resp, err := r.metadata.GetTrack(ctx, &metadatav1.GetTrackRequest{Id: reference.GetRecordingId()})
	if err != nil {
		return nil, err
	}
	groupID := reference.GetReleaseGroupId()
	if groupID == "" {
		if len(resp.GetRecording().GetReleases()) == 0 {
			return nil, ErrIncomplete
		}
		groupID = resp.GetRecording().GetReleases()[0].GetId()
	}
	return func(ctx context.Context, q *db.Queries) (uuid.UUID, error) {
		return store.SaveTrack(ctx, q, resp.GetRecording(), groupID)
	}, nil
}
