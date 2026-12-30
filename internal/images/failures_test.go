package images_test

import (
	"context"
	"net/http"
	"testing"

	metadatav1 "github.com/SSinghNet/music-contracts/gen/go/music/metadata/v1"
	"github.com/google/uuid"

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
