package ingest

import (
	"context"
	"errors"
	"fmt"

	metadatav1 "github.com/SSinghNet/music-contracts/gen/go/music/metadata/v1"
	"github.com/jackc/pgx/v5"

	"github.com/SSinghNet/music-central/internal/database"
	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/priority"
	"github.com/SSinghNet/music-central/internal/queue"
	"github.com/SSinghNet/music-central/internal/store"
)

func (w *Worker) LabelOneRelease(ctx context.Context) (bool, error) {
	due, err := w.queries.ClaimReleaseWithoutRecordLabels(ctx, w.timing.ArtistRetry.Seconds())
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	request := &metadatav1.GetReleaseRequest{Id: due.ReleaseGroupID.String()}
	if due.EditionID != nil {
		request.EditionId = due.EditionID.String()
	}
	callCtx, cancel := context.WithTimeout(priority.Background(ctx), w.timing.Call)
	defer cancel()
	resp, err := w.metadata.GetRelease(callCtx, request)
	if err == nil {
		err = database.InTransaction(ctx, w.pool, func(q *db.Queries) error {
			id, err := q.LockReleaseForRecordLabels(ctx, due.ID)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			return store.SaveRecordLabels(ctx, q, id, resp.GetRelease().GetEdition().GetLabels())
		})
	}
	if err != nil {
		err = w.giveUp(ctx, queue.ReleaseLabels, due.ID, err, func(q *db.Queries) (int64, error) {
			return q.GiveUpReleaseLabels(ctx, db.GiveUpReleaseLabelsParams{ID: due.ID, ClaimedUntil: due.RecordLabelsDueAt})
		})
		return true, fmt.Errorf("%s: %w", due.Title, err)
	}
	return true, nil
}

func (w *Worker) DescribeOneRecordLabel(ctx context.Context) (bool, error) {
	due, err := w.queries.ClaimRecordLabelWithoutDetails(ctx, w.timing.ArtistRetry.Seconds())
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	callCtx, cancel := context.WithTimeout(priority.Background(ctx), w.timing.Call)
	defer cancel()
	resp, err := w.metadata.GetLabel(callCtx, &metadatav1.GetLabelRequest{Id: due.MusicbrainzID.String()})
	if err == nil {
		err = database.InTransaction(ctx, w.pool, func(q *db.Queries) error {
			return store.SaveRecordLabelDetails(ctx, q, due.ID, *due.MusicbrainzID, resp.GetLabel())
		})
	}
	if err != nil {
		err = w.giveUp(ctx, queue.LabelDetails, due.ID, err, func(q *db.Queries) (int64, error) {
			return q.GiveUpLabelDetails(ctx, db.GiveUpLabelDetailsParams{ID: due.ID, ClaimedUntil: due.DetailsDueAt, MusicbrainzID: due.MusicbrainzID})
		})
		return true, fmt.Errorf("%s: %w", due.Name, err)
	}
	return true, nil
}
