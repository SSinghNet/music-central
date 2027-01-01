package ingest

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/SSinghNet/music-central/internal/api"
	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/store"
)

type Completer struct {
	LegacyReviewer string
}

func (c Completer) Complete(ctx context.Context, q *db.Queries, pendingItemID, releaseID uuid.UUID, score *int32) error {
	item, err := q.LockItemToComplete(ctx, pendingItemID)
	if err != nil {
		return api.OrNotFound(err, "pending item")
	}
	if item.Status == "resolved" {
		if item.ReleaseID != nil && *item.ReleaseID == releaseID {
			return nil
		}
		return status.Error(codes.FailedPrecondition, "the pending item is already resolved to another release")
	}
	if item.Kind == "missing_cover" {
		return status.Error(codes.FailedPrecondition, "a missing cover is not resolved by choosing a release")
	}
	m, err := decode(item.Topic, item.MessageKey, item.Payload)
	if err != nil {
		return status.Errorf(codes.FailedPrecondition, "the original message is malformed: %v", err)
	}
	if err := c.attach(ctx, q, m, releaseID, score); err != nil {
		return err
	}
	return q.MarkItemCompleted(ctx, db.MarkItemCompletedParams{ID: pendingItemID, ReleaseID: &releaseID})
}

func (c Completer) attach(ctx context.Context, q *db.Queries, m *message, releaseID uuid.UUID, score *int32) error {
	if m.album != nil {
		return c.attachAlbum(ctx, q, m, releaseID, score)
	}
	return q.InsertNewMusic(ctx, db.InsertNewMusicParams{
		ID: uuid.Must(uuid.NewV7()), EventID: m.mention.ID, ReleaseID: releaseID, Source: m.mention.Source,
		Link: m.mention.Link, PublishDate: m.mention.PublishDate, SpecialLabel: m.mention.Special,
	})
}

func (c Completer) attachAlbum(ctx context.Context, q *db.Queries, m *message, releaseID uuid.UUID, score *int32) error {
	if m.album.Score != nil {
		score = m.album.Score
	}
	if score == nil && m.needsScore() {
		return api.Invalid("score", "is required, because the old review has no score")
	}
	if score != nil && (*score < 0 || *score > 100) {
		return api.Invalid("score", "must be from 0 to 100")
	}
	created, err := q.InsertLegacyAlbum(ctx, db.InsertLegacyAlbumParams{LegacyID: m.album.LegacyID, ReleaseID: &releaseID})
	if err != nil || created == 0 {
		return err
	}
	if err := addTags(ctx, q, releaseID, m.album.Tags); err != nil {
		return err
	}
	if score == nil {
		return nil
	}
	reviewer, err := c.reviewer(ctx, q)
	if err != nil {
		return err
	}
	created, err = q.InsertLegacyReview(ctx, db.InsertLegacyReviewParams{
		ID: uuid.Must(uuid.NewV7()), UserID: reviewer, ReleaseID: releaseID, Score: *score, TextMarkdown: m.album.Review,
		CreatedAt: m.album.CreatedAt, UpdatedAt: m.album.UpdatedAt,
	})
	if err != nil || created > 0 {
		return err
	}
	same, err := q.SameReviewExists(ctx, db.SameReviewExistsParams{UserID: reviewer, ReleaseID: releaseID, Score: *score, TextMarkdown: m.album.Review})
	if err == nil && !same {
		return status.Errorf(codes.FailedPrecondition, "%s already has a different review of this release", c.LegacyReviewer)
	}
	return err
}

func (c Completer) reviewer(ctx context.Context, q *db.Queries) (uuid.UUID, error) {
	if c.LegacyReviewer == "" {
		return uuid.Nil, status.Error(codes.FailedPrecondition, "LEGACY_REVIEWER is not set, so the review has no owner")
	}
	id, err := q.UserIDByUsername(ctx, c.LegacyReviewer)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, status.Errorf(codes.FailedPrecondition, "LEGACY_REVIEWER is %q, but there is no such user", c.LegacyReviewer)
	}
	return id, err
}

func addTags(ctx context.Context, q *db.Queries, releaseID uuid.UUID, names []string) error {
	for _, name := range names {
		if name = strings.TrimSpace(name); name == "" {
			continue
		}
		tagID, err := store.ImportedTag(ctx, q, name)
		if err != nil {
			return err
		}
		if tagID == nil {
			continue
		}
		if err := q.PutManualReleaseTag(ctx, db.PutManualReleaseTagParams{ReleaseID: releaseID, TagID: *tagID}); err != nil {
			return err
		}
	}
	return nil
}
