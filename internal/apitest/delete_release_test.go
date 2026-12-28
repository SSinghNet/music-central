package apitest

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SSinghNet/music-central/internal/database/databasetest"
	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/ingest"
)

func TestAdminDeleteReleaseSaysWhatHoldsIt(t *testing.T) {
	a := startAdmin(t, nil)
	id := a.AddAlbums(newAlbum{title: "Held", artist: "Someone"})[0]
	releaseID := uuid.MustParse(id)
	_, token := a.CreateUser("holder")
	path := "releases/" + id
	refused := func(want ...string) {
		t.Helper()
		message := a.ExpectError(failedCondition, "", "DELETE", "/v1/admin/"+path, a.token, nil).Text("message")
		equal(t, "message", message, "the release was not deleted, because it is still used ("+strings.Join(want, ", ")+")")
		a.release(id)
	}
	a.Expect(200, "PUT", "/v1/releases/"+id+"/review", token, object{"score": 50})
	refused("reviews: 1")
	a.Expect(200, "PUT", "/v1/releases/"+id+"/listened", token, nil)
	list := a.Expect(200, "POST", "/v1/lists", token, object{"name": "x"}).Text("list.id")
	item := a.Expect(200, "POST", "/v1/lists/"+list+"/items", token, object{"release_id": id}).Text("item.id")
	waiting := a.addPending(db.InsertPendingItemParams{Kind: "review_without_score", Status: "escalated", Topic: "legacy-albums", MessageKey: "7", ReleaseID: &releaseID})
	refused("reviews: 1", "listened marks: 1", "list entries: 1", "open pending items: 1")
	a.Expect(200, "DELETE", "/v1/releases/"+id+"/review", token, nil)
	a.Expect(200, "DELETE", "/v1/lists/"+list+"/items/"+item, token, nil)
	refused("listened marks: 1", "open pending items: 1")
	a.Expect(200, "DELETE", "/v1/releases/"+id+"/listened", token, nil)
	a.Expect(200, "PUT", "/v1/releases/"+id+"/to-listen", token, nil)
	refused("to-listen entries: 1", "open pending items: 1")
	a.Expect(200, "DELETE", "/v1/releases/"+id+"/to-listen", token, nil)
	a.do(200, "POST", "pending/"+waiting+"/dismiss", nil)
	a.do(200, "DELETE", path, nil)
	a.Expect(404, "GET", "/v1/releases/"+id, "", nil)
	a.do(404, "DELETE", path, nil)
}

func TestADeletedReleaseIsNotImportedAgain(t *testing.T) {
	a := startAdmin(t, nil)
	id := a.AddAlbums(newAlbum{title: "Unwanted", artist: "Someone"})[0]
	releaseID := uuid.MustParse(id)
	published := time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)
	a.Change(func(ctx context.Context, q *db.Queries) error {
		for _, event := range []string{"direct", "resolved"} {
			if err := q.InsertNewMusic(ctx, db.InsertNewMusicParams{
				ID: uuid.New(), EventID: event, ReleaseID: releaseID, Source: "NPR", Link: "https://example.com/" + event, PublishDate: published, SpecialLabel: "Best",
			}); err != nil {
				return err
			}
		}
		return nil
	})
	resolved := a.addPending(db.InsertPendingItemParams{
		Kind: "unmatched_release", Status: "resolved", Topic: "releases", MessageKey: "resolved", ReleaseID: &releaseID,
		Payload: []byte(`{"id": "resolved", "name": "Unwnted", "artists": ["Someone"]}`),
	})
	a.do(200, "DELETE", "releases/"+id, nil)
	equal(t, "resolved item", a.pendingStatus(resolved), "PENDING_STATUS_DISMISSED")

	rows := databasetest.Count(t, a.Pool, "pending_items")
	worker := ingest.NewWorker(a.Pool, a.metadata, ingest.Completer{}, ingest.DefaultTiming)
	for _, event := range []string{"direct", "resolved"} {
		message := `{"id": "` + event + `", "name": "Unwanted", "artists": ["Someone"], "publish_date": "2026-12-01T09:30:00Z", "link": "https://example.com", "source": "NPR", "release_type": "album"}`
		if err := worker.Consume(t.Context(), ingest.TopicReleases, []byte(event), []byte(message)); err != nil {
			t.Fatal(err)
		}
	}
	equal(t, "lookups for a deleted release", a.metadata.lookups, 0)
	equal(t, "pending items", databasetest.Count(t, a.Pool, "pending_items"), rows)

	direct := a.findPending("Unwanted")
	got := a.do(200, "GET", "pending/"+direct+"?without_candidates=true", nil)
	for path, want := range map[string]any{
		"item.status": "PENDING_STATUS_DISMISSED", "item.source": "NPR", "item.link": "https://example.com/direct", "item.release_id": "",
		"item.original.artists": []string{"Someone"}, "item.original.type": "RELEASE_TYPE_ALBUM", "item.original.reference_date": object{"year": 2026, "month": 12, "day": 1},
	} {
		equal(t, path, got.Get(path), want)
	}
	a.do(200, "POST", "pending/"+direct+"/restore", nil)
	a.do(200, "POST", "pending/"+direct+"/resolve", adminGroup(adminNewGroup))
}

func TestConcurrentReviewAndDeleteLoseNothing(t *testing.T) {
	a := startAdmin(t, nil)
	token := a.Login("avery")
	for range 5 {
		id := a.AddAlbums(newAlbum{title: "Contested", artist: "Someone"})[0]
		done := make(chan int)
		go func() {
			done <- a.Call("PUT", "/v1/releases/"+id+"/review", token, object{"score": 50}).Status
		}()
		deleted, reviewed := a.Call("DELETE", "/v1/admin/releases/"+id, a.token, nil).Status, <-done
		if !(deleted == 200 && reviewed == 404) && !(deleted == 400 && reviewed == 200) {
			t.Errorf("delete = %d, review = %d", deleted, reviewed)
		}
	}
}
