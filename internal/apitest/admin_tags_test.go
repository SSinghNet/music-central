package apitest

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sync"
	"testing"
	"time"

	centralv1 "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	metadatav1 "github.com/SSinghNet/music-contracts/gen/go/music/metadata/v1"
	"github.com/google/uuid"

	"github.com/SSinghNet/music-central/internal/database"
	"github.com/SSinghNet/music-central/internal/database/databasetest"
	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/ingest"
)

func (a *adminAPI) tagID(name string) string {
	a.t.Helper()
	tags, _ := a.Expect(200, "GET", "/v1/tags?page_size=100", "", nil).Get("tags").([]any)
	for _, tag := range tags {
		if tag.(map[string]any)["name"] == name {
			return tag.(map[string]any)["id"].(string)
		}
	}
	return ""
}

func TestAdminAddsAndRemovesReleaseTags(t *testing.T) {
	a := startAdmin(t, nil)
	loveless := a.Release("loveless")
	path := "releases/" + loveless + "/tags"
	added := a.do(200, "POST", path, map[string]any{"name": "  dreamy  "})
	if added.Text("tag.name") != "dreamy" || added.Text("tag.source") != "TAG_SOURCE_MANUAL" {
		t.Errorf("added = %s", added.Raw)
	}
	if again := a.do(200, "POST", path, map[string]any{"name": "DREAMY"}); again.Text("tag.id") != added.Text("tag.id") {
		t.Errorf("again = %s", again.Raw)
	}
	a.do(200, "POST", path, map[string]any{"name": "Shoegaze"})
	want := map[string]string{"dreamy": "TAG_SOURCE_MANUAL", "shoegaze": "TAG_SOURCE_MANUAL", "all-time favourites": "TAG_SOURCE_MANUAL"}
	if got := adminTags(a.release(loveless)); !maps.Equal(got, want) {
		t.Errorf("tags = %v", got)
	}
	a.do(200, "DELETE", path+"/"+added.Text("tag.id"), nil)
	a.do(404, "DELETE", path+"/"+added.Text("tag.id"), nil)
	a.do(400, "POST", path, map[string]any{"name": " "})
	a.do(404, "POST", "releases/"+adminMissing+"/tags", map[string]any{"name": "orphan"})
	if a.tagID("orphan") != "" {
		t.Error("a tag was created for a missing release")
	}
}

func TestAdminRenamesAndDeletesTags(t *testing.T) {
	a := startAdmin(t, nil)
	jazz := a.tagID("jazz")
	if got := a.do(200, "PATCH", "tags/"+jazz, map[string]any{"name": "Jazz"}); got.Text("tag.name") != "Jazz" || got.Get("tag.release_count") != 2.0 {
		t.Errorf("renamed = %s", got.Raw)
	}
	a.do(409, "PATCH", "tags/"+jazz, map[string]any{"name": "SHOEGAZE"})
	a.do(400, "PATCH", "tags/"+jazz, map[string]any{"name": ""})
	if got := a.do(200, "PATCH", "tags/"+jazz, map[string]any{}); got.Text("tag.name") != "Jazz" {
		t.Errorf("unchanged = %s", got.Raw)
	}
	a.do(404, "PATCH", "tags/"+adminMissing, map[string]any{"name": "x"})
	a.do(404, "PATCH", "tags/"+adminMissing, map[string]any{})
	a.do(200, "DELETE", "tags/"+jazz, nil)
	a.do(404, "DELETE", "tags/"+jazz, nil)
	if got := adminTags(a.release(a.Release("kind-of-blue"))); len(got) != 0 {
		t.Errorf("tags = %v", got)
	}
}

func TestAdminMergesTags(t *testing.T) {
	a := startAdmin(t, nil)
	from, into := a.tagID("100% headphones"), a.tagID("electronic")
	a.do(400, "POST", "tags/"+from+"/merge", map[string]any{"into_tag_id": from})
	a.do(400, "POST", "tags/"+from+"/merge", map[string]any{})
	a.do(404, "POST", "tags/"+from+"/merge", map[string]any{"into_tag_id": adminMissing})
	a.do(404, "POST", "tags/"+adminMissing+"/merge", map[string]any{"into_tag_id": into})
	if got := a.do(200, "POST", "tags/"+from+"/merge", map[string]any{"into_tag_id": into}); got.Text("tag.id") != into || got.Get("tag.release_count") != 5.0 {
		t.Errorf("merged = %s", got.Raw)
	}
	if a.tagID("100% headphones") != "" {
		t.Error("the merged tag still exists")
	}
	for release, source := range map[string]string{"burial": "TAG_SOURCE_MANUAL", "homogenic": "TAG_SOURCE_MUSICBRAINZ"} {
		if got := adminTags(a.release(a.Release(release)))["electronic"]; got != source {
			t.Errorf("%s is tagged by %q", release, got)
		}
	}
	a.do(200, "POST", "tags/"+a.tagID("shoegaze")+"/merge", map[string]any{"into_tag_id": a.tagID("all-time favourites")})
	if got := adminTags(a.release(a.Release("loveless"))); !maps.Equal(got, map[string]string{"all-time favourites": "TAG_SOURCE_MANUAL"}) {
		t.Errorf("manual tag became %v", got)
	}
}

func TestAdminOppositeMergesKeepOneTag(t *testing.T) {
	a := startAdmin(t, nil)
	jazz, dubstep := a.tagID("jazz"), a.tagID("dubstep")
	responses := a.race("POST", []string{"tags/" + jazz + "/merge", "tags/" + dubstep + "/merge"}, func(i int) any {
		return map[string]any{"into_tag_id": []string{dubstep, jazz}[i]}
	})
	if adminCountStatus(responses, 200) != 1 || adminCountStatus(responses, 404) != 1 {
		t.Errorf("responses = %v", responses)
	}
	if (a.tagID("jazz") == "") == (a.tagID("dubstep") == "") {
		t.Error("expected exactly one tag to remain")
	}
}

func (a *adminAPI) albumWithGenres(genres ...string) string {
	a.t.Helper()
	release := &metadatav1.Release{Id: uuid.NewString(), Title: "Tagged", PrimaryType: metadatav1.ReleaseType_RELEASE_TYPE_ALBUM}
	for _, genre := range genres {
		release.Genres = append(release.Genres, &metadatav1.Genre{Name: genre})
	}
	a.metadata.mu.Lock()
	a.metadata.releases[adminReleaseKey(release.Id, "")] = release
	a.metadata.mu.Unlock()
	return a.do(200, "POST", "releases", adminGroup(release.Id)).Text("release.id")
}

func (a *adminAPI) tagNames(release string) []string {
	a.t.Helper()
	return slices.Sorted(maps.Keys(adminTags(a.release(release))))
}

func TestLaterAlbumsGetRenamedMergedAndDeletedTagsAsTheAdminLeftThem(t *testing.T) {
	a := startAdmin(t, nil)
	genres := []string{"old name", "merged away", "unwanted", "kept"}
	first := a.albumWithGenres(genres...)
	renamed := a.tagID("old name")
	for _, name := range []string{"second name", "New Name"} {
		a.do(200, "PATCH", "tags/"+renamed, object{"name": name})
	}
	a.do(200, "POST", "tags/"+a.tagID("merged away")+"/merge", object{"into_tag_id": renamed})
	a.do(200, "DELETE", "tags/"+a.tagID("unwanted"), nil)
	want := []string{"New Name", "kept"}

	second := a.albumWithGenres("Old Name", "second name", "MERGED AWAY", "Unwanted", "kept")
	for _, release := range []string{first, second} {
		equal(t, "tags", a.tagNames(release), want)
		equal(t, "differences", len(a.diff(release)), 0)
		a.do(200, "POST", "releases/"+release+"/metadata-diff/apply", object{"fields": []string{"tags"}})
		equal(t, "tags after applying the comparison", a.tagNames(release), want)
	}
	for _, name := range []string{"old name", "Old Name", "second name", "merged away", "MERGED AWAY", "unwanted", "Unwanted"} {
		equal(t, "tag "+name, a.tagID(name), "")
	}

	a.do(200, "DELETE", "releases/"+first+"/tags/"+renamed, nil)
	equal(t, "difference of a removed tag", a.diff(first)["tags"], [2]any{[]any{"kept"}, []any{"New Name", "kept"}})
	a.do(200, "DELETE", "tags/"+renamed, nil)
	equal(t, "tags after deleting the target", a.tagNames(a.albumWithGenres(genres...)), []string{"kept"})
}

func TestAnAdminBringsADeletedTagBackByHand(t *testing.T) {
	a := startAdmin(t, nil)
	first := a.albumWithGenres("one", "two")
	a.do(200, "DELETE", "tags/"+a.tagID("one"), nil)
	a.do(200, "DELETE", "tags/"+a.tagID("two"), nil)
	equal(t, "tags while deleted", len(a.tagNames(a.albumWithGenres("one", "two"))), 0)

	a.do(200, "POST", "releases/"+first+"/tags", object{"name": "ONE"})
	equal(t, "tags after adding one", a.tagNames(a.albumWithGenres("one", "two")), []string{"ONE"})
	a.do(200, "PATCH", "tags/"+a.tagID("ONE"), object{"name": "two"})
	equal(t, "tags after naming another tag like it", a.tagNames(a.albumWithGenres("one", "two")), []string{"two"})
}

func TestAnOldNameOfATagFindsItUntilAnotherTagHasTheName(t *testing.T) {
	a := startAdmin(t, nil)
	release := a.albumWithGenres("first", "other")
	first := a.tagID("first")
	a.do(200, "PATCH", "tags/"+first, object{"name": "better"})
	equal(t, "typed old name", a.do(200, "POST", "releases/"+release+"/tags", object{"name": "First"}).Text("tag.id"), first)
	a.do(200, "PATCH", "tags/"+a.tagID("other"), object{"name": "first"})
	equal(t, "tags after the name was taken", a.tagNames(a.albumWithGenres("first")), []string{"first"})
	a.do(200, "PATCH", "tags/"+a.tagID("first"), object{"name": "other"})
	a.do(200, "PATCH", "tags/"+first, object{"name": "first"})
	equal(t, "tags after renaming back", a.tagNames(a.albumWithGenres("first", "better", "other")), []string{"first", "other"})
}

func TestTagsOfOldAlbumsFollowTheAdminsChanges(t *testing.T) {
	a := startAdmin(t, nil)
	release := a.albumWithGenres("renamed", "deleted")
	a.do(200, "PATCH", "tags/"+a.tagID("renamed"), object{"name": "better"})
	a.do(200, "DELETE", "tags/"+a.tagID("deleted"), nil)
	a.metadata.match = &metadatav1.ReleaseMatch{Release: &metadatav1.ReleaseSummary{Id: adminNewGroup}}
	worker := ingest.NewWorker(a.Pool, a.metadata, ingest.Completer{LegacyReviewer: "avery"}, ingest.DefaultTiming)
	message := `{"legacy_id": 901, "name": "New Album", "artists": ["New Artist"], "release_date": "2020-01-02", "score": 70, "review": "",
		"tags": ["Renamed", "deleted", "own"], "created_at": "2024-01-02T03:04:05Z", "updated_at": "2024-02-03T04:05:06Z"}`
	if err := worker.Consume(t.Context(), ingest.TopicLegacyAlbums, []byte("901"), []byte(message)); err != nil {
		t.Fatal(err)
	}
	imported := a.do(200, "POST", "releases", adminGroup(adminNewGroup)).Text("release.id")
	equal(t, "tags", a.tagNames(imported), []string{"better", "new genre", "own"})
	equal(t, "tags of the first album", a.tagNames(release), []string{"better"})
}

func TestTagChangesWinOverAlbumsSavedAtTheSameTime(t *testing.T) {
	a := startAdmin(t, nil)
	for range 5 {
		a.albumWithGenres("contested")
		var ready, done sync.WaitGroup
		start := make(chan struct{})
		tag := a.tagID("contested")
		for range 4 {
			ready.Add(1)
			done.Go(func() {
				ready.Done()
				<-start
				a.albumWithGenres("contested")
			})
		}
		ready.Wait()
		close(start)
		a.do(200, "DELETE", "tags/"+tag, nil)
		done.Wait()
		equal(t, "deleted tag", a.tagID("contested"), "")
		a.do(200, "POST", "releases/"+a.Release("blue")+"/tags", object{"name": "contested"})
	}
}

func TestAddingATagLocksTheReleaseBeforeTheTagNames(t *testing.T) {
	a := startAdmin(t, nil)
	release := a.Release("blue")
	added := make(chan int, 1)
	a.Change(func(ctx context.Context, q *db.Queries) error {
		if _, err := q.LockRelease(ctx, uuid.MustParse(release)); err != nil {
			return err
		}
		go func() {
			added <- a.Call("POST", "/v1/admin/releases/"+release+"/tags", a.token, object{"name": "by hand"}).Status
		}()
		time.Sleep(300 * time.Millisecond)
		limited, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		if err := database.InTransaction(limited, a.Pool, func(other *db.Queries) error { return other.KeepOldTagNames(limited) }); err != nil {
			t.Errorf("the names of tags are locked while the release is waited for: %v", err)
		}
		return nil
	})
	equal(t, "status", <-added, 200)
	equal(t, "tag", a.tagID("by hand") != "", true)
	a.do(404, "POST", "releases/"+absentID+"/tags", object{"name": "nowhere"})
	equal(t, "tag of an unknown release", a.tagID("nowhere"), "")
}

func TestAddingATagDoesNotBlockAMergeThatIsAheadOfIt(t *testing.T) {
	a := startAdmin(t, nil)
	release := a.albumWithGenres("from")
	a.albumWithGenres("to")
	from, to := a.tagID("from"), a.tagID("to")
	merged, added := make(chan int, 1), make(chan int, 1)
	a.Change(func(ctx context.Context, q *db.Queries) error {
		if err := q.KeepOldTagNames(ctx); err != nil {
			return err
		}
		go func() {
			merged <- a.Call("POST", "/v1/admin/tags/"+from+"/merge", a.token, object{"into_tag_id": to}).Status
		}()
		time.Sleep(300 * time.Millisecond)
		go func() {
			added <- a.Call("POST", "/v1/admin/releases/"+release+"/tags", a.token, object{"name": "by hand"}).Status
		}()
		time.Sleep(300 * time.Millisecond)
		databasetest.CheckReleaseCanBeReferenced(t, a.Pool, uuid.MustParse(release))
		return nil
	})
	equal(t, "merge status", <-merged, 200)
	equal(t, "add status", <-added, 200)
	equal(t, "tags", a.tagNames(release), []string{"by hand", "to"})
}

func TestAdminIngestStatus(t *testing.T) {
	a := startAdmin(t, nil)
	got := a.do(200, "GET", "ingest", nil)
	if got.Len("lag") != 0 || got.Get("lag_unavailable") != true || got.Len("sources") != 5 || got.Get("retrying_count") != 1.0 || got.Get("escalated_count") != 3.0 ||
		got.Text("sources.2.source") != "Pitchfork" || got.Text("sources.2.releases") != "3" {
		t.Errorf("status = %s", got.Raw)
	}
	a = startAdmin(t, adminLag{topics: []*centralv1.TopicLag{{Topic: "releases", Messages: 7}}})
	if got := a.do(200, "GET", "ingest", nil); got.Text("lag.0.topic") != "releases" || got.Text("lag.0.messages") != "7" || got.Get("lag_unavailable") != false {
		t.Errorf("lag = %s", got.Raw)
	}
	a = startAdmin(t, adminLag{err: errors.New("no broker")})
	if got := a.do(200, "GET", "ingest", nil); got.Get("lag_unavailable") != true || got.Len("lag") != 0 || got.Len("sources") != 5 || got.Get("escalated_count") != 3.0 {
		t.Errorf("status without Kafka = %s", got.Raw)
	}
}

func TestAdminEndpointsNeedAnAdmin(t *testing.T) {
	a := startAdmin(t, nil)
	user, release, tag := a.Login("avery"), a.Release("loveless"), a.tagID("jazz")
	for _, endpoint := range []struct{ method, path string }{
		{"GET", "pending"}, {"GET", "pending/" + adminMissing}, {"POST", "pending/" + adminMissing + "/resolve"},
		{"POST", "pending/" + adminMissing + "/retry"}, {"POST", "pending/" + adminMissing + "/dismiss"},
		{"GET", "metadata/search?q=x"}, {"POST", "releases"}, {"GET", "releases/" + release + "/metadata-diff"},
		{"POST", "releases/" + release + "/metadata-diff/apply"}, {"PATCH", "releases/" + release}, {"POST", "releases/" + release + "/rematch"},
		{"POST", "releases/" + release + "/tags"}, {"DELETE", "releases/" + release + "/tags/" + tag},
		{"PATCH", "tags/" + tag}, {"DELETE", "tags/" + tag}, {"POST", "tags/" + tag + "/merge"}, {"GET", "ingest"},
		{"POST", "pending/dismiss"}, {"POST", "pending/" + adminMissing + "/restore"}, {"DELETE", "releases/" + release},
		{"PATCH", "artists/" + adminMissing}, {"PUT", "artists/" + adminMissing + "/image"}, {"DELETE", "artists/" + adminMissing + "/image"},
		{"GET", "users/" + adminMissing}, {"DELETE", "users/" + adminMissing + "/picture"}, {"DELETE", "users/" + adminMissing + "/login-block"},
	} {
		a.Expect(401, endpoint.method, "/v1/admin/"+endpoint.path, "", nil)
		a.Expect(403, endpoint.method, "/v1/admin/"+endpoint.path, user, nil)
	}
	if a.metadata.lookups != 0 {
		t.Errorf("music-metadata was called %d times", a.metadata.lookups)
	}
}
