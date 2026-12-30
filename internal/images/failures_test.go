package images_test

import (
	"context"
	"net/http"
	"testing"

	metadatav1 "github.com/SSinghNet/music-contracts/gen/go/music/metadata/v1"
	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/SSinghNet/music-central/internal/database/databasetest"
	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/images"
	"github.com/SSinghNet/music-central/internal/queue"
)

func (h *harness) fails(work func(context.Context) (bool, error)) {
	h.t.Helper()
	if worked, err := work(h.t.Context()); !worked || err == nil {
		h.t.Fatalf("worked = %v, %v, want a failure", worked, err)
	}
}

func (h *harness) failures(want ...queue.Name) {
	h.t.Helper()
	got := databasetest.QueueFailures(h.t, h.pool)
	for _, name := range want {
		if got[string(name)] == "" {
			h.t.Errorf("no failure in %s: %v", name, got)
		}
	}
	if len(got) != len(want) {
		h.t.Errorf("failures = %v, want %v", got, want)
	}
}

func (h *harness) retry(name queue.Name, want int64) {
	h.t.Helper()
	h.change(func(ctx context.Context, q *db.Queries) error {
		retried, err := queue.Retry(ctx, q, name, nil, true)
		if retried != want {
			h.t.Errorf("retried %d in %s, want %d", retried, name, want)
		}
		return err
	})
}

func (h *harness) artistWithPhoto(address string) uuid.UUID {
	h.t.Helper()
	var id uuid.UUID
	h.metadata.artist = &metadatav1.Artist{ImageUrl: address}
	h.change(func(ctx context.Context, q *db.Queries) (err error) {
		if id, err = q.UpsertArtist(ctx, db.UpsertArtistParams{ID: uuid.New(), MusicbrainzID: uuid.New(), Name: "Artist"}); err != nil {
			return err
		}
		return images.SetArtistImageSource(ctx, q, id, &metadatav1.Artist{ImageUrl: address})
	})
	return id
}

func TestAFailedPhotoIsKeptAndCanBeRetried(t *testing.T) {
	h := start(t)
	id := h.artistWithPhoto(h.coverURL)
	h.answer.Store(http.StatusServiceUnavailable)
	h.fails(h.FetchOneArtistImage)
	h.failures()
	h.answer.Store(http.StatusNotFound)
	h.fails(h.FetchOneArtistImage)
	h.failures(queue.ArtistPhotos)
	h.step(h.FetchOneArtistImage, false)

	h.answer.Store(http.StatusOK)
	h.retry(queue.ArtistPhotos, 1)
	h.failures()
	h.step(h.FetchOneArtistImage, true)
	h.failures()
	if artist, err := h.view.Artist(t.Context(), h.queries, id); err != nil || artist.GetImageUrl() == "" {
		t.Errorf("artist = %v, %v", artist, err)
	}
	h.retry(queue.ArtistPhotos, 0)
}

func TestANewAddressReplacesAFailedPhoto(t *testing.T) {
	h := start(t)
	id := h.artistWithPhoto(h.coverURL)
	h.answer.Store(http.StatusNotFound)
	h.fails(h.FetchOneArtistImage)
	h.failures(queue.ArtistPhotos)
	h.change(func(ctx context.Context, q *db.Queries) error {
		return images.SetArtistImageSource(ctx, q, id, &metadatav1.Artist{ImageUrl: h.coverURL + "/new"})
	})
	h.failures()
	h.answer.Store(http.StatusOK)
	h.step(h.FetchOneArtistImage, true)
}

func TestAFailedSmallCoverIsKeptUntilTheCoverIsGone(t *testing.T) {
	h := start(t)
	h.coverFromBefore()
	databasetest.LoseCoverObjects(t, h.pool)
	h.fails(h.ShrinkOneCover)
	h.failures(queue.SmallCovers)
	h.retry(queue.SmallCovers, 1)
	h.fails(h.ShrinkOneCover)
	h.failures(queue.SmallCovers)
	databasetest.DeleteReleases(t, h.pool)
	h.failures()
}

func TestAFailedCoverAsksForItsAddressAgain(t *testing.T) {
	h := start(t)
	id := h.album(h.coverURL + "/dead")
	h.answer.Store(http.StatusServiceUnavailable)
	h.fails(h.FetchOneCover)
	if len(h.metadata.requests) != 0 {
		t.Error("an outage forgot the address")
	}
	h.answer.Store(http.StatusNotFound)
	h.step(h.FetchOneCover, true)
	for lookups := 1; lookups <= 3; lookups++ {
		h.step(h.RetryOneCover, true)
		if len(h.metadata.requests) != lookups {
			t.Errorf("lookups = %d, want %d", len(h.metadata.requests), lookups)
		}
	}
	h.step(h.RetryOneCover, false)
	h.answer.Store(http.StatusOK)
	h.retry(queue.Covers, 1)
	h.step(h.RetryOneCover, true)
	if h.shownCover(id) == "" || len(h.metadata.requests) != 4 {
		t.Errorf("cover = %q after %d lookups", h.shownCover(id), len(h.metadata.requests))
	}
}

func (h *harness) startWithFailedPhoto() uuid.UUID {
	h.t.Helper()
	id := h.artistWithPhoto(h.coverURL + "/dead")
	h.answer.Store(http.StatusNotFound)
	h.fails(h.FetchOneArtistImage)
	h.photoIs("failed")
	h.retry(queue.ArtistPhotos, 1)
	h.photoIs("due")
	h.requested.Store(0)
	return id
}

func (h *harness) photoIs(want string) {
	h.t.Helper()
	states := map[string]int32{}
	rows, err := h.queries.BackgroundQueues(h.t.Context())
	if err != nil {
		h.t.Fatal(err)
	}
	for _, row := range rows {
		if row.Queue == string(queue.ArtistPhotos) {
			states["done"], states["due"] = row.Done, row.Waiting+row.Retrying
		}
	}
	failures, err := h.queries.CountQueueFailures(h.t.Context())
	if err != nil {
		h.t.Fatal(err)
	}
	for _, row := range failures {
		if row.Queue == string(queue.ArtistPhotos) {
			states["failed"] = row.Failed
		}
	}
	for _, state := range []string{"done", "due", "failed"} {
		if expected := map[bool]int32{true: 1}[state == want]; states[state] != expected {
			h.t.Errorf("photo states = %v, want only %q", states, want)
			return
		}
	}
}

func (h *harness) photoSource(id uuid.UUID) (address string) {
	h.t.Helper()
	h.change(func(ctx context.Context, q *db.Queries) error {
		image, err := q.LockArtistImage(ctx, id)
		address = image.ImageSourceUrl
		return err
	})
	return address
}

func TestARetriedPhotoUsesItsNewAddress(t *testing.T) {
	h := start(t)
	id := h.startWithFailedPhoto()
	h.metadata.artist = &metadatav1.Artist{ImageUrl: h.coverURL + "/moved", ImageCredit: &metadatav1.ImageCredit{Author: "Someone"}}
	h.answer.Store(http.StatusOK)
	h.step(h.FetchOneArtistImage, true)
	h.photoIs("done")
	if got := h.photoSource(id); got != h.coverURL+"/moved" || h.requested.Load() != 1 || len(h.metadata.artists) != 1 {
		t.Errorf("fetched %s, %d times, after %d lookups", got, h.requested.Load(), len(h.metadata.artists))
	}
	if artist, err := h.view.Artist(t.Context(), h.queries, id); err != nil || artist.GetImageUrl() == "" || artist.GetImageCredit().GetAuthor() != "Someone" {
		t.Errorf("artist = %v, %v", artist, err)
	}
	if len(h.metadata.priority) != 1 || h.metadata.priority[0] != "background" {
		t.Errorf("priority = %v", h.metadata.priority)
	}
}

func TestARetriedPhotoWithTheSameAddressIsTriedOnce(t *testing.T) {
	h := start(t)
	id := h.startWithFailedPhoto()
	h.fails(h.FetchOneArtistImage)
	h.photoIs("failed")
	h.step(h.FetchOneArtistImage, false)
	if h.requested.Load() != 1 || len(h.metadata.artists) != 1 || h.photoSource(id) != h.coverURL+"/dead" {
		t.Errorf("fetched %d times after %d lookups", h.requested.Load(), len(h.metadata.artists))
	}
}

func TestARetriedPhotoThatIsGoneIsNoFailure(t *testing.T) {
	h := start(t)
	id := h.startWithFailedPhoto()
	h.metadata.artist = &metadatav1.Artist{}
	h.step(h.FetchOneArtistImage, true)
	h.step(h.FetchOneArtistImage, false)
	h.photoIs("")
	h.failures()
	if got := h.photoSource(id); got != "" || h.requested.Load() != 0 {
		t.Errorf("address = %q, fetched %d times", got, h.requested.Load())
	}
}

func TestARetriedPhotoWaitsWhileItsAddressIsUnknown(t *testing.T) {
	h := start(t)
	id := h.startWithFailedPhoto()
	h.metadata.err = status.Error(codes.Unavailable, "down")
	h.fails(h.FetchOneArtistImage)
	h.photoIs("due")
	h.metadata.err, h.metadata.artist = nil, &metadatav1.Artist{UnavailableSources: []metadatav1.Source{metadatav1.Source_SOURCE_WIKIPEDIA}}
	h.fails(h.FetchOneArtistImage)
	h.photoIs("due")
	if h.requested.Load() != 0 || h.photoSource(id) == "" {
		t.Errorf("fetched %d times", h.requested.Load())
	}
	h.metadata.artist = &metadatav1.Artist{ImageUrl: h.coverURL}
	h.answer.Store(http.StatusOK)
	h.step(h.FetchOneArtistImage, true)
	h.photoIs("done")
}

func TestARetriedPhotoOfAnUnknownArtistFails(t *testing.T) {
	h := start(t)
	h.startWithFailedPhoto()
	h.metadata.err = status.Error(codes.NotFound, "no such artist")
	h.fails(h.FetchOneArtistImage)
	h.photoIs("failed")
	if got := databasetest.QueueFailures(t, h.pool)[string(queue.ArtistPhotos)]; got != "no such artist" {
		t.Errorf("error = %q", got)
	}
}

func TestARetriedPhotoNeverReplacesTheAdminsChoice(t *testing.T) {
	for name, key := range map[string]string{"set": "images/artists/by-hand", "removed": ""} {
		for when, during := range map[string]bool{"before": false, "during": true} {
			t.Run(name+" "+when, func(t *testing.T) {
				h := start(t)
				id := h.startWithFailedPhoto()
				byHand := func() {
					h.change(func(ctx context.Context, q *db.Queries) error {
						return q.SetArtistImageByHand(ctx, db.SetArtistImageByHandParams{ID: id, ImageKey: key})
					})
				}
				h.answer.Store(http.StatusOK)
				if during {
					h.metadata.asking = byHand
				} else {
					byHand()
				}
				h.step(h.FetchOneArtistImage, during)
				h.failures()
				h.change(func(ctx context.Context, q *db.Queries) error {
					image, err := q.LockArtistImage(ctx, id)
					if image.ImageKey != key || image.ImageSourceUrl != "" || !image.ImageEdited {
						t.Errorf("image = %+v", image)
					}
					return err
				})
				h.step(h.FetchOneArtistImage, false)
			})
		}
	}
}

func TestAMissingCoverKeepsAReadableError(t *testing.T) {
	h := start(t)
	h.album("")
	h.metadata.err = status.Error(codes.NotFound, "no such release")
	h.step(h.FetchOneCover, true)
	if items := databasetest.PendingItems(t, h.pool); len(items) != 1 || len(items[0].Attempts) != 1 || items[0].Attempts[0] != "no such release" {
		t.Errorf("items = %+v", items)
	}
}
