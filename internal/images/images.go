package images

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/SSinghNet/music-central/internal/api"
	"github.com/SSinghNet/music-central/internal/database"
	"github.com/SSinghNet/music-central/internal/database/db"
)

type Kind string

const (
	Cover   Kind = "covers"
	Artist  Kind = "artists"
	Picture Kind = "pictures"

	uploadLifetime = 15 * time.Minute
	unusedLifetime = time.Hour

	smallCoverPause = time.Minute
)

var (
	errNoUpload = errors.New("nothing was uploaded with this ID, or it has expired")
	errCleaned  = errors.New("the image was removed before it was used")
)

type Library struct {
	pool    *database.Pool
	queries *db.Queries
	storage *Storage
	fetcher *Fetcher
	turns   *api.Turns[uuid.UUID]
}

func NewLibrary(pool *database.Pool, storage *Storage, fetcher *Fetcher) *Library {
	return &Library{pool: pool, queries: db.New(pool), storage: storage, fetcher: fetcher, turns: api.NewTurns[uuid.UUID](1, api.Unlimited, api.Unlimited)}
}

type Upload struct {
	ID        uuid.UUID
	URL       string
	Headers   map[string]string
	ExpiresAt time.Time
}

func (l *Library) CreateUpload(ctx context.Context, userID uuid.UUID, contentType string, size int64) (Upload, error) {
	id := uuid.New()
	key := uploadKey(userID, id)
	expires := time.Now().Add(uploadLifetime)
	if err := l.queries.PutUnusedImage(ctx, db.PutUnusedImageParams{ObjectKey: key, DelaySeconds: (uploadLifetime + unusedLifetime).Seconds()}); err != nil {
		return Upload{}, err
	}
	address, headers, err := l.storage.uploadURL(ctx, key, contentType, size, uploadLifetime)
	return Upload{ID: id, URL: address, Headers: headers, ExpiresAt: expires}, err
}

type Stored struct{ Key, SmallKey string }

func (l *Library) SaveUpload(ctx context.Context, kind Kind, userID, uploadID uuid.UUID) (Stored, error) {
	return l.inTurn(ctx, userID, func() (Stored, error) {
		return l.save(ctx, kind, func() ([]byte, error) { return l.readUpload(ctx, uploadKey(userID, uploadID)) })
	})
}

func (l *Library) SaveURLFor(ctx context.Context, kind Kind, userID uuid.UUID, address string) (Stored, error) {
	return l.inTurn(ctx, userID, func() (Stored, error) { return l.SaveURL(ctx, kind, address) })
}

func (l *Library) inTurn(ctx context.Context, userID uuid.UUID, save func() (Stored, error)) (Stored, error) {
	release, err := l.turns.Take(ctx, userID)
	if err != nil {
		return Stored{}, &TemporaryError{Cause: err}
	}
	defer release()
	return save()
}

func (l *Library) readUpload(ctx context.Context, key string) ([]byte, error) {
	data, err := l.storage.get(ctx, key)
	switch {
	case errors.Is(err, ErrNoObject):
		return nil, &RejectedError{errNoUpload}
	case errors.Is(err, ErrTooLarge):
		return nil, &RejectedError{err}
	}
	return data, err
}

func (l *Library) saveSmall(ctx context.Context, fullKey string) (string, error) {
	data, err := l.storage.get(ctx, fullKey)
	if errors.Is(err, ErrNoObject) || errors.Is(err, ErrTooLarge) {
		return "", &RejectedError{err}
	}
	if err != nil {
		return "", &TemporaryError{Cause: err, Pause: smallCoverPause}
	}
	small, err := whenFree(ctx, func() ([]byte, error) { return convertToSmall(ctx, data) })
	if err != nil {
		return "", err
	}
	key, err := l.storeIfAny(ctx, Cover, small)
	if err != nil {
		return "", &TemporaryError{Cause: err, Pause: smallCoverPause}
	}
	return key, nil
}

func (l *Library) SaveURL(ctx context.Context, kind Kind, address string) (Stored, error) {
	data, err := l.fetcher.fetch(ctx, address)
	var temporary *TemporaryError
	if errors.As(err, &temporary) {
		return Stored{}, err
	}
	if err != nil {
		return Stored{}, &RejectedError{err}
	}
	return l.save(ctx, kind, func() ([]byte, error) { return data, nil })
}

type RejectedError struct{ Cause error }

func (e *RejectedError) Error() string { return e.Cause.Error() }
func (e *RejectedError) Unwrap() error { return e.Cause }

func (l *Library) save(ctx context.Context, kind Kind, read func() ([]byte, error)) (Stored, error) {
	converted, err := whenFree(ctx, func() (pictures, error) {
		data, err := read()
		if err != nil {
			return pictures{}, err
		}
		return convert(ctx, data, kind == Cover)
	})
	var rejected *RejectedError
	if errors.As(err, &rejected) {
		return Stored{}, err
	}
	if err != nil {
		return Stored{}, &TemporaryError{Cause: err}
	}
	var saved Stored
	if saved.Key, err = l.store(ctx, kind, converted.full); err != nil {
		return Stored{}, err
	}
	saved.SmallKey, err = l.storeIfAny(ctx, kind, converted.small)
	return saved, err
}

func (l *Library) storeIfAny(ctx context.Context, kind Kind, picture []byte) (string, error) {
	if len(picture) == 0 {
		return "", nil
	}
	return l.store(ctx, kind, picture)
}

func (l *Library) store(ctx context.Context, kind Kind, picture []byte) (string, error) {
	key := publicPrefix + string(kind) + "/" + uuid.NewString() + ".jpg"
	if err := l.queries.PutUnusedImage(ctx, db.PutUnusedImageParams{ObjectKey: key, DelaySeconds: unusedLifetime.Seconds()}); err != nil {
		return "", &TemporaryError{Cause: err}
	}
	if err := l.storage.put(ctx, key, picture); err != nil {
		return "", &TemporaryError{Cause: err}
	}
	return key, nil
}

func Use(ctx context.Context, q *db.Queries, key string) error {
	used, err := q.UseImage(ctx, key)
	if err == nil && used == 0 {
		return errCleaned
	}
	return err
}

func Discard(ctx context.Context, q *db.Queries, key string) error {
	if key == "" {
		return nil
	}
	return q.PutUnusedImage(ctx, db.PutUnusedImageParams{ObjectKey: key})
}

func AddCover(ctx context.Context, q *db.Queries, releaseID uuid.UUID, source string, cover Stored, show bool) (uuid.UUID, error) {
	id := uuid.Must(uuid.NewV7())
	if err := Use(ctx, q, cover.Key); err != nil {
		return id, err
	}
	if cover.SmallKey != "" {
		if err := Use(ctx, q, cover.SmallKey); err != nil {
			return id, err
		}
	}
	if err := q.InsertCover(ctx, db.InsertCoverParams{ID: id, ReleaseID: releaseID, Source: source, ObjectKey: cover.Key, SmallKey: cover.SmallKey}); err != nil {
		return id, err
	}
	if show {
		if err := q.HideCovers(ctx, releaseID); err != nil {
			return id, err
		}
		if _, err := q.ShowCover(ctx, db.ShowCoverParams{ID: id, ReleaseID: releaseID}); err != nil {
			return id, err
		}
	}
	if err := q.ShowNewestCoverIfNone(ctx, releaseID); err != nil {
		return id, err
	}
	return id, q.ResolveMissingCover(ctx, &releaseID)
}

func (l *Library) deleteOneUnused(ctx context.Context) (bool, error) {
	found := false
	var failure error
	err := database.InTransaction(ctx, l.pool, func(q *db.Queries) error {
		key, err := q.LockDueUnusedImage(ctx)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		found = true
		if failure = l.storage.delete(ctx, key); failure != nil {
			return q.DelayUnusedImage(ctx, db.DelayUnusedImageParams{ObjectKey: key, DelaySeconds: unusedLifetime.Seconds()})
		}
		_, err = q.UseImage(ctx, key)
		return err
	})
	return found, errors.Join(failure, err)
}

func uploadKey(userID, uploadID uuid.UUID) string {
	return uploadPrefix + userID.String() + "/" + uploadID.String()
}
