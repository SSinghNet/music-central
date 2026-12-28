package ingest

import (
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/SSinghNet/music-central/internal/database/databasetest"
	"github.com/SSinghNet/music-central/internal/database/db"
)

var importTables = []string{"releases", "reviews", "tags", "release_tags", "legacy_albums", "pending_items", "pending_attempts", "new_music", "artists"}

func TestLegacyAlbumWithAScore(t *testing.T) {
	h := start(t)
	h.consume(TopicLegacyAlbums, "412", legacy(nil))
	if d := h.metadata.matches[0].GetReferenceDate(); d.GetYear() != 2023 || d.GetMonth() != 5 || d.GetDay() != 12 {
		t.Errorf("reference date = %v", d)
	}
	reviews := h.reviews()
	if len(reviews) != 1 {
		t.Fatalf("reviews = %+v", reviews)
	}
	review := reviews[0]
	if review.Score != 87 || review.TextMarkdown != "Review text" ||
		!review.CreatedAt.Equal(time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)) || !review.UpdatedAt.Equal(time.Date(2024, 2, 3, 4, 5, 6, 0, time.UTC)) {
		t.Errorf("review = %+v", review)
	}
	if got := h.tags(h.releaseID()); !maps.Equal(got, map[string]string{"art rock": "manual", "rock": "manual"}) {
		t.Errorf("tags = %v", got)
	}
	h.counts(map[string]int{"legacy_albums": 1, "new_music": 0, "pending_items": 0})
}

func TestLegacyAlbumWithAScoreAndNoText(t *testing.T) {
	h := start(t)
	h.consume(TopicLegacyAlbums, "412", legacy(map[string]any{"review": nil, "release_date": nil}))
	if h.metadata.matches[0].GetReferenceDate() != nil {
		t.Error("a missing release date was sent")
	}
	if reviews := h.reviews(); len(reviews) != 1 || reviews[0].Score != 87 || reviews[0].TextMarkdown != "" {
		t.Errorf("reviews = %+v", reviews)
	}
}

func TestLegacyAlbumNotListenedToOnlyAddsTags(t *testing.T) {
	for name, changes := range map[string]map[string]any{
		"null score": {"score": nil, "review": nil},
		"zero score": {"score": 0, "review": ""},
	} {
		t.Run(name, func(t *testing.T) {
			h := start(t)
			h.completer.LegacyReviewer = ""
			h.consume(TopicLegacyAlbums, "412", legacy(changes))
			h.counts(map[string]int{"reviews": 0, "legacy_albums": 1, "pending_items": 0})
			if got := h.tags(h.releaseID()); got["art rock"] != "manual" {
				t.Errorf("tags = %v", got)
			}
		})
	}
}

func TestLegacyReviewWithoutAScoreWaitsForTheAdmin(t *testing.T) {
	for name, matchesAtFirst := range map[string]bool{"matched at once": true, "matched on retry": false} {
		t.Run(name, func(t *testing.T) {
			h := start(t)
			if !matchesAtFirst {
				h.metadata.answer(nil, nil)
			}
			h.consume(TopicLegacyAlbums, "412", legacy(map[string]any{"score": nil}))
			if !matchesAtFirst {
				h.metadata.answer(albumMatch, nil)
				h.retry()
			}
			release, item := h.releaseID(), h.pendingItem()
			if item.Kind != "review_without_score" || item.Status != "escalated" || item.ReleaseID == nil || *item.ReleaseID != release ||
				!strings.Contains(item.Payload, "Review text") || len(item.Attempts) == 0 {
				t.Errorf("pending item = %+v", item)
			}
			if got := h.tags(release); got["art rock"] != "manual" {
				t.Errorf("tags = %v", got)
			}
			h.counts(map[string]int{"reviews": 0})
			if err := h.queries.SaveToListen(t.Context(), db.SaveToListenParams{UserID: h.reviewer, ReleaseID: release}); err != nil {
				t.Fatal(err)
			}

			for _, bad := range []*int32{nil, score(101), score(-1)} {
				err := h.complete(item.ID, release, bad)
				if status.Code(err) != codes.InvalidArgument || status.Convert(err).Details()[0].(*errdetails.BadRequest).FieldViolations[0].Field != "score" {
					t.Errorf("complete = %v", err)
				}
			}
			for range 2 {
				if err := h.complete(item.ID, release, score(0)); err != nil {
					t.Fatal(err)
				}
			}
			if reviews := h.reviews(); len(reviews) != 1 || reviews[0].Score != 0 || reviews[0].TextMarkdown != "Review text" || reviews[0].CreatedAt.Year() != 2024 {
				t.Errorf("reviews = %+v", reviews)
			}
			h.counts(map[string]int{"legacy_albums": 1, "to_listen": 0})
		})
	}
}

func TestReviewWithoutAScoreIsNotMatchedAgainWhenRetried(t *testing.T) {
	h := start(t)
	id := uuid.New()
	due := time.Now().Add(-time.Hour)
	if err := h.queries.InsertPendingItem(t.Context(), db.InsertPendingItemParams{
		ID: id, Kind: "review_without_score", Status: "retrying", Topic: TopicLegacyAlbums, MessageKey: "412",
		Payload: legacy(map[string]any{"score": nil}), NextRetryAt: &due,
	}); err != nil {
		t.Fatal(err)
	}
	h.retry()
	if item := h.pendingItem(); item.Status != "escalated" || h.metadata.matchCount() != 0 {
		t.Errorf("pending item = %+v", item)
	}
}

func TestUnmatchedLegacyAlbumKeepsItsReview(t *testing.T) {
	h := start(t)
	h.metadata.answer(nil, nil)
	h.consume(TopicLegacyAlbums, "412", legacy(nil))
	h.metadata.answer(albumMatch, nil)
	h.retry()
	if item := h.pendingItem(); item.Status != "resolved" {
		t.Errorf("pending item = %+v", item)
	}
	if reviews := h.reviews(); len(reviews) != 1 || reviews[0].Score != 87 || reviews[0].CreatedAt.Year() != 2024 {
		t.Errorf("reviews = %+v", reviews)
	}
}

func TestAdminScoreDoesNotReplaceALegacyScore(t *testing.T) {
	h := start(t)
	h.metadata.answer(nil, nil)
	h.consume(TopicLegacyAlbums, "412", legacy(nil))
	item := h.pendingItem()
	h.metadata.answer(albumMatch, nil)
	h.consume(TopicReleases, "event-1", scraped(nil))
	if err := h.complete(item.ID, h.releaseID(), score(5)); err != nil {
		t.Fatal(err)
	}
	if reviews := h.reviews(); len(reviews) != 1 || reviews[0].Score != 87 {
		t.Errorf("reviews = %+v", reviews)
	}
}

func TestLegacyImportTwiceChangesNothing(t *testing.T) {
	h := start(t)
	messages := map[string][]byte{
		"412": legacy(nil),
		"413": legacy(map[string]any{"legacy_id": 413, "name": "Unmatched"}),
		"414": legacy(map[string]any{"legacy_id": 414, "score": nil}),
		"415": legacy(map[string]any{"legacy_id": 415, "score": nil, "review": nil}),
	}
	importAll := func() {
		for _, key := range []string{"412", "413", "414", "415"} {
			h.metadata.answer(albumMatch, nil)
			if key == "413" {
				h.metadata.answer(nil, nil)
			}
			h.consume(TopicLegacyAlbums, key, messages[key])
		}
	}
	importAll()
	h.counts(map[string]int{"legacy_albums": 2, "pending_items": 2, "reviews": 1})
	if _, err := h.queries.PutReview(t.Context(), db.PutReviewParams{ID: uuid.New(), UserID: h.reviewer, ReleaseID: h.releaseID(), Score: 90, TextMarkdown: "Edited since"}); err != nil {
		t.Fatal(err)
	}
	before, lookups := databasetest.Snapshot(t, h.pool, importTables...), h.metadata.matchCount()
	importAll()
	if after := databasetest.Snapshot(t, h.pool, importTables...); !maps.Equal(before, after) {
		t.Errorf("before = %v\nafter = %v", before, after)
	}
	if h.metadata.matchCount() != lookups {
		t.Error("imported albums were looked up again")
	}
}

func TestReviewerProblemsKeepTheAlbumPending(t *testing.T) {
	for name, reviewer := range map[string]string{"is not set": "", "no such user": "stranger"} {
		t.Run(name, func(t *testing.T) {
			h := start(t)
			h.completer.LegacyReviewer = reviewer
			h.consume(TopicLegacyAlbums, "412", legacy(nil))
			item := h.pendingItem()
			if item.Status != "retrying" || !strings.Contains(item.Attempts[0], name) {
				t.Errorf("pending item = %+v", item)
			}
			h.counts(map[string]int{"legacy_albums": 0, "reviews": 0})
			if h.metadata.matchCount() != 0 {
				t.Error("looked up an album whose review has no owner")
			}
			h.completer.LegacyReviewer = "owner"
			h.retry()
			h.counts(map[string]int{"legacy_albums": 1, "reviews": 1})
		})
	}
}

func TestSecondLegacyReviewOfAReleaseIsKeptPending(t *testing.T) {
	h := start(t)
	h.consume(TopicLegacyAlbums, "412", legacy(nil))
	h.consume(TopicLegacyAlbums, "413", legacy(map[string]any{"legacy_id": 413, "score": 40, "review": "Another opinion"}))
	item := h.pendingItem()
	if item.MessageKey != "413" || !strings.Contains(item.Attempts[0], "different review") {
		t.Errorf("pending item = %+v", item)
	}
	if reviews := h.reviews(); len(reviews) != 1 || reviews[0].Score != 87 {
		t.Errorf("reviews = %+v", reviews)
	}
	h.counts(map[string]int{"legacy_albums": 1})
}
