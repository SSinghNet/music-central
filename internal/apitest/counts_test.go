package apitest

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/ingest"
	"github.com/SSinghNet/music-central/internal/server"
)

func TestProfilesCountReviewsAndLists(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	id, token := api.CreateUser("counter")
	expect := func(reviews, lists, listened int) {
		t.Helper()
		me := api.Expect(200, "GET", "/v1/me", token, nil)
		equal(t, "listened", me.Get("listened_count"), listened)
		equal(t, "total of the listened list", api.Expect(200, "GET", "/v1/me/listened", token, nil).Get("total_size"), listened)
		public := api.Expect(200, "GET", "/v1/users/"+id, "", nil)
		for name, profile := range map[string]any{"own": me.Get("profile"), "public": public.Get("profile")} {
			found := Response{Body: profile.(object)}
			equal(t, name+" reviews", found.Get("review_count"), reviews)
			equal(t, name+" lists", found.Get("list_count"), lists)
			equal(t, name+" profile tells what was listened to", found.Get("listened_count"), nil)
		}
	}
	expect(0, 0, 0)
	for _, release := range []string{"blue", "dummy"} {
		api.Expect(200, "PUT", "/v1/releases/"+api.Release(release)+"/listened", token, nil)
	}
	for _, release := range []string{"blue", "loveless"} {
		api.Expect(200, "PUT", "/v1/releases/"+api.Release(release)+"/review", token, object{"score": 70})
	}
	api.Expect(200, "POST", "/v1/lists", token, object{"name": "One"})
	expect(2, 1, 3)
	marked := map[string]any{}
	for _, row := range api.Items("/v1/me/listened", "releases", token) {
		marked[api.Keys([]string{row.Text("release.id")})[0]] = []any{row.Get("marked"), row.Get("reviewed")}
	}
	equal(t, "marked and reviewed", marked, map[string]any{"blue": []any{true, true}, "dummy": []any{true, false}, "loveless": []any{false, true}})
}

func TestListsShowTheirFirstCovers(t *testing.T) {
	t.Parallel()
	api := StartWith(t, server.Dependencies{Completer: ingest.Completer{}, ImagesURL: "https://images.test/"})
	_, token := api.CreateUser("curator")
	list := api.Expect(200, "POST", "/v1/lists", token, object{"name": "Covers"})
	equal(t, "covers of an empty list", list.Len("list.cover_urls"), 0)
	id := list.Text("list.id")
	releases := []string{"blue", "dummy", "loveless", "pink-moon", "kid-a", "ok-computer"}
	api.Change(func(ctx context.Context, q *db.Queries) error {
		for _, release := range releases {
			if release == "dummy" {
				continue
			}
			for _, name := range []string{"hidden", "shown"} {
				cover := uuid.New()
				if err := q.HideCovers(ctx, api.Data.Releases[release]); err != nil {
					return err
				}
				if err := q.InsertCover(ctx, db.InsertCoverParams{ID: cover, ReleaseID: api.Data.Releases[release], Source: "admin", ObjectKey: name + "/" + release}); err != nil {
					return err
				}
				if _, err := q.ShowCover(ctx, db.ShowCoverParams{ID: cover, ReleaseID: api.Data.Releases[release]}); err != nil {
					return err
				}
			}
		}
		return nil
	})
	for _, release := range releases {
		api.Expect(200, "POST", "/v1/lists/"+id+"/items", token, object{"release_id": api.Release(release)})
	}
	want := []string{"https://images.test/shown/blue", "https://images.test/shown/loveless", "https://images.test/shown/pink-moon", "https://images.test/shown/kid-a"}
	equal(t, "one list", api.Expect(200, "GET", "/v1/lists/"+id, "", nil).Get("list.cover_urls"), want)
	small := api.Expect(200, "GET", "/v1/lists/"+id, "", nil).Get("list.small_cover_urls")
	equal(t, "small covers without a small copy", small, want)
	equal(t, "own lists", api.Items("/v1/me/lists", "lists", token)[0].Get("list.cover_urls"), want)
	equal(t, "search", api.Items("/v1/search?q=covers&types=SEARCH_TYPE_LIST", "lists", "")[0].Get("cover_urls"), want)
}

func TestTagsAreSorted(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	byName := texts(api.Items("/v1/tags?page_size=100", "tags", ""), "name")
	equal(t, "by name", texts(api.Items("/v1/tags?page_size=100&sort=TAG_SORT_NAME", "tags", ""), "name"), byName)
	popular := api.Items("/v1/tags?page_size=100&sort=TAG_SORT_MOST_RELEASES", "tags", "")
	equal(t, "number of tags", len(popular), len(byName))
	for i := 1; i < len(popular); i++ {
		before, after := popular[i-1].Get("release_count").(float64), popular[i].Get("release_count").(float64)
		if before < after || (before == after && popular[i-1].Text("name") > popular[i].Text("name")) {
			t.Errorf("%s with %v comes before %s with %v", popular[i-1].Text("name"), before, popular[i].Text("name"), after)
		}
	}
	api.Expect(400, "GET", "/v1/tags?sort=99", "", nil)
}
