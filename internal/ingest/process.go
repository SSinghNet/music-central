package ingest

import (
	"context"
	"errors"
	"io"
	"log"
	"net"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/SSinghNet/music-central/internal/api"
	"github.com/SSinghNet/music-central/internal/database"
	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/priority"
	"github.com/SSinghNet/music-central/internal/resolve"
)

const (
	maxRetries         = 3
	keptAttempts       = 100
	pgDataException    = "22"
	pgConnectionError  = "08"
	pgAdminShutdown    = "57P01"
	pgCrashShutdown    = "57P02"
	pgCannotConnectNow = "57P03"
	pgTooManyClients   = "53300"
	pgDiskFull         = "53100"
	pgSerialization    = "40001"
	pgDeadlock         = "40P01"
	awaitingScoreError = "the old review has no score"
)

var (
	errClaimLost = errors.New("the item changed while it was being retried")
)

func (w *Worker) Consume(ctx context.Context, topic string, key, value []byte) (err error) {
	defer api.RecoverTo(&err)
	if topic == TopicScrapeJobs {
		return w.recordScrapeJob(ctx, string(key), value)
	}
	m, err := w.decodeSafely(topic, string(key), value)
	if err != nil {
		return w.parkMalformed(ctx, topic, string(key), value, err)
	}
	seen, err := w.seen(ctx, m)
	if err != nil || seen {
		return err
	}
	save, err := w.resolve(ctx, m)
	if err == nil {
		err = w.inOwnTransaction(ctx, func(q *db.Queries) error {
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
	m, err := w.decodeSafely(item.Topic, item.MessageKey, item.Payload)
	if err != nil {
		return true, w.failRetry(ctx, item, err, true)
	}
	if item.Kind == "review_without_score" {
		return true, w.failRetry(ctx, item, errors.New(awaitingScoreError), true)
	}
	save, err := w.resolve(ctx, m)
	if err == nil {
		err = fromDatabase(w.inOwnTransaction(ctx, func(q *db.Queries) error {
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
		}))
	}
	if err == nil || errors.Is(err, errClaimLost) {
		return true, nil
	}
	if ctx.Err() != nil {
		return true, ctx.Err()
	}
	if resolve.IsOutage(err) || isDatabaseOutage(err) {
		return true, w.postpone(ctx, item, err)
	}
	return true, w.failRetry(ctx, item, err, false)
}

func (w *Worker) decodeSafely(topic, key string, payload []byte) (m *message, err error) {
	defer api.RecoverTo(&err)
	return w.decode(topic, key, payload)
}

func (w *Worker) inOwnTransaction(ctx context.Context, work func(*db.Queries) error) (err error) {
	defer api.RecoverTo(&err)
	return database.InTransaction(ctx, w.pool, work)
}

func (w *Worker) postpone(ctx context.Context, item db.ClaimPendingItemRow, cause error) error {
	return database.InTransaction(ctx, w.pool, func(q *db.Queries) error {
		postponed, err := q.PostponeClaimedItem(ctx, db.PostponeClaimedItemParams{
			ID: item.ID, ClaimedUntil: item.NextRetryAt, DelaySeconds: w.timing.Retry.Seconds(),
		})
		if err != nil || postponed == 0 {
			return err
		}
		if err := q.InsertPendingAttemptUnlessRepeated(ctx, db.InsertPendingAttemptUnlessRepeatedParams{
			PendingItemID: item.ID, AttemptedAt: time.Now(), Error: api.ErrorText(cause),
		}); err != nil {
			return err
		}
		return q.DeleteOldPendingAttempts(ctx, db.DeleteOldPendingAttemptsParams{PendingItemID: item.ID, Kept: keptAttempts})
	})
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
			log.Printf("ingest: escalated %s %q: %v%s", item.Topic, item.MessageKey, cause, api.Stack(cause))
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

func (w *Worker) resolve(ctx context.Context, m *message) (save resolve.Save, err error) {
	defer api.RecoverTo(&err)
	if m.album != nil && m.album.Score != nil {
		if _, err := w.completer.reviewer(ctx, w.queries); err != nil {
			return nil, fromDatabase(err)
		}
	}
	ctx = priority.Background(ctx)
	matchCtx, cancelMatch := context.WithTimeout(ctx, w.timing.Call)
	defer cancelMatch()
	resp, err := w.metadata.MatchRelease(matchCtx, m.match)
	if err != nil {
		return nil, err
	}
	reference, editionNote, err := resolve.Reference(resp.GetMatch(), m.match.GetKind())
	if err != nil {
		return nil, err
	}
	if saved, err := resolve.Saved(ctx, w.queries, reference); saved != nil || err != nil {
		return saved, fromDatabase(err)
	}
	fetchCtx, cancelFetch := context.WithTimeout(ctx, w.timing.Call)
	defer cancelFetch()
	return w.resolver.Fetch(fetchCtx, reference, editionNote)
}

func (w *Worker) park(ctx context.Context, m *message, cause error) error {
	log.Printf("ingest: %s %q is pending: %v%s", m.topic, m.key, cause, api.Stack(cause))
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
	log.Printf("ingest: %s %q is malformed: %v%s", topic, key, cause, api.Stack(cause))
	id := uuid.Must(uuid.NewV7())
	var err error
	for _, payload := range storablePayloads(value) {
		err = database.InTransaction(ctx, w.pool, func(q *db.Queries) error {
			created, err := q.ParkMalformed(ctx, db.ParkMalformedParams{ID: id, Topic: topic, MessageKey: api.Printable(key), Payload: payload})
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
	return q.InsertPendingAttempt(ctx, db.InsertPendingAttemptParams{PendingItemID: itemID, AttemptedAt: time.Now(), Error: api.ErrorText(cause)})
}

func isDataException(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && strings.HasPrefix(pgErr.Code, pgDataException)
}

type databaseError struct{ error }

func (e databaseError) Unwrap() error { return e.error }

func fromDatabase(err error) error {
	if err == nil {
		return nil
	}
	return databaseError{err}
}

func isDatabaseOutage(err error) bool {
	var failure databaseError
	if !errors.As(err, &failure) {
		return false
	}
	var connectErr *pgconn.ConnectError
	var networkErr net.Error
	if errors.As(failure, &connectErr) || errors.As(failure, &networkErr) || errors.Is(failure, io.ErrUnexpectedEOF) {
		return true
	}
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return false
	}
	switch pgErr.Code {
	case pgAdminShutdown, pgCrashShutdown, pgCannotConnectNow, pgTooManyClients, pgDiskFull, pgSerialization, pgDeadlock:
		return true
	default:
		return strings.HasPrefix(pgErr.Code, pgConnectionError)
	}
}
