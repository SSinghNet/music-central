package apitest

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/store"
)

func (a *API) expectNumberedPages(path, key, id, token string, whole []string) {
	a.t.Helper()
	for _, size := range []int{2, 3} {
		var numbered []string
		for number := 1; len(numbered) < len(whole); number++ {
			rows := texts(a.Items(with(path, "page_size", fmt.Sprint(size), "page", fmt.Sprint(number)), key, token), id)
			if len(rows) == 0 {
				break
			}
			numbered = append(numbered, rows...)
		}
		equal(a.t, fmt.Sprintf("rows of %s by page number with page_size %d", path, size), numbered, whole)
	}
}

func TestPrivateAndAdminListsHavePageNumbers(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	admin := api.Login("admin")
	user, token := api.CreateUser("pager")
	for range 3 {
		api.Login("pager")
	}
	for _, key := range []string{"blue", "homogenic", "vespertine", "dummy"} {
		api.Expect(200, "PUT", "/v1/releases/"+api.Release(key)+"/listened", token, nil)
		api.Expect(200, "PUT", "/v1/releases/"+api.Release(key)+"/to-listen", token, nil)
		api.Expect(200, "POST", "/v1/lists", token, object{"name": key})
	}
	for i := range 4 {
		friend, friendToken := api.CreateUser(fmt.Sprintf("friend-%d", i))
		api.follow(token, friend)
		api.follow(friendToken, user)
	}
	api.Change(func(ctx context.Context, q *db.Queries) error {
		for i := range 4 {
			if err := q.SaveFinishedScrapeJob(ctx, db.SaveFinishedScrapeJobParams{
				ID: fmt.Sprintf("job %d", i), Status: "completed", Pages: 1, Sources: []byte("[]"), FinishedAt: time.Now().Add(time.Duration(i) * time.Minute),
			}); err != nil {
				return err
			}
			if err := q.InsertPendingItem(ctx, db.InsertPendingItemParams{
				ID: uuid.Must(uuid.NewV7()), Kind: "unmatched_release", Status: "escalated", Topic: "releases", MessageKey: fmt.Sprintf("paged %d", i), Payload: []byte("{}"),
			}); err != nil {
				return err
			}
		}
		return nil
	})
	for _, list := range []struct{ path, key, id, token string }{
		{"/v1/me/listened", "releases", "release.id", token},
		{"/v1/me/to-listen", "releases", "release.id", token},
		{"/v1/me/lists", "lists", "list.id", token},
		{"/v1/me/sessions", "sessions", "id", token},
		{"/v1/users/" + user + "/following", "users", "id", token},
		{"/v1/users/" + user + "/followers", "users", "id", token},
		{"/v1/admin/pending", "items", "id", admin},
		{"/v1/admin/scrape-jobs", "jobs", "id", admin},
	} {
		whole := texts(api.Walk(list.path, list.key, list.token, 100), list.id)
		if len(whole) < 4 || slices.Contains(whole, "") {
			t.Errorf("%s = %q, want at least 4 rows with IDs", list.path, whole)
		}
		api.expectNumberedPages(list.path, list.key, list.id, list.token, whole)
	}
}

func TestPagingVisitsEveryRowOnce(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	admin := api.Login("admin")
	avery := api.User("avery")
	for _, endpoint := range []struct {
		path, key, id string
		count         int
	}{
		{"/v1/releases", "releases", "id", len(api.Data.Releases)},
		{"/v1/releases?sort=RELEASE_SORT_OLDEST", "releases", "id", len(api.Data.Releases)},
		{"/v1/releases?sort=RELEASE_SORT_TITLE", "releases", "id", len(api.Data.Releases)},
		{"/v1/releases?sort=RELEASE_SORT_HIGHEST_SCORE", "releases", "id", len(api.Data.Releases)},
		{"/v1/releases?sort=RELEASE_SORT_RECENTLY_ADDED", "releases", "id", len(api.Data.Releases)},
		{"/v1/artists/" + api.Artist("kid-a") + "/releases", "releases", "id", 7},
		{"/v1/artists", "artists", "id", 17},
		{"/v1/tags", "tags", "id", 10},
		{"/v1/tags?sort=TAG_SORT_MOST_RELEASES", "tags", "id", 10},
		{"/v1/tags/" + api.Tag("alternative rock") + "/releases", "releases", "id", 7},
		{"/v1/search?q=radiohead&types=SEARCH_TYPE_RELEASE", "releases", "id", 7},
		{"/v1/search?q=a&types=SEARCH_TYPE_ARTIST", "artists", "id", 0},
		{"/v1/search?q=o&types=SEARCH_TYPE_TAG", "tags", "id", 0},
		{"/v1/search?q=r&types=SEARCH_TYPE_LIST", "lists", "id", 2},
		{"/v1/new-music", "items", "id", 7},
		{"/v1/releases/" + api.Release("ok-computer") + "/reviews", "reviews", "id", 3},
		{"/v1/users/" + avery + "/reviews", "reviews", "id", 12},
		{"/v1/users/" + avery + "/charts?year=1997", "entries", "release.id", 2},
		{"/v1/charts?year=1997", "entries", "release.id", 0},
		{"/v1/users/" + avery + "/lists", "lists", "id", 2},
		{"/v1/lists/" + api.List("radiohead") + "/items", "items", "id", 4},
		{"/v1/admin/users", "users", "profile.id", 6},
		{"/v1/reviews", "reviews", "id", 0},
		{"/v1/admin/reviews", "reviews", "id", 0},
		{"/v1/admin/reviews?q=radiohead", "reviews", "id", 0},
	} {
		t.Run(endpoint.path, func(t *testing.T) {
			api := api.in(t)
			whole := texts(api.Walk(endpoint.path, endpoint.key, admin, 100), endpoint.id)
			if len(whole) == 0 || endpoint.count > 0 && len(whole) != endpoint.count {
				t.Errorf("found %d rows, want %d", len(whole), endpoint.count)
			}
			if unique := slices.Compact(sorted(whole)); len(unique) != len(whole) || unique[0] == "" {
				t.Errorf("rows repeat or have no ID: %v", whole)
			}
			for _, size := range []int{1, 2, 3, len(whole)} {
				equal(t, fmt.Sprintf("rows with page_size %d", size), texts(api.Walk(endpoint.path, endpoint.key, admin, size), endpoint.id), whole)
			}
			firstPage := whole[:min(25, len(whole))]
			equal(t, "rows with page_size 0", texts(api.Items(with(endpoint.path, "page_size", "0"), endpoint.key, admin), endpoint.id), firstPage)
			equal(t, "rows with no page_size", texts(api.Items(endpoint.path, endpoint.key, admin), endpoint.id), firstPage)
			equal(t, "rows with page_size over 100", texts(api.Items(with(endpoint.path, "page_size", "2147483647"), endpoint.key, admin), endpoint.id), whole)

			api.expectNumberedPages(endpoint.path, endpoint.key, endpoint.id, admin, whole)
			equal(t, "rows on page 0", texts(api.Items(with(endpoint.path, "page", "0"), endpoint.key, admin), endpoint.id), firstPage)
			equal(t, "rows on a page beyond the end", len(api.Items(with(endpoint.path, "page", "1000"), endpoint.key, admin)), 0)
			for _, query := range [][]string{{"page", "-1"}, {"page", "2147483647"}, {"page", "2", "page_token", pageToken("1")}} {
				api.ExpectError(invalidArgument, "page", "GET", with(endpoint.path, query...), admin, nil)
			}

			beyond := api.Expect(200, "GET", with(endpoint.path, "page_token", pageToken("1000")), admin, nil)
			if beyond.Len(endpoint.key) != 0 || beyond.Get(endpoint.key) == nil || beyond.Text("next_page_token") != "" {
				t.Errorf("a page beyond the end = %s", beyond.Raw)
			}
			equal(t, "total beyond the end", beyond.Get(totalKey(endpoint.path, endpoint.key)), len(whole))
			for _, size := range []string{"-1", "-2147483648"} {
				api.ExpectError(invalidArgument, "page_size", "GET", with(endpoint.path, "page_size", size), admin, nil)
			}
			for _, size := range []string{"x", "1.5", "2147483648"} {
				api.ExpectError(invalidArgument, "", "GET", with(endpoint.path, "page_size", size), admin, nil)
			}
			for _, token := range []string{
				"!", "MQ==", "x", " ", "🎧", "\x00", pageToken("-1"), pageToken("x"), pageToken("1 OR 1=1"), pageToken("1000001"), pageToken("99999999999999999999"),
			} {
				api.ExpectError(invalidArgument, "page_token", "GET", with(endpoint.path, "page_token", token), admin, nil)
			}
		})
	}
}

func TestPagesHaveAtMostOneHundredRows(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	api.Change(func(ctx context.Context, q *db.Queries) error {
		for i := range 95 {
			if err := store.AddTag(ctx, q, api.Data.Releases["blue"], fmt.Sprintf("tag %d", i), "manual"); err != nil {
				return err
			}
		}
		return nil
	})
	for _, size := range []string{"100", "101", "5000"} {
		first := api.Expect(200, "GET", "/v1/tags?page_size="+size, "", nil)
		equal(t, "tags with page_size "+size, first.Len("tags"), 100)
		equal(t, "tags on the second page", len(api.Items(with("/v1/tags", "page_token", first.Text("next_page_token")), "tags", "")), 5)
	}
}

func TestTheLargestPageOfReviewsIsServed(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	_, token := api.CreateUser("wordy")
	text := strings.Repeat("🎧", 50_000)
	for _, id := range api.Data.Releases {
		api.Expect(200, "PUT", "/v1/releases/"+id.String()+"/review", token, object{"score": 50, "text_markdown": text})
	}
	user := api.Expect(200, "GET", "/v1/me", token, nil).Text("profile.id")
	resp := api.Call("GET", "/v1/users/"+user+"/reviews?page_size=100", "", nil)
	if resp.Status != 200 || resp.Len("reviews") != len(api.Data.Releases) {
		t.Fatalf("status = %d with %d reviews: %.200s", resp.Status, resp.Len("reviews"), resp.Raw)
	}
	equal(t, "text is unchanged", resp.Text("reviews.0.text_markdown") == text, true)
}
