package images_test

import (
	"context"
	"errors"
	"image/color"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SSinghNet/music-central/internal/database/databasetest"
	"github.com/SSinghNet/music-central/internal/images"
	"github.com/SSinghNet/music-central/internal/images/imagestest"
)

func (h *harness) smallCover(id uuid.UUID) string {
	h.t.Helper()
	release, err := h.view.Release(h.t.Context(), h.queries, id)
	if err != nil {
		h.t.Fatal(err)
	}
	return release.GetSmallCoverUrl()
}

func (h *harness) coverFromBefore() uuid.UUID {
	h.t.Helper()
	id := h.album(h.coverURL)
	h.step(h.FetchOneCover, true)
	databasetest.ForgetSmallCovers(h.t, h.pool)
	return id
}

func TestNewCoverComesWithASmallOne(t *testing.T) {
	h := start(t)
	id := h.album(h.coverURL)
	h.step(h.FetchOneCover, true)
	h.step(h.ShrinkOneCover, false)
	full, small := h.shownCover(id), h.smallCover(id)
	if code, _, header := imagestest.Get(t, small); small == full || code != 200 || header.Get("Cache-Control") == "" {
		t.Errorf("small cover = %s, %d %v", small, code, header)
	}
}

func TestCoversFromBeforeGetASmallOneFromTheStoredCopy(t *testing.T) {
	h := start(t)
	first, second := h.coverFromBefore(), h.coverFromBefore()
	if full := h.shownCover(first); h.smallCover(first) != full {
		t.Error("the full cover is not used while there is no small one")
	}
	requested := h.requested.Load()
	h.step(h.ShrinkOneCover, true)
	h.step(h.ShrinkOneCover, true)
	h.step(h.ShrinkOneCover, false)
	for _, id := range []uuid.UUID{first, second} {
		if code, _, _ := imagestest.Get(t, h.smallCover(id)); code != 200 || h.smallCover(id) == h.shownCover(id) {
			t.Errorf("small cover = %d", code)
		}
	}
	if h.requested.Load() != requested {
		t.Error("the cover was fetched from its source again")
	}
}

func TestCoverThatIsAlreadySmallHasNoSecondCopy(t *testing.T) {
	h := start(t)
	h.picture = imagestest.PNG(t, 640, 500, color.Black)
	id := h.coverFromBefore()
	h.step(h.ShrinkOneCover, true)
	h.step(h.ShrinkOneCover, false)
	if h.smallCover(id) != h.shownCover(id) || databasetest.Count(t, h.pool, "unused_images") != 0 {
		t.Error("a second copy was stored")
	}
}

func TestTwoWorkersOnOneCoverLeaveOneSmallCopy(t *testing.T) {
	h := start(t)
	id := h.coverFromBefore()
	unused := databasetest.Count(t, h.pool, "unused_images")
	h.together(h.ShrinkOneCover)
	small := h.smallCover(id)
	if code, _, _ := imagestest.Get(t, small); code != 200 {
		t.Errorf("small cover = %d", code)
	}
	if left := databasetest.Count(t, h.pool, "unused_images") - unused; left < 0 || left > 1 {
		t.Errorf("%d more unused images", left)
	}
}

func TestALostCoverIsNotTriedAgain(t *testing.T) {
	h := start(t)
	id := h.coverFromBefore()
	databasetest.LoseCoverObjects(t, h.pool)
	if worked, err := h.ShrinkOneCover(t.Context()); !worked || err == nil {
		t.Errorf("lost cover = %v, %v", worked, err)
	}
	h.step(h.ShrinkOneCover, false)
	if h.smallCover(id) != h.shownCover(id) {
		t.Error("the full address is not used for a cover without a small one")
	}
}

func TestAStorageOutagePausesSmallCovers(t *testing.T) {
	h := start(t)
	h.coverFromBefore()
	var asked atomic.Int32
	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(broken.Close)
	storage, err := images.NewStorage(images.Config{Bucket: "music", Endpoint: broken.URL, AccessKeyID: "a", SecretKey: "b", PublicURL: broken.URL})
	if err != nil {
		t.Fatal(err)
	}
	library := images.NewLibrary(h.pool, storage, images.NewFetcher(imagestest.Anywhere))
	worker := images.NewWorker(library, h.metadata, images.Timing{Idle: 10 * time.Millisecond})
	var temporary *images.TemporaryError
	if worked, err := worker.ShrinkOneCover(t.Context()); !worked || !errors.As(err, &temporary) || temporary.Pause < time.Minute {
		t.Fatalf("outage = %v, %v", worked, err)
	}
	once := asked.Load()
	ctx, stop := context.WithTimeout(t.Context(), 8*time.Second)
	defer stop()
	worker.Run(ctx)
	if asked.Load() > 2*once {
		t.Errorf("asked %d times during an outage, and %d times in one attempt", asked.Load(), once)
	}
	h.step(h.ShrinkOneCover, true)
}
