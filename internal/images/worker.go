package images

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"time"

	metadatav1 "github.com/SSinghNet/music-contracts/gen/go/music/metadata/v1"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/SSinghNet/music-central/internal/api"
	"github.com/SSinghNet/music-central/internal/database"
	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/priority"
	"github.com/SSinghNet/music-central/internal/queue"
)

const (
	maxRetries       = 3
	fromCoverArchive = "cover_art_archive"
)

type Timing struct {
	Lookup time.Duration
	Retry  time.Duration
	Lease  time.Duration
	Idle   time.Duration
}

var DefaultTiming = Timing{Lookup: 30 * time.Second, Retry: 5 * time.Minute, Lease: 15 * time.Minute, Idle: 5 * time.Second}

type Worker struct {
	library  *Library
	metadata metadatav1.MetadataServiceClient
	timing   Timing
}

func NewWorker(library *Library, metadata metadatav1.MetadataServiceClient, timing Timing) *Worker {
	return &Worker{library: library, metadata: metadata, timing: timing}
}

func (w *Worker) Run(ctx context.Context) {
	pausedUntil := map[string]time.Time{}
	for ctx.Err() == nil {
		busy := false
		for _, step := range []struct {
			name string
			work func(context.Context) (bool, error)
		}{
			{"cover", w.FetchOneCover}, {"cover retry", w.RetryOneCover}, {"artist photo", w.FetchOneArtistImage}, {"small cover", w.ShrinkOneCover}, {"cleanup", w.library.deleteOneUnused},
		} {
			if time.Now().Before(pausedUntil[step.name]) {
				continue
			}
			worked, err := recoverStep(ctx, step.work)
			if err != nil && ctx.Err() == nil {
				log.Printf("images: %s: %v%s", step.name, err, api.Stack(err))
			}
			busy = busy || (worked && err == nil)
			var temporary *TemporaryError
			if errors.As(err, &temporary) {
				pausedUntil[step.name] = time.Now().Add(temporary.Pause)
			}
		}
		if !busy {
			wait(ctx, w.timing.Idle)
		}
	}
}

func recoverStep(ctx context.Context, work func(context.Context) (bool, error)) (worked bool, err error) {
	defer api.RecoverTo(&err)
	return work(ctx)
}

func (w *Worker) FetchOneCover(ctx context.Context) (bool, error) {
	id, err := w.library.queries.ClaimReleaseWithoutCover(ctx, w.timing.Lease.Seconds())
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	cause := w.copyCover(ctx, id)
	if cause == nil || isTemporary(ctx, cause) {
		return true, about("release", id, cause)
	}
	return true, database.InTransaction(ctx, w.library.pool, func(q *db.Queries) error {
		if _, err := q.LockRelease(ctx, id); errors.Is(err, pgx.ErrNoRows) {
			return nil
		} else if err != nil {
			return err
		}
		if err := q.CoverHandled(ctx, id); err != nil {
			return err
		}
		if covered, err := q.HasCover(ctx, id); err != nil || covered {
			return err
		}
		if err := q.SetCoverArtURL(ctx, db.SetCoverArtURLParams{ID: id}); err != nil {
			return err
		}
		if parked, err := q.HasMissingCoverItem(ctx, &id); err != nil || parked {
			return err
		}
		item := uuid.Must(uuid.NewV7())
		if err := q.ParkMissingCover(ctx, db.ParkMissingCoverParams{ID: item, ReleaseID: &id, DelaySeconds: w.timing.Retry.Seconds()}); err != nil {
			return err
		}
		return recordAttempt(ctx, q, item, cause)
	})
}

func (w *Worker) RetryOneCover(ctx context.Context) (bool, error) {
	item, err := w.library.queries.ClaimMissingCover(ctx, w.timing.Lease.Seconds())
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	cause := w.copyCover(ctx, *item.ReleaseID)
	if cause == nil || isTemporary(ctx, cause) {
		return true, about("release", *item.ReleaseID, cause)
	}
	return true, database.InTransaction(ctx, w.library.pool, func(q *db.Queries) error {
		if _, err := q.LockRelease(ctx, *item.ReleaseID); errors.Is(err, pgx.ErrNoRows) {
			return nil
		} else if err != nil {
			return err
		}
		_, err := q.FailClaimedItem(ctx, db.FailClaimedItemParams{
			ID: item.ID, ClaimedUntil: item.NextRetryAt, MaxRetries: maxRetries, DelaySeconds: w.timing.Retry.Seconds(),
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := q.SetCoverArtURL(ctx, db.SetCoverArtURLParams{ID: *item.ReleaseID}); err != nil {
			return err
		}
		return recordAttempt(ctx, q, item.ID, cause)
	})
}

func (w *Worker) copyCover(ctx context.Context, releaseID uuid.UUID) error {
	address, err := w.coverAddress(ctx, releaseID)
	if err != nil {
		return err
	}
	saved, err := w.library.SaveURL(ctx, Cover, address)
	if err != nil {
		return err
	}
	err = database.InTransaction(ctx, w.library.pool, func(q *db.Queries) error {
		if _, err := q.LockRelease(ctx, releaseID); err != nil {
			return err
		}
		copied, err := q.HasCoverFrom(ctx, db.HasCoverFromParams{ReleaseID: releaseID, Source: fromCoverArchive})
		if err != nil {
			return err
		}
		if !copied {
			if _, err := AddCover(ctx, q, releaseID, fromCoverArchive, saved, false); err != nil {
				return err
			}
		}
		return q.CoverHandled(ctx, releaseID)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return &TemporaryError{Cause: err}
	}
	return nil
}

func (w *Worker) coverAddress(ctx context.Context, releaseID uuid.UUID) (string, error) {
	source, err := w.library.queries.CoverSource(ctx, releaseID)
	if err != nil {
		return "", &TemporaryError{Cause: err}
	}
	if source.CoverArtUrl != "" {
		return source.CoverArtUrl, nil
	}
	request := &metadatav1.GetReleaseRequest{Id: source.ReleaseGroupID.String()}
	if source.EditionID != nil {
		request.EditionId = source.EditionID.String()
	}
	callCtx, cancel := context.WithTimeout(priority.Background(ctx), w.timing.Lookup)
	defer cancel()
	resp, err := w.metadata.GetRelease(callCtx, request)
	if code := status.Code(err); code == codes.NotFound || code == codes.InvalidArgument {
		return "", err
	}
	if err != nil {
		return "", &TemporaryError{Cause: err}
	}
	address := resp.GetRelease().GetCoverArtUrl()
	if address == "" {
		return "", errors.New("music-metadata has no cover address for this release")
	}
	if err := w.library.queries.SetCoverArtURL(ctx, db.SetCoverArtURLParams{ID: releaseID, CoverArtUrl: address}); err != nil {
		return "", &TemporaryError{Cause: err}
	}
	return address, nil
}

func (w *Worker) FetchOneArtistImage(ctx context.Context) (bool, error) {
	artist, err := w.library.queries.ClaimArtistWithoutImage(ctx, w.timing.Lease.Seconds())
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if artist.ImageAddressStale {
		current, err := w.refreshArtistImage(ctx, artist)
		if err != nil {
			return true, w.artistImageFailed(ctx, artist, err)
		}
		if current == "" {
			return true, nil
		}
		artist.ImageSourceUrl = current
	}
	saved, err := w.library.SaveURL(ctx, Artist, artist.ImageSourceUrl)
	if err != nil {
		return true, w.artistImageFailed(ctx, artist, err)
	}
	return true, database.InTransaction(ctx, w.library.pool, func(q *db.Queries) error {
		updated, err := q.SetArtistImage(ctx, db.SetArtistImageParams{ID: artist.ID, ImageKey: saved.Key, ImageSourceUrl: artist.ImageSourceUrl})
		if err != nil || updated == 0 {
			return err
		}
		if err := queue.Clear(ctx, q, queue.ArtistPhotos, artist.ID); err != nil {
			return err
		}
		return Use(ctx, q, saved.Key)
	})
}

func (w *Worker) artistImageFailed(ctx context.Context, artist db.ClaimArtistWithoutImageRow, cause error) error {
	if !isTemporary(ctx, cause) {
		cause = w.giveUp(ctx, queue.ArtistPhotos, artist.ID, cause, func(q *db.Queries) (int64, error) {
			return q.GiveUpArtistPhoto(ctx, db.GiveUpArtistPhotoParams{ID: artist.ID, ClaimedUntil: artist.ImageDueAt, ImageSourceUrl: artist.ImageSourceUrl})
		})
	}
	return about("artist", artist.ID, cause)
}

func (w *Worker) refreshArtistImage(ctx context.Context, artist db.ClaimArtistWithoutImageRow) (string, error) {
	callCtx, cancel := context.WithTimeout(priority.Background(ctx), w.timing.Lookup)
	defer cancel()
	resp, err := w.metadata.GetArtist(callCtx, &metadatav1.GetArtistRequest{Id: artist.MusicbrainzID.String()})
	if code := status.Code(err); code == codes.NotFound || code == codes.InvalidArgument {
		return "", err
	}
	if err != nil {
		return "", &TemporaryError{Cause: err}
	}
	found := resp.GetArtist()
	if found.GetImageUrl() == "" && slices.Contains(found.GetUnavailableSources(), metadatav1.Source_SOURCE_WIKIPEDIA) {
		return "", &TemporaryError{Cause: errors.New("music-metadata cannot tell the address of the photo now")}
	}
	credit := found.GetImageCredit()
	updated, err := w.library.queries.RefreshArtistImageSource(ctx, db.RefreshArtistImageSourceParams{
		ID: artist.ID, ClaimedUntil: artist.ImageDueAt, ImageSourceUrl: found.GetImageUrl(), ImageAuthor: credit.GetAuthor(), ImageLicense: credit.GetLicense(),
		ImageLicenseUrl: api.WebURLOrNone(credit.GetLicenseUrl()), ImagePageUrl: api.WebURLOrNone(credit.GetSourceUrl()),
	})
	if err != nil {
		return "", &TemporaryError{Cause: err}
	}
	if updated == 0 {
		return "", nil
	}
	return found.GetImageUrl(), nil
}

func (w *Worker) giveUp(ctx context.Context, name queue.Name, id uuid.UUID, cause error, stop func(*db.Queries) (int64, error)) error {
	return errors.Join(cause, database.InTransaction(ctx, w.library.pool, func(q *db.Queries) error {
		stopped, err := stop(q)
		if err != nil || stopped == 0 {
			return err
		}
		return queue.Fail(ctx, q, name, id, cause)
	}))
}

func (w *Worker) ShrinkOneCover(ctx context.Context) (bool, error) {
	cover, err := w.library.queries.ClaimCoverWithoutSmall(ctx, w.timing.Lease.Seconds())
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	key, err := w.library.saveSmall(ctx, cover.ObjectKey)
	if err != nil && isTemporary(ctx, err) {
		return true, about("cover", cover.ID, err)
	}
	if err != nil {
		return true, about("cover", cover.ID, w.giveUp(ctx, queue.SmallCovers, cover.ID, err, func(q *db.Queries) (int64, error) {
			return q.GiveUpSmallCover(ctx, db.GiveUpSmallCoverParams{ID: cover.ID, ClaimedUntil: cover.SmallDueAt})
		}))
	}
	return true, database.InTransaction(ctx, w.library.pool, func(q *db.Queries) error {
		if _, err := q.LockRelease(ctx, cover.ReleaseID); errors.Is(err, pgx.ErrNoRows) {
			return nil
		} else if err != nil {
			return err
		}
		if err := queue.Clear(ctx, q, queue.SmallCovers, cover.ID); err != nil {
			return err
		}
		if key == "" {
			return q.SmallCoverHandled(ctx, cover.ID)
		}
		updated, err := q.SetSmallCover(ctx, db.SetSmallCoverParams{ID: cover.ID, SmallKey: key})
		if err != nil || updated == 0 {
			return err
		}
		return Use(ctx, q, key)
	})
}

func SetArtistImageSource(ctx context.Context, q *db.Queries, id uuid.UUID, artist *metadatav1.Artist) error {
	current, err := q.LockArtistImage(ctx, id)
	if err != nil || current.ImageEdited || current.ImageSourceUrl == artist.GetImageUrl() {
		return err
	}
	if err := Discard(ctx, q, current.ImageKey); err != nil {
		return err
	}
	if err := queue.Clear(ctx, q, queue.ArtistPhotos, id); err != nil {
		return err
	}
	credit := artist.GetImageCredit()
	return q.ReplaceArtistImageSource(ctx, db.ReplaceArtistImageSourceParams{
		ID: id, ImageSourceUrl: artist.GetImageUrl(), ImageAuthor: credit.GetAuthor(), ImageLicense: credit.GetLicense(),
		ImageLicenseUrl: api.WebURLOrNone(credit.GetLicenseUrl()), ImagePageUrl: api.WebURLOrNone(credit.GetSourceUrl()),
	})
}

func recordAttempt(ctx context.Context, q *db.Queries, itemID uuid.UUID, cause error) error {
	return q.InsertPendingAttempt(ctx, db.InsertPendingAttemptParams{PendingItemID: itemID, AttemptedAt: time.Now(), Error: api.ErrorText(cause)})
}

func isTemporary(ctx context.Context, err error) bool {
	var temporary *TemporaryError
	return ctx.Err() != nil || errors.As(err, &temporary)
}

func about(what string, id uuid.UUID, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s %s: %w", what, id, err)
}

func wait(ctx context.Context, d time.Duration) {
	if d <= 0 {
		return
	}
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}
