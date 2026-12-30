package apitest

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SSinghNet/music-central/internal/database/databasetest"
	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/queue"
	"github.com/SSinghNet/music-central/internal/store"
)

const (
	failuresPath = "/v1/admin/queue-failures"
	retryPath    = failuresPath + "/retry"
	queuePrefix  = "BACKGROUND_QUEUE_KIND_"
)

func (a *API) fail(name queue.Name, ids ...string) {
	a.t.Helper()
	a.Change(func(ctx context.Context, q *db.Queries) error {
		for _, id := range ids {
			if err := queue.Fail(ctx, q, name, uuid.MustParse(id), errors.New("the reason")); err != nil {
				return err
			}
		}
		return nil
	})
}

func (a *API) queueCounts(kind string) []any {
	a.t.Helper()
	found := a.backgroundQueues()[queuePrefix+kind]
	return []any{found.Get("done"), found.Get("waiting"), found.Get("failed")}
}

func TestFailuresOfEveryQueueAreListedAndRetried(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	databasetest.ParkCover(t, api.Pool, api.Data.Releases["blue"], "escalated", "NULL")
	admin, release, artist := api.Login("admin"), api.Release("loveless"), api.Artist("loveless")
	releaseID, coverID := uuid.MustParse(release), uuid.New()
	api.Change(func(ctx context.Context, q *db.Queries) error {
		if err := store.EditRecordLabels(ctx, q, releaseID, []store.RecordLabelChoice{{Name: "Creation"}}); err != nil {
			return err
		}
		return q.InsertCover(ctx, db.InsertCoverParams{ID: coverID, ReleaseID: releaseID, Source: "admin", ObjectKey: "images/covers/test"})
	})
	label := api.Expect(200, "GET", "/v1/releases/"+release, "", nil).Text("release.record_labels.0.id")
	databasetest.FinishQueues(t, api.Pool, releaseID)

	for _, test := range []struct {
		name                 queue.Name
		kind, id, title      string
		release, artist, tag string
	}{
		{queue.ArtistDetails, "ARTIST_DETAILS", artist, "my bloody valentine", "", artist, ""},
		{queue.ArtistPhotos, "ARTIST_PHOTOS", artist, "my bloody valentine", "", artist, ""},
		{queue.ReleaseLabels, "RELEASE_LABELS", release, "Loveless", release, "", ""},
		{queue.ReleaseDetails, "RELEASE_DETAILS", release, "Loveless", release, "", ""},
		{queue.LabelDetails, "LABEL_DETAILS", label, "Creation", "", "", label},
		{queue.SmallCovers, "SMALL_COVERS", coverID.String(), "Loveless", release, "", ""},
	} {
		before := api.queueCounts(test.kind)
		api.fail(test.name, test.id)
		equal(t, test.kind+" with a failure", api.queueCounts(test.kind), []any{before[0].(float64) - 1, before[1], 1})
		listed := api.Expect(200, "GET", failuresPath+"?kind="+queuePrefix+test.kind, admin, nil)
		got := items(listed, "failures")
		if len(got) != 1 || listed.Get("total_size") != 1.0 {
			t.Fatalf("%s failures = %s", test.kind, listed.Raw)
		}
		equal(t, test.kind, []any{got[0].Text("id"), got[0].Text("name"), got[0].Text("release_id"), got[0].Text("artist_id"), got[0].Text("record_label_id"), got[0].Text("pending_item_id"), got[0].Text("error")},
			[]any{test.id, test.title, test.release, test.artist, test.tag, "", "the reason"})
		if since := time.Since(api.Time(got[0].Text("failed_at"))); since < 0 || since > time.Minute {
			t.Errorf("%s failed %s ago", test.kind, since)
		}
		equal(t, "retried", api.Expect(200, "POST", retryPath, admin, object{"kind": queuePrefix + test.kind, "ids": []string{test.id}}).Get("retried_count"), 1)
		equal(t, test.kind+" after the retry", api.queueCounts(test.kind), []any{before[0].(float64) - 1, before[1].(float64) + 1, 0})
	}

	covers := api.Items(failuresPath+"?kind="+queuePrefix+"COVERS", "failures", admin)
	equal(t, "failed covers", len(covers), api.queueCounts("COVERS")[2])
	if len(covers) != 2 || covers[0].Text("release_id") != api.Release("blue") || covers[0].Text("name") != "Blue" || covers[0].Text("pending_item_id") != covers[0].Text("id") {
		t.Fatalf("covers = %v", covers)
	}
	before := api.queueCounts("COVERS")
	equal(t, "retried covers", api.Expect(200, "POST", retryPath, admin, object{"kind": queuePrefix + "COVERS", "all": true}).Get("retried_count"), 2)
	equal(t, "covers after the retry", api.queueCounts("COVERS"), []any{before[0], before[1].(float64) + 2, 0})
	equal(t, "status", api.Expect(200, "GET", "/v1/admin/pending/"+covers[0].Text("id"), admin, nil).Text("item.status"), "PENDING_STATUS_RETRYING")
}

func TestQueueFailuresArePagedAndRetriedByChoice(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	admin := api.Login("admin")
	var ids []string
	for _, id := range api.Data.Releases {
		ids = append(ids, id.String())
	}
	api.fail(queue.ReleaseLabels, ids...)
	path := failuresPath + "?kind=" + queuePrefix + "RELEASE_LABELS"
	listed := texts(api.Walk(path, "failures", admin, 5), "id")
	equal(t, "failures", sorted(listed), sorted(ids))
	equal(t, "page 2", texts(api.Items(path+"&page_size=5&page=2", "failures", admin), "id"), listed[5:10])

	retry := func(body object) any {
		t.Helper()
		body["kind"] = queuePrefix + "RELEASE_LABELS"
		return api.Expect(200, "POST", retryPath, admin, body).Get("retried_count")
	}
	equal(t, "chosen", retry(object{"ids": []string{ids[0], ids[1], absentID}}), 2)
	equal(t, "chosen again", retry(object{"ids": []string{ids[0]}}), 0)
	left := texts(api.Items(path+"&page_size=100", "failures", admin), "id")
	if len(left) != len(ids)-2 || slices.Contains(left, ids[0]) {
		t.Errorf("left = %v", left)
	}
	equal(t, "all", retry(object{"all": true}), len(ids)-2)
	equal(t, "none", retry(object{"all": true}), 0)
}

func TestQueueFailureRequestsAreChecked(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	admin, kind := api.Login("admin"), queuePrefix+"COVERS"
	api.ExpectError(invalidArgument, "kind", "GET", failuresPath, admin, nil)
	api.ExpectError(invalidArgument, "page_size", "GET", failuresPath+"?page_size=-1&kind="+kind, admin, nil)
	api.ExpectError(invalidArgument, "kind", "POST", retryPath, admin, object{"all": true})
	api.ExpectError(invalidArgument, "ids", "POST", retryPath, admin, object{"kind": kind})
	api.ExpectError(invalidArgument, "ids", "POST", retryPath, admin, object{"kind": kind, "all": true, "ids": []string{absentID}})
	api.ExpectError(invalidArgument, "ids", "POST", retryPath, admin, object{"kind": kind, "ids": []string{"x"}})
	api.ExpectError(invalidArgument, "ids", "POST", retryPath, admin, object{"kind": kind, "ids": slices.Repeat([]string{absentID}, 101)})
	for token, status := range map[string]int{"": 401, api.Login("avery"): 403} {
		equal(t, "list", api.Call("GET", failuresPath+"?kind="+kind, token, nil).Status, status)
		equal(t, "retry", api.Call("POST", retryPath, token, object{"kind": kind, "all": true}).Status, status)
	}
}

func TestEditingADescriptionEndsTheSearchForIt(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	admin, release := api.Login("admin"), api.Release("loveless")
	databasetest.LoseDescription(t, api.Pool, uuid.MustParse(release))
	api.fail(queue.ReleaseDetails, release)
	equal(t, "failed", api.queueCounts("RELEASE_DETAILS")[2], 1)
	api.Expect(200, "PATCH", "/v1/admin/releases/"+release, admin, object{"title": "Loveless"})
	equal(t, "failed after another edit", api.queueCounts("RELEASE_DETAILS")[2], 1)
	api.Expect(200, "PATCH", "/v1/admin/releases/"+release, admin, object{"description": object{"text": "By hand"}})
	equal(t, "failed after the edit", api.queueCounts("RELEASE_DETAILS")[2], 0)
}

func TestResettingAnArtistClearsItsFailure(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	admin, artist := api.Login("admin"), api.Artist("loveless")
	api.fail(queue.ArtistDetails, artist)
	api.Expect(200, "POST", "/v1/admin/artists/"+artist+"/edits/reset", admin, object{"fields": []string{"ARTIST_FIELD_BIO"}})
	equal(t, "failed", api.queueCounts("ARTIST_DETAILS")[2], 0)
}

func TestFailuresOfUnusedArtistsAndLabelsAreLeftOut(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	admin, artist, release := api.Login("admin"), api.Artist("loveless"), api.Data.Releases["loveless"]
	api.Change(func(ctx context.Context, q *db.Queries) error {
		return store.EditRecordLabels(ctx, q, release, []store.RecordLabelChoice{{Name: "Creation"}})
	})
	label := api.Expect(200, "GET", "/v1/releases/"+release.String(), "", nil).Text("release.record_labels.0.id")
	databasetest.FinishQueues(t, api.Pool, release)
	api.fail(queue.ArtistDetails, artist)
	api.fail(queue.LabelDetails, label)
	expect := func(when string, want int) {
		t.Helper()
		for _, kind := range []string{"ARTIST_DETAILS", "LABEL_DETAILS"} {
			listed := api.Expect(200, "GET", failuresPath+"?kind="+queuePrefix+kind, admin, nil)
			equal(t, kind+" "+when, []any{api.queueCounts(kind)[2], len(items(listed, "failures")), listed.Get("total_size")}, []any{want, want, want})
		}
	}
	expect("in use", 1)
	databasetest.ForgetCreditsAndLabels(t, api.Pool)
	expect("unused", 0)
	for kind, id := range map[string]string{"ARTIST_DETAILS": artist, "LABEL_DETAILS": label} {
		for _, body := range []object{{"all": true}, {"ids": []string{id}}} {
			body["kind"] = queuePrefix + kind
			equal(t, kind+" retried", api.Expect(200, "POST", retryPath, admin, body).Get("retried_count"), 0)
		}
	}
}
