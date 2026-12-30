package ingest

import (
	"context"
	"errors"
	"fmt"
	"slices"

	metadatav1 "github.com/SSinghNet/music-contracts/gen/go/music/metadata/v1"
	"github.com/jackc/pgx/v5"

	"github.com/SSinghNet/music-central/internal/database"
	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/priority"
	"github.com/SSinghNet/music-central/internal/queue"
	"github.com/SSinghNet/music-central/internal/store"
)

const frequentTries = 5

func (w *Worker) CompleteOneRelease(ctx context.Context) (bool, error) {
	due, err := w.queries.ClaimIncompleteRelease(ctx, db.ClaimIncompleteReleaseParams{
		FrequentTries: frequentTries, RetrySeconds: w.timing.ArtistRetry.Seconds(), LateRetrySeconds: w.timing.LateRetry.Seconds(),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	editionID := ""
	if due.EditionID != nil {
		editionID = due.EditionID.String()
	}
	callCtx, cancel := context.WithTimeout(priority.Background(ctx), w.timing.Call)
	defer cancel()
	resp, err := w.metadata.GetRelease(callCtx, &metadatav1.GetReleaseRequest{Id: due.ReleaseGroupID.String(), EditionId: editionID})
	if err == nil {
		err = w.fillMissingFields(ctx, due, resp.GetRelease(), editionID)
	}
	if err != nil {
		err = w.giveUp(ctx, queue.ReleaseDetails, due.ID, err, func(q *db.Queries) (int64, error) {
			return q.GiveUpReleaseDetails(ctx, db.GiveUpReleaseDetailsParams{ID: due.ID, ClaimedUntil: due.DetailsDueAt})
		})
		return true, fmt.Errorf("%s: %w", due.Title, err)
	}
	return true, nil
}

func (w *Worker) fillMissingFields(ctx context.Context, due db.ClaimIncompleteReleaseRow, release *metadatav1.Release, editionID string) error {
	metadata, err := store.AlbumMetadata(release, editionID)
	if err != nil {
		return err
	}
	return database.InTransaction(ctx, w.pool, func(q *db.Queries) error {
		missing, err := q.LockMissingFields(ctx, due.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		available := slices.DeleteFunc(missing, func(field string) bool { return !slices.Contains(metadata.Fields, field) })
		if len(available) == 0 {
			return nil
		}
		return metadata.Apply(ctx, q, due.ID, available)
	})
}
