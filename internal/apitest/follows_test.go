package apitest

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SSinghNet/music-central/internal/database/databasetest"
	"github.com/SSinghNet/music-central/internal/database/db"
)

func (a *API) follow(token string, users ...string) {
	a.t.Helper()
	for _, user := range users {
		a.Expect(200, "PUT", "/v1/me/following/"+user, token, nil)
	}
}

func TestFollowing(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	avery, blake, casey, robin := api.User("avery"), api.User("blake"), api.User("casey"), api.User("robin")
	token, blakeToken := api.Login("avery"), api.Login("blake")
	state := func(token, user string, following, followedBy bool) {
		t.Helper()
		got := api.Expect(200, "GET", "/v1/me/following/"+user, token, nil)
		equal(t, "state", []any{got.Get("following"), got.Get("followed_by")}, []bool{following, followedBy})
	}
	names := func(user, side string) []string {
		return texts(api.Items("/v1/users/"+user+"/"+side, "users", ""), "username")
	}
	counts := func(user string, followers, following int) {
		t.Helper()
		profile := api.Expect(200, "GET", "/v1/users/"+user, "", nil)
		equal(t, "counts", []any{profile.Get("profile.follower_count"), profile.Get("profile.following_count")}, []int{followers, following})
	}

	state(token, blake, false, false)
	api.follow(token, blake, casey, blake, robin)
	state(token, blake, true, false)
	state(blakeToken, avery, false, true)
	api.follow(blakeToken, casey)
	equal(t, "following, newest first", names(avery, "following"), []string{"robin", "casey", "blake"})
	equal(t, "followers, newest first", names(casey, "followers"), []string{"blake", "avery"})
	equal(t, "followers of a disabled user", names(robin, "followers"), []string{"avery"})
	equal(t, "nobody", len(names(avery, "followers")), 0)
	counts(avery, 0, 3)
	counts(casey, 2, 0)
	equal(t, "count in the admin's list", api.Items("/v1/admin/users?q=casey", "users", api.Login("admin"))[0].Get("profile.follower_count"), 2)
	equal(t, "own count", api.Expect(200, "GET", "/v1/me", token, nil).Get("profile.following_count"), 3)
	for path, want := range map[string]int{"/v1/users/" + avery + "/following": 3, "/v1/users/" + casey + "/followers": 2} {
		equal(t, path, texts(api.Walk(path, "users", "", 1), "id"), texts(api.Items(path, "users", ""), "id"))
		equal(t, "total of "+path, api.Expect(200, "GET", path, "", nil).Get("total_size"), want)
	}

	for range 2 {
		api.Expect(200, "DELETE", "/v1/me/following/"+blake, token, nil)
	}
	state(token, blake, false, false)
	counts(blake, 0, 1)
	api.ExpectError(failedCondition, "", "PUT", "/v1/me/following/"+avery, token, nil)
	state(token, avery, false, false)
	for _, method := range []string{"PUT", "DELETE", "GET"} {
		api.ExpectError(notFound, "", method, "/v1/me/following/"+absentID, token, nil)
		api.ExpectError(unauthenticated, "", method, "/v1/me/following/"+blake, "", nil)
	}
}

func TestParallelFollowsCountOnce(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	token, path := api.Login("avery"), "/v1/me/following/"+api.User("blake")
	var group sync.WaitGroup
	for range 8 {
		group.Go(func() { equal(t, "follow", api.Call("PUT", path, token, nil).Status, 200) })
	}
	group.Wait()
	equal(t, "follows", databasetest.Count(t, api.Pool, "follows"), 1)
}

func (a *API) feed(token string) []string {
	a.t.Helper()
	return a.describeFeed(a.Items("/v1/me/feed?page_size=100", "activities", token))
}

func (a *API) describeFeed(activities []Response) []string {
	out := []string{}
	for _, activity := range activities {
		if list := activity.Text("list.name"); list != "" {
			equal(a.t, "list's time", activity.Text("happened_at"), activity.Text("list.created_at"))
			equal(a.t, "list's ID", activity.Text("id"), activity.Text("list.id"))
			out = append(out, "list "+list)
			continue
		}
		equal(a.t, "review's time", activity.Text("happened_at"), activity.Text("review.created_at"))
		equal(a.t, "review's ID", activity.Text("id"), activity.Text("review.id"))
		out = append(out, activity.Text("review.user.username")+" "+activity.Text("review.release.title"))
	}
	return out
}

func TestFeed(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	reader, token := api.CreateUser("reader")
	first, firstToken := api.CreateUser("first")
	_, strangerToken := api.CreateUser("stranger")
	second, secondToken := api.CreateUser("second")
	equal(t, "feed without follows", api.feed(token), []string{})
	albums := api.AddAlbums(newAlbum{title: "One", artist: "A"}, newAlbum{title: "Two", artist: "A"}, newAlbum{title: "Three", artist: "A"})
	review := func(token, release string, score int) {
		t.Helper()
		api.Expect(200, "PUT", "/v1/releases/"+release+"/review", token, object{"score": score})
	}
	list := func(token, name string, releases ...string) string {
		t.Helper()
		id := api.Expect(200, "POST", "/v1/lists", token, object{"name": name}).Text("list.id")
		for _, release := range releases {
			api.Expect(200, "POST", "/v1/lists/"+id+"/items", token, object{"release_id": release})
		}
		return id
	}
	review(firstToken, albums[0], 10)
	list(secondToken, "Filled", albums[0])
	empty := list(firstToken, "Empty")
	review(secondToken, albums[1], 20)
	review(strangerToken, albums[1], 30)
	review(token, albums[1], 30)
	review(firstToken, albums[2], 40)
	api.Expect(200, "PUT", "/v1/releases/"+albums[1]+"/listened", firstToken, nil)
	api.follow(token, first, second)
	want := []string{"first Three", "second Two", "list Filled", "first One"}
	equal(t, "feed", api.feed(token), want)
	equal(t, "feed of the followed", api.feed(firstToken), []string{})

	review(firstToken, albums[0], 99)
	equal(t, "feed after editing a review", api.feed(token), want)
	page := api.Expect(200, "GET", "/v1/me/feed?page_size=2", token, nil)
	equal(t, "first page", api.describeFeed(items(page, "activities")), want[:2])
	review(firstToken, albums[1], 50)
	next := api.Expect(200, "GET", with("/v1/me/feed", "page_size", "2", "page_token", page.Text("next_page_token")), token, nil)
	equal(t, "second page after a new review", api.describeFeed(items(next, "activities")), want[2:])
	equal(t, "end", next.Text("next_page_token"), "")

	api.Expect(200, "POST", "/v1/lists/"+empty+"/items", firstToken, object{"release_id": albums[0]})
	equal(t, "feed with the list filled", api.feed(token), []string{"first Two", "first Three", "second Two", "list Empty", "list Filled", "first One"})
	api.Expect(200, "DELETE", "/v1/me/following/"+first, token, nil)
	equal(t, "feed after unfollowing", api.feed(token), []string{"second Two", "list Filled"})
	equal(t, "reader's profile", api.Expect(200, "GET", "/v1/users/"+reader, "", nil).Get("profile.following_count"), 1)
	for _, bad := range []string{"x", pageToken("0"), pageToken("2026-01-01T00:00:00Z"), pageToken("2026-01-01T00:00:00Z x"), pageToken("x " + absentID)} {
		api.ExpectError(invalidArgument, "page_token", "GET", with("/v1/me/feed", "page_token", bad), token, nil)
	}
	api.ExpectError(invalidArgument, "page_size", "GET", "/v1/me/feed?page_size=-1", token, nil)
}

func TestFeedPagesSplitEntriesOfOneMoment(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	_, token := api.CreateUser("reader")
	moment := time.Date(2020, 5, 1, 12, 0, 0, 123456000, time.UTC)
	releases := api.AddAlbums(newAlbum{title: "One", artist: "A"}, newAlbum{title: "Two", artist: "A"}, newAlbum{title: "Three", artist: "A"})
	for i := range 3 {
		id, _ := api.CreateUser(fmt.Sprint("writer", i))
		for _, release := range releases {
			api.Change(func(ctx context.Context, q *db.Queries) error {
				_, err := q.InsertLegacyReview(ctx, db.InsertLegacyReviewParams{
					ID: uuid.New(), UserID: uuid.MustParse(id), ReleaseID: uuid.MustParse(release), Score: 50, CreatedAt: moment, UpdatedAt: moment,
				})
				return err
			})
		}
		api.follow(token, id)
	}
	whole := texts(api.Items("/v1/me/feed", "activities", token), "id")
	equal(t, "entries", len(whole), 9)
	var paged []string
	next := ""
	for {
		page := api.Expect(200, "GET", with("/v1/me/feed", "page_size", "2", "page_token", next), token, nil)
		paged = append(paged, texts(items(page, "activities"), "id")...)
		if next = page.Text("next_page_token"); next == "" {
			break
		}
	}
	equal(t, "pages", paged, whole)
}
