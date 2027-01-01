package ingest

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	metadatav1 "github.com/SSinghNet/music-contracts/gen/go/music/metadata/v1"
	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/SSinghNet/music-central/internal/database/databasetest"
	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/resolve"
)

func TestMatchedReleaseBecomesNewMusic(t *testing.T) {
	h := start(t)
	h.consume(TopicReleases, "event-1", scraped(nil))
	h.counts(map[string]int{"releases": 1, "new_music": 1, "pending_items": 0})

	req := h.metadata.matches[0]
	if req.GetTitle() != "Album" || req.GetArtists()[0] != "Artist" || req.GetKind() != metadatav1.ReleaseKind_RELEASE_KIND_ALBUM {
		t.Errorf("match request = %v", req)
	}
	if d := req.GetReferenceDate(); d.GetYear() != 2026 || d.GetMonth() != 12 || d.GetDay() != 2 {
		t.Errorf("reference date = %v, want the publish date in UTC", d)
	}
	rows, err := h.queries.ListNewMusic(t.Context(), db.ListNewMusicParams{Sources: []string{}, SpecialLabels: []string{}, Types: []string{}, RowLimit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if got := rows[0]; got.Source != "Pitchfork" || got.Link != "https://example.com/1" || got.SpecialLabel != "Best New Album" || got.ReleaseID != h.releaseID() {
		t.Errorf("new music = %+v", got)
	}
}

func TestSameEntryFromALaterScrapeIsIgnored(t *testing.T) {
	h := start(t)
	h.consume(TopicReleases, "event-1", scraped(nil))
	h.consume(TopicReleases, "event-1", scraped(map[string]any{"link": "https://example.com/changed"}))
	h.counts(map[string]int{"releases": 1, "new_music": 1})
	if h.metadata.matchCount() != 1 {
		t.Error("a known entry was looked up again")
	}
	h.consume(TopicReleases, "event-2", scraped(map[string]any{"id": "event-2", "source": "Stereogum"}))
	h.counts(map[string]int{"releases": 1, "new_music": 2})
}

func TestUnmatchedEntryStaysOnePendingItemAcrossScrapes(t *testing.T) {
	h := start(t)
	h.metadata.answer(nil, nil)
	h.consume(TopicReleases, "event-1", scraped(nil))
	h.consume(TopicReleases, "event-1", scraped(nil))
	item := h.pendingItem()
	if item.Kind != "unmatched_release" || item.Status != "retrying" || item.Topic != TopicReleases || item.MessageKey != "event-1" ||
		item.RetryCount != 0 || len(item.Attempts) != 1 || !strings.Contains(item.Payload, "https://example.com/1") {
		t.Errorf("pending item = %+v", item)
	}
}

func TestMatchOnRetry(t *testing.T) {
	h := start(t)
	h.metadata.answer(nil, nil)
	h.consume(TopicReleases, "event-1", scraped(nil))
	h.retry()
	h.metadata.answer(albumMatch, nil)
	h.retry()
	item := h.pendingItem()
	if item.Status != "resolved" || item.ReleaseID == nil || *item.ReleaseID != h.releaseID() || item.RetryCount != 1 || len(item.Attempts) != 2 {
		t.Errorf("pending item = %+v", item)
	}
	h.counts(map[string]int{"new_music": 1})
	if worked, err := h.RetryOne(t.Context()); worked || err != nil {
		t.Errorf("a resolved item was retried: %v, %v", worked, err)
	}
}

func TestEscalatesAfterThreeRetries(t *testing.T) {
	for name, cause := range map[string]error{
		"no match":       nil,
		"internal error": status.Error(codes.Internal, "internal error"),
	} {
		t.Run(name, func(t *testing.T) {
			h := start(t)
			h.metadata.answer(nil, cause)
			h.consume(TopicReleases, "event-1", scraped(nil))
			for range 3 {
				if got := h.pendingItem().Status; got != "retrying" {
					t.Fatalf("status = %s", got)
				}
				h.retry()
			}
			item := h.pendingItem()
			if item.Status != "escalated" || item.RetryCount != 3 || len(item.Attempts) != 4 || !strings.Contains(item.Attempts[3], name) {
				t.Errorf("pending item = %+v", item)
			}
			if worked, _ := h.RetryOne(t.Context()); worked {
				t.Error("an escalated item was retried")
			}
			h.counts(map[string]int{"releases": 0, "new_music": 0})
		})
	}
}

func TestRetryWaitsForItsTime(t *testing.T) {
	h := start(t)
	h.timing.Retry = time.Hour
	h.metadata.answer(nil, nil)
	h.consume(TopicReleases, "event-1", scraped(nil))
	if worked, err := h.RetryOne(t.Context()); worked || err != nil {
		t.Errorf("retried early: %v, %v", worked, err)
	}
}

func TestFailureAfterTheMatchIsPending(t *testing.T) {
	h := start(t)
	h.metadata.fetchErr = unavailable
	h.consume(TopicReleases, "event-1", scraped(nil))
	if item := h.pendingItem(); item.Status != "retrying" {
		t.Errorf("pending item = %+v", item)
	}
	h.metadata.fetchErr = nil
	h.retry()
	h.counts(map[string]int{"releases": 1, "new_music": 1})
}

func TestEditions(t *testing.T) {
	h := start(t)
	h.metadata.answer(&metadatav1.ReleaseMatch{Release: albumMatch.Release, EditionId: editionID, EditionNote: "Deluxe Edition"}, nil)
	h.consume(TopicReleases, "event-1", scraped(nil))
	release := h.release()
	if release.EditionID == nil || release.EditionID.String() != editionID || release.EditionNote != "Deluxe Edition" || release.Title != "Album (Deluxe)" {
		t.Errorf("release = %+v", release)
	}
}

func TestEditionUnknownToMusicBrainzIsTheOriginal(t *testing.T) {
	h := start(t)
	h.metadata.answer(&metadatav1.ReleaseMatch{Release: albumMatch.Release, EditionNote: "Tour Edition"}, nil)
	h.consume(TopicReleases, "event-1", scraped(nil))
	h.metadata.answer(albumMatch, nil)
	h.consume(TopicReleases, "event-2", scraped(map[string]any{"id": "event-2"}))
	release := h.release()
	if release.EditionID != nil || release.EditionNote != "" {
		t.Errorf("release = %+v", release)
	}
	if h.metadata.releases[0].GetEditionId() != "" {
		t.Error("an edition was requested")
	}
	h.counts(map[string]int{"new_music": 2})
}

func TestTrackUsesTheRecording(t *testing.T) {
	h := start(t)
	h.metadata.answer(trackMatch, nil)
	h.consume(TopicReleases, "event-1", scraped(map[string]any{"release_type": "track", "special": nil}))
	release := h.release()
	if release.Type != "track" || release.RecordingID == nil || release.RecordingID.String() != recordingID {
		t.Errorf("release = %+v", release)
	}
	if h.metadata.matches[0].GetKind() != metadatav1.ReleaseKind_RELEASE_KIND_TRACK {
		t.Error("the match did not ask for a track")
	}
}

func TestTrackWithoutARecordingIsNotSavedAsAnAlbum(t *testing.T) {
	h := start(t)
	h.consume(TopicReleases, "event-1", scraped(map[string]any{"release_type": "track"}))
	h.counts(map[string]int{"releases": 0})
	if item := h.pendingItem(); item.Status != "retrying" {
		t.Errorf("pending item = %+v", item)
	}
}

func TestMalformedMessagesAreKeptOnce(t *testing.T) {
	for name, message := range map[string]struct {
		topic string
		value []byte
		keeps string
	}{
		"not json":          {TopicReleases, []byte("{oops"), "raw_base64"},
		"binary":            {TopicReleases, []byte{0, 0xff, 1}, "raw_base64"},
		"empty":             {TopicReleases, nil, "raw_base64"},
		"json null":         {TopicReleases, []byte("null"), "raw_base64"},
		"wrong field type":  {TopicReleases, scraped(map[string]any{"name": 5}), "Pitchfork"},
		"unknown type":      {TopicReleases, scraped(map[string]any{"release_type": "video"}), "video"},
		"no publish date":   {TopicReleases, scraped(map[string]any{"publish_date": "0001-01-01T00:00:00Z"}), "Pitchfork"},
		"null in the text":  {TopicReleases, scraped(map[string]any{"link": "a\x00b"}), "raw_base64"},
		"null in the id":    {TopicReleases, scraped(map[string]any{"id": "a\x00b"}), "raw_base64"},
		"very long id":      {TopicReleases, scraped(map[string]any{"id": strings.Repeat("x", 5000)}), "Pitchfork"},
		"no legacy id":      {TopicLegacyAlbums, legacy(map[string]any{"legacy_id": nil}), "Review text"},
		"impossible score":  {TopicLegacyAlbums, legacy(map[string]any{"score": 101}), "Review text"},
		"bad release date":  {TopicLegacyAlbums, legacy(map[string]any{"release_date": "2023-02-31"}), "Review text"},
		"no creation date":  {TopicLegacyAlbums, legacy(map[string]any{"created_at": nil}), "Review text"},
		"number overflowed": {TopicReleases, []byte(`{"id": "x", "extra": 1e999999}`), "raw_base64"},
	} {
		t.Run(name, func(t *testing.T) {
			h := start(t)
			h.consume(message.topic, "key\x00\xff", message.value)
			h.consume(message.topic, "key\x00\xff", message.value)
			item := h.pendingItem()
			if item.Status != "escalated" || !item.Malformed || len(item.Attempts) != 1 || item.Attempts[0] == "" || !strings.Contains(item.Payload, message.keeps) {
				t.Errorf("pending item = %+v", item)
			}
			h.counts(map[string]int{"releases": 0, "new_music": 0, "reviews": 0})
			if err := h.complete(item.ID, uuid.New(), nil); status.Code(err) != codes.FailedPrecondition {
				t.Errorf("complete = %v", err)
			}
		})
	}
}

func TestValidMessageIsNotHiddenByAMalformedOneWithItsKey(t *testing.T) {
	h := start(t)
	h.consume(TopicReleases, "event-1", []byte("{oops"))
	h.consume(TopicReleases, "event-1", scraped(nil))
	h.counts(map[string]int{"new_music": 1, "pending_items": 1})
}

func TestTwoInstancesRetryEachItemOnce(t *testing.T) {
	h := start(t)
	h.metadata.answer(nil, nil)
	const items = 12
	for i := range items {
		id := fmt.Sprintf("event-%d", i)
		h.consume(TopicReleases, id, scraped(map[string]any{"id": id}))
	}
	h.metadata.answer(albumMatch, nil)
	other := NewWorker(h.pool, h.metadata, h.completer, fast)
	var running sync.WaitGroup
	for _, worker := range []*Worker{h.Worker, other, h.Worker, other} {
		running.Go(func() {
			for {
				worked, err := worker.RetryOne(t.Context())
				if err != nil {
					t.Error(err)
				}
				if !worked {
					return
				}
			}
		})
	}
	running.Wait()
	if got := h.metadata.matchCount(); got != 2*items {
		t.Errorf("%d lookups, want %d", got, 2*items)
	}
	h.counts(map[string]int{"releases": 1, "new_music": items})
	for _, item := range databasetest.PendingItems(t, h.pool) {
		if item.Status != "resolved" || item.RetryCount != 0 {
			t.Errorf("pending item = %+v", item)
		}
	}
}

func TestItemResolvedByHandDuringARetryIsLeftAlone(t *testing.T) {
	for name, late := range map[string]struct {
		match *metadatav1.ReleaseMatch
		err   error
	}{"match": {match: &metadatav1.ReleaseMatch{Release: &metadatav1.ReleaseSummary{Id: uuid.NewString()}}}, "no match": {}, "outage": {err: unavailable}} {
		t.Run(name, func(t *testing.T) {
			h := start(t)
			h.consume(TopicReleases, "other", scraped(map[string]any{"id": "other"}))
			chosen := h.releaseID()
			h.metadata.answer(nil, nil)
			h.consume(TopicReleases, "event-1", scraped(nil))
			h.metadata.match = func(context.Context, *metadatav1.MatchReleaseRequest) (*metadatav1.ReleaseMatch, error) {
				return late.match, errors.Join(h.complete(h.pendingItem().ID, chosen, nil), late.err)
			}
			h.retry()
			item := h.pendingItem()
			if item.Status != "resolved" || *item.ReleaseID != chosen || len(item.Attempts) != 1 {
				t.Errorf("pending item = %+v", item)
			}
			h.counts(map[string]int{"releases": 1, "new_music": 2})
		})
	}
}

func TestCompleteByHand(t *testing.T) {
	h := start(t)
	h.consume(TopicReleases, "other", scraped(map[string]any{"id": "other"}))
	release := h.releaseID()
	h.metadata.answer(nil, nil)
	h.consume(TopicReleases, "event-1", scraped(nil))
	item := h.pendingItem()
	for range 2 {
		if err := h.complete(item.ID, release, nil); err != nil {
			t.Fatal(err)
		}
	}
	h.counts(map[string]int{"new_music": 2})
	if got := h.pendingItem(); got.Status != "resolved" || *got.ReleaseID != release {
		t.Errorf("pending item = %+v", got)
	}
	if err := h.complete(item.ID, uuid.New(), nil); status.Code(err) != codes.FailedPrecondition {
		t.Errorf("another release: %v", err)
	}
	if err := h.complete(uuid.New(), release, nil); status.Code(err) != codes.NotFound {
		t.Errorf("unknown item: %v", err)
	}
}

func TestReleaseInTheCatalogIsNotFetchedAgain(t *testing.T) {
	edition := &metadatav1.ReleaseMatch{Release: albumMatch.Release, EditionId: editionID, EditionNote: "Deluxe Edition"}
	for name, c := range map[string]struct {
		match *metadatav1.ReleaseMatch
		kind  string
	}{"album": {albumMatch, "album"}, "edition": {edition, "album"}, "track": {trackMatch, "track"}} {
		t.Run(name, func(t *testing.T) {
			h := start(t)
			h.metadata.answer(c.match, nil)
			h.metadata.gaps = []metadatav1.Source{metadatav1.Source_SOURCE_WIKIPEDIA}
			h.consume(TopicReleases, "event-1", scraped(map[string]any{"release_type": c.kind}))
			before := h.release()
			h.consume(TopicReleases, "event-2", scraped(map[string]any{"id": "event-2", "source": "Stereogum", "release_type": c.kind}))
			h.counts(map[string]int{"releases": 1, "new_music": 2, "pending_items": 0})
			if got := h.metadata.fetchCount(); got != 1 {
				t.Errorf("fetched %d times", got)
			}
			if after := h.release(); !reflect.DeepEqual(before, after) {
				t.Errorf("release changed from %+v to %+v", before, after)
			}
			if c.kind == "album" {
				databasetest.MakeReleaseDetailsDue(t, h.pool)
				if worked, err := h.CompleteOneRelease(t.Context()); !worked || err != nil {
					t.Errorf("the missing description is not looked up: %v, %v", worked, err)
				}
			}
		})
	}
}

func TestLegacyAlbumInTheCatalogIsNotFetchedAgain(t *testing.T) {
	h := start(t)
	h.consume(TopicReleases, "event-1", scraped(nil))
	h.consume(TopicLegacyAlbums, "412", legacy(nil))
	h.counts(map[string]int{"releases": 1, "new_music": 1, "legacy_albums": 1, "reviews": 1, "pending_items": 0})
	if tags := h.tags(h.releaseID()); tags["art rock"] != "manual" || h.metadata.fetchCount() != 1 {
		t.Errorf("tags = %v after %d fetches", tags, h.metadata.fetchCount())
	}
}

func TestAnotherEditionOfAReleaseInTheCatalogIsFetched(t *testing.T) {
	h := start(t)
	h.consume(TopicReleases, "event-1", scraped(nil))
	h.metadata.answer(&metadatav1.ReleaseMatch{Release: albumMatch.Release, EditionId: editionID, EditionNote: "Deluxe Edition"}, nil)
	h.consume(TopicReleases, "event-2", scraped(map[string]any{"id": "event-2"}))
	h.counts(map[string]int{"releases": 2, "new_music": 2})
	if got := h.metadata.fetchCount(); got != 2 {
		t.Errorf("fetched %d times", got)
	}
}

func TestReleaseDeletedDuringTheMatchIsFetchedOnRetry(t *testing.T) {
	h := start(t)
	h.consume(TopicReleases, "event-1", scraped(nil))
	save, err := h.resolve(t.Context(), mustDecode(t, "event-2", scraped(map[string]any{"id": "event-2"})))
	if err != nil {
		t.Fatal(err)
	}
	if err := h.queries.DeleteRelease(t.Context(), h.releaseID()); err != nil {
		t.Fatal(err)
	}
	if _, err := save(t.Context(), h.queries); !errors.Is(err, resolve.ErrReleaseGone) {
		t.Errorf("err = %v", err)
	}
	h.consume(TopicReleases, "event-2", scraped(map[string]any{"id": "event-2"}))
	h.counts(map[string]int{"releases": 1, "new_music": 1})
}

func mustDecode(t *testing.T, key string, payload []byte) *message {
	t.Helper()
	m, err := decode(TopicReleases, key, payload)
	if err != nil {
		t.Fatal(err)
	}
	return m
}
