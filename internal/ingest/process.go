package ingest

import (
	"context"
	"errors"
	"log"
	"strings"
	"time"

	centralv1 "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	metadatav1 "github.com/SSinghNet/music-contracts/gen/go/music/metadata/v1"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/SSinghNet/music-central/internal/database"
	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/resolve"
)

const (
	maxRetries         = 3
	pgDataException    = "22"
	awaitingScoreError = "the old review has no score"
)

var (
	errNoMatch     = errors.New("no match")
	errNoRecording = errors.New("the track match has no recording ID")
	errClaimLost   = errors.New("the item changed while it was being retried")
)

func (w *Worker) Consume(ctx context.Context, topic string, key, value []byte) error {
	m, err := decode(topic, string(key), value)
	if err != nil {
		return w.parkMalformed(ctx, topic, string(key), value, err)
	}
	seen, err := w.seen(ctx, m)
	if err != nil || seen {
		return err
	}
	save, err := w.resolve(ctx, m)
	if err == nil {
		err = database.InTransaction(ctx, w.pool, func(q *db.Queries) error {
			releaseID, err := save(ctx, q)
			if err != nil {
				return err
			}
			if m.needsScore() {
				return parkWithoutScore(ctx, q, m, releaseID)
			}
			return w.completer.attach(ctx, q, m, releaseID, nil)
		})
	}
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return w.park(ctx, m, err)
}

func (w *Worker) RetryOne(ctx context.Context) (bool, error) {
	item, err := w.queries.ClaimPendingItem(ctx, w.timing.Lease.Seconds())
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	m, err := decode(item.Topic, item.MessageKey, item.Payload)
	if err != nil {
		return true, w.failRetry(ctx, item, err, true)
	}
	if item.Kind == "review_without_score" {
		return true, w.failRetry(ctx, item, errors.New(awaitingScoreError), true)
	}
	save, err := w.resolve(ctx, m)
	if err == nil {
		err = database.InTransaction(ctx, w.pool, func(q *db.Queries) error {
			releaseID, err := save(ctx, q)
			if err != nil {
				return err
			}
			if _, err := q.LockClaimedItem(ctx, db.LockClaimedItemParams{ID: item.ID, ClaimedUntil: item.NextRetryAt}); errors.Is(err, pgx.ErrNoRows) {
				return errClaimLost
			} else if err != nil {
				return err
			}
			if !m.needsScore() {
				return w.completer.Complete(ctx, q, item.ID, releaseID, nil)
			}
			if err := addTags(ctx, q, releaseID, m.album.Tags); err != nil {
				return err
			}
			if err := q.AwaitScore(ctx, db.AwaitScoreParams{ID: item.ID, ReleaseID: &releaseID}); err != nil {
				return err
			}
			return recordAttempt(ctx, q, item.ID, errors.New(awaitingScoreError))
		})
	}
	if err == nil || errors.Is(err, errClaimLost) {
		return true, nil
	}
	if ctx.Err() != nil {
		return true, ctx.Err()
	}
	return true, w.failRetry(ctx, item, err, false)
}

func (w *Worker) failRetry(ctx context.Context, item db.ClaimPendingItemRow, cause error, giveUp bool) error {
	return database.InTransaction(ctx, w.pool, func(q *db.Queries) error {
		status, err := q.FailClaimedItem(ctx, db.FailClaimedItemParams{
			ID: item.ID, ClaimedUntil: item.NextRetryAt, GiveUp: giveUp, MaxRetries: maxRetries, DelaySeconds: w.timing.Retry.Seconds(),
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if status == "escalated" {
			log.Printf("ingest: escalated %s %s: %v", item.Topic, item.MessageKey, cause)
		}
		return recordAttempt(ctx, q, item.ID, cause)
	})
}

func (w *Worker) seen(ctx context.Context, m *message) (bool, error) {
	if m.album != nil {
		return w.queries.LegacyAlbumSeen(ctx, db.LegacyAlbumSeenParams{LegacyID: m.album.LegacyID, Topic: m.topic, MessageKey: m.key})
	}
	return w.queries.MentionSeen(ctx, db.MentionSeenParams{Topic: m.topic, MessageKey: m.key})
}

func (w *Worker) resolve(ctx context.Context, m *message) (resolve.Save, error) {
	if m.album != nil && m.album.Score != nil {
		if _, err := w.completer.reviewer(ctx, w.queries); err != nil {
			return nil, err
		}
	}
	matchCtx, cancelMatch := context.WithTimeout(ctx, w.timing.Call)
	defer cancelMatch()
	resp, err := w.metadata.MatchRelease(matchCtx, m.match)
	if err != nil {
		return nil, err
	}
	match := resp.GetMatch()
	if match == nil {
		return nil, errNoMatch
	}
	reference := &centralv1.MusicBrainzReference{ReleaseGroupId: match.GetRelease().GetId()}
	var editionNote string
	if m.match.GetKind() == metadatav1.ReleaseKind_RELEASE_KIND_TRACK {
		if match.GetRecordingId() == "" {
			return nil, errNoRecording
		}
		reference.RecordingId = match.GetRecordingId()
	} else if match.GetEditionId() != "" {
		reference.EditionId, editionNote = match.GetEditionId(), match.GetEditionNote()
	}
	fetchCtx, cancelFetch := context.WithTimeout(ctx, w.timing.Call)
	defer cancelFetch()
	return w.resolver.Fetch(fetchCtx, reference, editionNote)
}

func (w *Worker) park(ctx context.Context, m *message, cause error) error {
	log.Printf("ingest: %s %s is pending: %v", m.topic, m.key, cause)
	id := uuid.Must(uuid.NewV7())
	err := database.InTransaction(ctx, w.pool, func(q *db.Queries) error {
		created, err := q.ParkRetrying(ctx, db.ParkRetryingParams{
			ID: id, Topic: m.topic, MessageKey: m.key, Payload: m.payload, DelaySeconds: w.timing.Retry.Seconds(),
		})
		if err != nil || created == 0 {
			return err
		}
		return recordAttempt(ctx, q, id, cause)
	})
	if isDataException(err) {
		return w.parkMalformed(ctx, m.topic, m.key, m.payload, errors.Join(cause, err))
	}
	return err
}

func (w *Worker) parkMalformed(ctx context.Context, topic, key string, value []byte, cause error) error {
	log.Printf("ingest: %s %q is malformed: %v", topic, key, cause)
	id := uuid.Must(uuid.NewV7())
	var err error
	for _, payload := range storablePayloads(value) {
		err = database.InTransaction(ctx, w.pool, func(q *db.Queries) error {
			created, err := q.ParkMalformed(ctx, db.ParkMalformedParams{ID: id, Topic: topic, MessageKey: printable(key), Payload: payload})
			if err != nil || created == 0 {
				return err
			}
			return recordAttempt(ctx, q, id, cause)
		})
		if !isDataException(err) {
			return err
		}
	}
	return err
}

func parkWithoutScore(ctx context.Context, q *db.Queries, m *message, releaseID uuid.UUID) error {
	id := uuid.Must(uuid.NewV7())
	created, err := q.ParkWithoutScore(ctx, db.ParkWithoutScoreParams{ID: id, Topic: m.topic, MessageKey: m.key, Payload: m.payload, ReleaseID: &releaseID})
	if err != nil || created == 0 {
		return err
	}
	if err := addTags(ctx, q, releaseID, m.album.Tags); err != nil {
		return err
	}
	return recordAttempt(ctx, q, id, errors.New(awaitingScoreError))
}

func recordAttempt(ctx context.Context, q *db.Queries, itemID uuid.UUID, cause error) error {
	return q.InsertPendingAttempt(ctx, db.InsertPendingAttemptParams{PendingItemID: itemID, AttemptedAt: time.Now(), Error: printable(cause.Error())})
}

func isDataException(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && strings.HasPrefix(pgErr.Code, pgDataException)
}
