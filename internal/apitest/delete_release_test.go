package apitest

import (
	"context"
	"strings"
	"testing"
	"time"

	metadatav1 "github.com/SSinghNet/music-contracts/gen/go/music/metadata/v1"
	"github.com/google/uuid"

	"github.com/SSinghNet/music-central/internal/database/databasetest"
	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/ingest"
	"github.com/SSinghNet/music-central/internal/server"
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

func TestADismissedOldReviewOutlivesItsRelease(t *testing.T) {
	t.Parallel()
	metadata := newAdminMetadata(t)
	metadata.match = &metadatav1.ReleaseMatch{Release: &metadatav1.ReleaseSummary{Id: adminNewGroup}}
	completer := ingest.Completer{LegacyReviewer: "avery"}
	a := StartWith(t, server.Dependencies{Metadata: metadata, Completer: completer})
	admin := a.Login("admin")
	worker := ingest.NewWorker(a.Pool, metadata, completer, ingest.DefaultTiming)
	releases, items := databasetest.Count(t, a.Pool, "releases"), databasetest.Count(t, a.Pool, "pending_items")
	const review = "Loud, then quiet."
	importAlbum := func() {
		t.Helper()
		message := `{"legacy_id": 900, "name": "New Album", "artists": ["New Artist"], "release_date": "2020-01-02", "score": null,
			"review": "` + review + `", "tags": ["old tag"], "created_at": "2024-01-02T03:04:05Z", "updated_at": "2024-02-03T04:05:06Z"}`
		if err := worker.Consume(t.Context(), ingest.TopicLegacyAlbums, []byte("900"), []byte(message)); err != nil {
			t.Fatal(err)
		}
	}
	item := ""
	check := func(when, kind, status string, addedReleases int) {
		t.Helper()
		equal(t, "pending items "+when, databasetest.Count(t, a.Pool, "pending_items"), items+1)
		equal(t, "releases "+when, databasetest.Count(t, a.Pool, "releases"), releases+addedReleases)
		got := a.Expect(200, "GET", "/v1/admin/pending/"+item+"?without_candidates=true", admin, nil)
		equal(t, "kind "+when, got.Text("item.kind"), "PENDING_KIND_"+kind)
		equal(t, "status "+when, got.Text("item.status"), "PENDING_STATUS_"+status)
		equal(t, "old review "+when, got.Text("item.original.review_markdown"), review)
		equal(t, "has a release "+when, got.Text("item.release_id") != "", addedReleases > 0)
	}
	change := func(action string, body object) Response {
		t.Helper()
		return a.Expect(200, "POST", "/v1/admin/pending/"+item+"/"+action, admin, body)
	}

	importAlbum()
	for _, found := range databasetest.PendingItems(t, a.Pool) {
		if found.MessageKey == "900" {
			item = found.ID.String()
		}
	}
	check("after the first import", "REVIEW_WITHOUT_SCORE", "ESCALATED", 1)
	change("dismiss", object{})
	importAlbum()
	check("after importing a dismissed album", "REVIEW_WITHOUT_SCORE", "DISMISSED", 1)

	release := a.Expect(200, "GET", "/v1/admin/pending/"+item, admin, nil).Text("item.release_id")
	a.Expect(200, "DELETE", "/v1/admin/releases/"+release, admin, nil)
	check("after deleting the release", "UNMATCHED_RELEASE", "DISMISSED", 0)
	importAlbum()
	check("after importing a deleted release", "UNMATCHED_RELEASE", "DISMISSED", 0)

	change("restore", object{})
	check("after restoring", "UNMATCHED_RELEASE", "ESCALATED", 0)
	change("retry", object{})
	for a.Expect(200, "GET", "/v1/admin/pending/"+item+"?without_candidates=true", admin, nil).Text("item.status") == "PENDING_STATUS_RETRYING" {
		if worked, err := worker.RetryOne(t.Context()); !worked || err != nil {
			t.Fatalf("retry = %v, %v", worked, err)
		}
	}
	check("after the retry", "REVIEW_WITHOUT_SCORE", "ESCALATED", 1)
	again := change("resolve", object{"score": 71}).Text("release.id")
	check("after resolving", "REVIEW_WITHOUT_SCORE", "RESOLVED", 1)
	saved := a.Items("/v1/releases/"+again+"/reviews", "reviews", "")
	equal(t, "reviews", len(saved), 1)
	equal(t, "review", saved[0].Text("text_markdown"), review)
	equal(t, "score", saved[0].Get("score"), 71)
	importAlbum()
	check("after importing a resolved album", "REVIEW_WITHOUT_SCORE", "RESOLVED", 1)
}

func TestRestoringAnOldReviewWhileItsReleaseIsDeletedKeepsIt(t *testing.T) {
	a := startAdmin(t, nil)
	for range 20 {
		release := uuid.MustParse(a.AddAlbums(newAlbum{title: "Contested", artist: "Someone"})[0])
		item := a.addPending(db.InsertPendingItemParams{
			Kind: "review_without_score", Status: "dismissed", Topic: ingest.TopicLegacyAlbums, MessageKey: uuid.NewString(), ReleaseID: &release,
			Payload: []byte(`{"name": "Contested", "artists": ["Someone"], "review": "Keep me."}`),
		})
		restored := make(chan int)
		go func() { restored <- a.Call("POST", "/v1/admin/pending/"+item+"/restore", a.token, object{}).Status }()
		deleted, answer := a.Call("DELETE", "/v1/admin/releases/"+release.String(), a.token, nil).Status, <-restored
		if !(deleted == 200 && (answer == 200 || answer == 404)) && !(deleted == 400 && answer == 200) {
			t.Errorf("delete = %d, restore = %d", deleted, answer)
		}
		kept := a.do(200, "GET", "pending/"+item+"?without_candidates=true", nil)
		equal(t, "old review", kept.Text("item.original.review_markdown"), "Keep me.")
	}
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
