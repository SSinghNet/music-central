package apitest

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SSinghNet/music-central/internal/database/db"
)

func TestAdminDismissesManyAndRestores(t *testing.T) {
	a := startAdmin(t, nil)
	one := a.addEscalated("unmatched_release", "releases", "a", `{"name": "One"}`)
	two := a.addPending(db.InsertPendingItemParams{Kind: "unmatched_release", Status: "resolved", Topic: "releases", MessageKey: "b", Payload: []byte(`{}`)})
	retrying := a.findPending("Unreleased Demo")
	a.do(200, "POST", "pending/"+retrying+"/retry", nil)
	left := a.addEscalated("unmatched_release", "releases", "c", `{}`)

	body := object{"ids": []string{one, two, retrying, retrying, absentID}}
	equal(t, "dismissed", a.do(200, "POST", "pending/dismiss", body).Get("dismissed_count"), 2)
	equal(t, "dismissed again", a.do(200, "POST", "pending/dismiss", body).Get("dismissed_count"), 0)
	for id, want := range map[string]string{one: "DISMISSED", two: "RESOLVED", retrying: "DISMISSED", left: "ESCALATED"} {
		equal(t, "status", a.pendingStatus(id), "PENDING_STATUS_"+want)
	}
	for _, wrong := range []object{{}, {"ids": []string{"nope"}}, {"ids": strings.Split(strings.Repeat(absentID+",", 100)+absentID, ",")}} {
		a.ExpectError(invalidArgument, "ids", "POST", "/v1/admin/pending/dismiss", a.token, wrong)
	}

	restored := a.do(200, "POST", "pending/"+one+"/restore", nil)
	equal(t, "restored status", restored.Text("item.status"), "PENDING_STATUS_ESCALATED")
	equal(t, "restored title", restored.Text("item.original.title"), "One")
	equal(t, "retry after restoring", a.do(200, "POST", "pending/"+one+"/retry", nil).Text("item.status"), "PENDING_STATUS_RETRYING")
	for _, id := range []string{one, two, left} {
		a.ExpectError(failedCondition, "", "POST", "/v1/admin/pending/"+id+"/restore", a.token, object{})
	}
	a.do(404, "POST", "pending/"+adminMissing+"/restore", nil)
}

func TestAMissingCoverIsRestoredOnlyWhileMissing(t *testing.T) {
	a := startAdmin(t, nil)
	item := items(a.do(200, "GET", "pending?kinds=PENDING_KIND_MISSING_COVER", nil), "items")[0]
	id, release := item.Text("id"), uuid.MustParse(item.Text("release_id"))
	a.do(200, "POST", "pending/"+id+"/dismiss", nil)
	a.do(200, "POST", "pending/"+id+"/restore", nil)
	a.do(200, "POST", "pending/"+id+"/dismiss", nil)
	a.Change(func(ctx context.Context, q *db.Queries) error {
		return q.InsertCover(ctx, db.InsertCoverParams{ID: uuid.New(), ReleaseID: release, Source: "admin", ObjectKey: "x"})
	})
	a.ExpectError(failedCondition, "", "POST", "/v1/admin/pending/"+id+"/restore", a.token, object{})
}

func TestRestoringAMissingCoverWaitsForACoverBeingAdded(t *testing.T) {
	a := startAdmin(t, nil)
	item := items(a.do(200, "GET", "pending?kinds=PENDING_KIND_MISSING_COVER", nil), "items")[0]
	id, release := item.Text("id"), uuid.MustParse(item.Text("release_id"))
	a.do(200, "POST", "pending/"+id+"/dismiss", nil)
	restored := make(chan int, 1)
	a.Change(func(ctx context.Context, q *db.Queries) error {
		if _, err := q.LockRelease(ctx, release); err != nil {
			return err
		}
		if err := q.InsertCover(ctx, db.InsertCoverParams{ID: uuid.New(), ReleaseID: release, Source: "admin", ObjectKey: "x"}); err != nil {
			return err
		}
		go func() { restored <- a.Call("POST", "/v1/admin/pending/"+id+"/restore", a.token, object{}).Status }()
		select {
		case status := <-restored:
			t.Errorf("restoring answered %d before the cover was saved", status)
			restored <- status
		case <-time.After(300 * time.Millisecond):
		}
		return q.ResolveMissingCover(ctx, &release)
	})
	equal(t, "restore status", <-restored, 400)
	equal(t, "missing cover", a.pendingStatus(id), "PENDING_STATUS_DISMISSED")
}

func TestRestoringAnOpenItemDoesNotWaitForItsRelease(t *testing.T) {
	a := startAdmin(t, nil)
	release := uuid.MustParse(a.AddAlbums(newAlbum{title: "Busy", artist: "Someone"})[0])
	item := a.addPending(db.InsertPendingItemParams{Kind: "review_without_score", Status: "escalated", ReleaseID: &release, Payload: []byte(`{"name": "Busy"}`)})
	a.Change(func(ctx context.Context, q *db.Queries) error {
		if _, err := q.LockRelease(ctx, release); err != nil {
			return err
		}
		restored := make(chan int, 1)
		go func() { restored <- a.Call("POST", "/v1/admin/pending/"+item+"/restore", a.token, object{}).Status }()
		select {
		case status := <-restored:
			equal(t, "restore status", status, 400)
		case <-time.After(5 * time.Second):
			t.Error("restoring an open item waited for its release")
		}
		return nil
	})
}

func TestAdminSearchesPendingItems(t *testing.T) {
	a := startAdmin(t, nil)
	release := a.AddAlbums(newAlbum{title: "Homogenic", artist: "Björk"})[0]
	releaseID := uuid.MustParse(release)
	scraped := a.addEscalated("unmatched_release", "releases", "a", `{"name": "100% Homogenic", "artists": ["Zaphod", "Some_One"], "source": "NPR"}`)
	covers := a.addPending(db.InsertPendingItemParams{Kind: "missing_cover", Status: "escalated", ReleaseID: &releaseID})
	for i, odd := range []string{`{"name": 5, "artists": "Homogen"}`, `{"name": null, "artists": [null, {"a": 1}]}`, `[]`, `"text"`} {
		a.addEscalated("unmatched_release", "releases", string(rune('p'+i)), odd)
	}
	for query, want := range map[string][]string{
		"homogenic": {covers, scraped}, "BJORK homo": {covers}, "zaphod": {scraped}, "%": {scraped}, "some_one 100%": {scraped}, "missing": {}, "npr": {},
	} {
		got := a.do(200, "GET", with("pending", "q", query), nil)
		equal(t, "items for "+query, texts(items(got, "items"), "id"), want)
		equal(t, "total for "+query, got.Get("total_size"), len(want))
	}
	equal(t, "with a filter", a.do(200, "GET", "pending?q=homogenic&kinds=PENDING_KIND_MISSING_COVER", nil).Get("total_size"), 1)
	a.ExpectError(invalidArgument, "q", "GET", with("/v1/admin/pending", "q", strings.Repeat("a", 201)), a.token, nil)
}
