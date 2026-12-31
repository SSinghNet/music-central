package apitest

import (
	"sync"
	"testing"

	"github.com/SSinghNet/music-central/internal/database/databasetest"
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
