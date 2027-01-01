package images_test

import (
	"context"
	"image/color"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	metadatav1 "github.com/SSinghNet/music-contracts/gen/go/music/metadata/v1"
	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	grpcmetadata "google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/SSinghNet/music-central/internal/database"
	"github.com/SSinghNet/music-central/internal/database/databasetest"
	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/images"
	"github.com/SSinghNet/music-central/internal/images/imagestest"
	"github.com/SSinghNet/music-central/internal/store"
)

type fakeMetadata struct {
	metadatav1.MetadataServiceClient
	coverURL string
	err      error
	requests []*metadatav1.GetReleaseRequest
	priority []string
	artist   *metadatav1.Artist
	artists  []string
	asking   func()
}

func (f *fakeMetadata) GetArtist(ctx context.Context, req *metadatav1.GetArtistRequest, _ ...grpc.CallOption) (*metadatav1.GetArtistResponse, error) {
	f.artists = append(f.artists, req.GetId())
	sent, _ := grpcmetadata.FromOutgoingContext(ctx)
	f.priority = sent.Get("music-priority")
	if f.asking != nil {
		f.asking()
	}
	return &metadatav1.GetArtistResponse{Artist: f.artist}, f.err
}

func (f *fakeMetadata) GetRelease(ctx context.Context, req *metadatav1.GetReleaseRequest, _ ...grpc.CallOption) (*metadatav1.GetReleaseResponse, error) {
	f.requests = append(f.requests, req)
	sent, _ := grpcmetadata.FromOutgoingContext(ctx)
	f.priority = sent.Get("music-priority")
	if f.asking != nil {
		f.asking()
	}
	return &metadatav1.GetReleaseResponse{Release: &metadatav1.Release{CoverArtUrl: f.coverURL}}, f.err
}

type harness struct {
	*images.Worker
	t         *testing.T
	pool      *database.Pool
	queries   *db.Queries
	metadata  *fakeMetadata
	view      store.View
	coverURL  string
	picture   []byte
	answer    atomic.Int32
	requested atomic.Int32
}

func start(t *testing.T) *harness {
	t.Parallel()
	t.Helper()
	pool := databasetest.Open(t, "")
	if err := database.Migrate(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	h := &harness{t: t, pool: pool, queries: db.New(pool), metadata: &fakeMetadata{}}
	h.answer.Store(http.StatusOK)
	h.picture = imagestest.PNG(t, 700, 700, color.Black)
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		h.requested.Add(1)
		w.WriteHeader(int(h.answer.Load()))
		w.Write(h.picture)
	}))
	t.Cleanup(source.Close)
	library, publicURL := imagestest.Open(t, pool)
	h.coverURL, h.view = source.URL+"/front", store.View{ImagesURL: publicURL}
	h.metadata.coverURL = h.coverURL
	h.Worker = images.NewWorker(library, h.metadata, images.Timing{Lookup: 5 * time.Second, Idle: 10 * time.Millisecond})
	return h
}

func (h *harness) change(work func(context.Context, *db.Queries) error) {
	h.t.Helper()
	if err := database.InTransaction(h.t.Context(), h.pool, func(q *db.Queries) error { return work(h.t.Context(), q) }); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) album(coverURL string) (id uuid.UUID) {
	h.t.Helper()
	h.change(func(ctx context.Context, q *db.Queries) (err error) {
		id, err = store.SaveAlbum(ctx, q, &metadatav1.Release{Id: uuid.NewString(), Title: "Album", CoverArtUrl: coverURL}, store.Edition{})
		return err
	})
	return id
}

func (h *harness) step(work func(context.Context) (bool, error), wantWork bool) {
	h.t.Helper()
	if worked, err := work(h.t.Context()); err != nil || worked != wantWork {
		h.t.Fatalf("worked = %v, %v, want %v", worked, err, wantWork)
	}
}

func (h *harness) shownCover(id uuid.UUID) string {
	h.t.Helper()
	release, err := h.view.Release(h.t.Context(), h.queries, id)
	if err != nil {
		h.t.Fatal(err)
	}
	return release.GetCoverUrl()
}

func TestCoverIsCopiedOnceAndPublic(t *testing.T) {
	h := start(t)
	id := h.album(h.coverURL)
	h.step(h.FetchOneCover, true)
	h.step(h.FetchOneCover, false)
	code, body, header := imagestest.Get(t, h.shownCover(id))
	if code != 200 || header.Get("Content-Type") != "image/jpeg" || header.Get("Cache-Control") == "" || len(body) == 0 {
		t.Errorf("cover = %d %v", code, header)
	}
	if h.requested.Load() != 1 || len(h.metadata.requests) != 0 {
		t.Errorf("fetched %d times with %d lookups", h.requested.Load(), len(h.metadata.requests))
	}
	if left := databasetest.Count(t, h.pool, "unused_images"); left != 0 {
		t.Errorf("%d unused images", left)
	}
}

func TestReleaseWithoutACoverAddressIsLookedUp(t *testing.T) {
	h := start(t)
	group, recording, edition := uuid.NewString(), uuid.NewString(), uuid.NewString()
	h.change(func(ctx context.Context, q *db.Queries) error {
		_, err := store.SaveTrack(ctx, q, &metadatav1.Recording{Id: recording, Title: "Song"}, group)
		return err
	})
	h.step(h.FetchOneCover, true)
	h.change(func(ctx context.Context, q *db.Queries) error {
		_, err := store.SaveAlbum(ctx, q, &metadatav1.Release{Id: group, Edition: &metadatav1.Edition{Id: edition, Title: "Deluxe"}}, store.Edition{ID: edition})
		return err
	})
	h.step(h.FetchOneCover, true)
	if got := h.metadata.requests; len(got) != 2 || got[0].GetId() != group || got[0].GetEditionId() != "" || got[1].GetEditionId() != edition {
		t.Errorf("lookups = %v", got)
	}
	if got := h.metadata.priority; len(got) != 1 || got[0] != "background" {
		t.Errorf("priority = %q", got)
	}
	if got := databasetest.Count(t, h.pool, "covers"); got != 2 {
		t.Errorf("covers = %d", got)
	}
}

func TestMissingCoverIsRetriedThenEscalated(t *testing.T) {
	h := start(t)
	id := h.album(h.coverURL)
	h.answer.Store(http.StatusNotFound)
	h.step(h.FetchOneCover, true)
	h.step(h.FetchOneCover, false)
	for range 3 {
		h.step(h.RetryOneCover, true)
	}
	h.step(h.RetryOneCover, false)
	items := databasetest.PendingItems(t, h.pool)
	if len(items) != 1 || items[0].Kind != "missing_cover" || items[0].Status != "escalated" || *items[0].ReleaseID != id || items[0].RetryCount != 3 || len(items[0].Attempts) != 4 {
		t.Errorf("pending = %+v", items)
	}
}

func TestLateCoverResolvesTheMissingOne(t *testing.T) {
	h := start(t)
	id := h.album(h.coverURL)
	h.answer.Store(http.StatusNotFound)
	h.step(h.FetchOneCover, true)
	h.answer.Store(http.StatusOK)
	h.step(h.RetryOneCover, true)
	if items := databasetest.PendingItems(t, h.pool); items[0].Status != "resolved" || h.shownCover(id) == "" {
		t.Errorf("pending = %+v", items)
	}
}

func TestOutagesDoNotUseUpRetries(t *testing.T) {
	h := start(t)
	h.album(h.coverURL)
	h.answer.Store(http.StatusServiceUnavailable)
	for range 5 {
		if worked, err := h.FetchOneCover(t.Context()); !worked || err == nil {
			t.Fatalf("outage = %v, %v", worked, err)
		}
	}
	h.answer.Store(http.StatusNotFound)
	h.step(h.FetchOneCover, true)
	h.answer.Store(http.StatusTooManyRequests)
	for range 5 {
		if worked, err := h.RetryOneCover(t.Context()); !worked || err == nil {
			t.Fatalf("outage = %v, %v", worked, err)
		}
	}
	if item := databasetest.PendingItems(t, h.pool)[0]; item.Status != "retrying" || item.RetryCount != 0 {
		t.Errorf("pending = %+v", item)
	}

	h.album("")
	h.metadata.err = status.Error(codes.Unavailable, "busy")
	if worked, err := h.FetchOneCover(t.Context()); !worked || err == nil {
		t.Errorf("lookup outage = %v, %v", worked, err)
	}
	if got := databasetest.Count(t, h.pool, "pending_items"); got != 1 {
		t.Errorf("pending items = %d", got)
	}
}

func TestAnImageAddedByAnAdminStaysShown(t *testing.T) {
	h := start(t)
	id := h.album(h.coverURL)
	library, _ := imagestest.Open(t, h.pool)
	saved, err := library.SaveURL(t.Context(), images.Cover, h.coverURL)
	if err != nil {
		t.Fatal(err)
	}
	h.change(func(ctx context.Context, q *db.Queries) error {
		_, err := images.AddCover(ctx, q, id, "admin", saved, false)
		return err
	})
	h.step(h.FetchOneCover, true)
	if got := h.shownCover(id); got != h.view.ImageURL(saved.Key) || databasetest.Count(t, h.pool, "covers") != 2 {
		t.Errorf("shown = %s", got)
	}
}

func TestArtistPhotoIsReplacedWithItsCredit(t *testing.T) {
	h := start(t)
	var id uuid.UUID
	setSource := func(address, author string) {
		h.change(func(ctx context.Context, q *db.Queries) error {
			return images.SetArtistImageSource(ctx, q, id, &metadatav1.Artist{ImageUrl: address, ImageCredit: &metadatav1.ImageCredit{Author: author, License: "CC BY 4.0"}})
		})
	}
	h.change(func(ctx context.Context, q *db.Queries) (err error) {
		id, err = q.UpsertArtist(ctx, db.UpsertArtistParams{ID: uuid.New(), MusicbrainzID: uuid.New(), Name: "Artist"})
		return err
	})
	h.step(h.FetchOneArtistImage, false)
	setSource(h.coverURL, "Ana")
	h.step(h.FetchOneArtistImage, true)
	first, err := h.view.Artist(t.Context(), h.queries, id)
	if err != nil || first.GetImageUrl() == "" || first.GetImageCredit().GetAuthor() != "Ana" {
		t.Fatalf("artist = %v, %v", first, err)
	}
	setSource(h.coverURL, "Ana")
	h.step(h.FetchOneArtistImage, false)

	setSource(h.coverURL+"/new", "Bo")
	if waiting, err := h.view.Artist(t.Context(), h.queries, id); err != nil || waiting.GetImageUrl() != "" || waiting.GetImageCredit() != nil {
		t.Errorf("waiting = %v, %v", waiting, err)
	}
	h.answer.Store(http.StatusNotFound)
	if worked, err := h.FetchOneArtistImage(t.Context()); !worked || err == nil {
		t.Errorf("missing photo = %v, %v", worked, err)
	}
	h.step(h.FetchOneArtistImage, false)

	ctx, stop := context.WithTimeout(t.Context(), 2*time.Second)
	defer stop()
	h.Run(ctx)
	if code, _, _ := imagestest.Get(t, first.GetImageUrl()); code == 200 {
		t.Error("the replaced photo is still served")
	}
}

func (h *harness) together(work func(context.Context) (bool, error)) {
	h.t.Helper()
	var group sync.WaitGroup
	for range 2 {
		group.Go(func() {
			if _, err := work(h.t.Context()); err != nil {
				h.t.Error(err)
			}
		})
	}
	group.Wait()
}

func TestTwoWorkersOnOneReleaseLeaveOneResult(t *testing.T) {
	h := start(t)
	h.album(h.coverURL)
	h.together(h.FetchOneCover)
	if got := databasetest.Count(t, h.pool, "covers"); got != 1 {
		t.Errorf("covers = %d", got)
	}
	h.album(h.coverURL)
	h.answer.Store(http.StatusNotFound)
	h.together(h.FetchOneCover)
	if got := databasetest.Count(t, h.pool, "pending_items"); got != 1 {
		t.Errorf("pending items = %d", got)
	}
}

func TestTwoWorkersOnOneArtistLoseNoImage(t *testing.T) {
	h := start(t)
	h.change(func(ctx context.Context, q *db.Queries) error {
		id, err := q.UpsertArtist(ctx, db.UpsertArtistParams{ID: uuid.New(), MusicbrainzID: uuid.New(), Name: "Artist"})
		if err != nil {
			return err
		}
		return images.SetArtistImageSource(ctx, q, id, &metadatav1.Artist{ImageUrl: h.coverURL})
	})
	h.together(h.FetchOneArtistImage)
	if saved, unused := int(h.requested.Load()), databasetest.Count(t, h.pool, "unused_images"); unused != saved-1 {
		t.Errorf("saved %d images, and %d are listed as unused", saved, unused)
	}
}

func TestUnprintableErrorsAreStillRecorded(t *testing.T) {
	h := start(t)
	h.album("")
	h.metadata.err = status.Error(codes.NotFound, "a\x00b\xff")
	h.step(h.FetchOneCover, true)
	if item := databasetest.PendingItems(t, h.pool)[0]; len(item.Attempts) != 1 {
		t.Errorf("pending = %+v", item)
	}
}
