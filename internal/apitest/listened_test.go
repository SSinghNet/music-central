package apitest

import (
	"fmt"
	"slices"
	"testing"
)

func TestListenedMarksArePrivateAndSetByHand(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	_, mine := api.CreateUser("listener")
	_, other := api.CreateUser("someone-else")
	equal(t, "before", len(api.Items("/v1/me/listened", "releases", mine)), 0)
	for _, key := range []string{"blue", "homogenic", "vespertine", "blue"} {
		api.Expect(200, "PUT", "/v1/releases/"+api.Release(key)+"/listened", mine, nil)
	}
	marked := api.Walk("/v1/me/listened", "releases", mine, 2)
	equal(t, "marked", api.Keys(texts(marked, "release.id")), []string{"vespertine", "homogenic", "blue"})
	for _, row := range marked {
		api.Time(row.Text("marked_at"))
		equal(t, "reviewed", row.Get("reviewed"), false)
	}
	equal(t, "seen by someone else", len(api.Items("/v1/me/listened", "releases", other)), 0)
	api.Expect(200, "DELETE", "/v1/releases/"+api.Release("homogenic")+"/listened", mine, nil)
	api.ExpectError(notFound, "", "DELETE", "/v1/releases/"+api.Release("homogenic")+"/listened", mine, nil)
	api.ExpectError(notFound, "", "PUT", "/v1/releases/"+absentID+"/listened", mine, nil)
	equal(t, "left", len(api.Items("/v1/me/listened", "releases", mine)), 2)
}

func (a *API) listenedAt(token, release string) any {
	a.t.Helper()
	return a.Items(statesOf(release), "states", token)[0].Get("listened_at")
}

func (a *API) listenedRows(token string) []string {
	a.t.Helper()
	rows := []string{}
	for _, row := range a.Walk("/v1/me/listened", "releases", token, 100) {
		rows = append(rows, fmt.Sprint(a.Keys([]string{row.Text("release.id")})[0], " ", row.Get("reviewed")))
	}
	return rows
}

func TestAReviewCountsAsListened(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	_, mine := api.CreateUser("listener")
	mark := func(method, key string) {
		api.Expect(200, method, "/v1/releases/"+api.Release(key)+"/listened", mine, nil)
	}
	review := func(key string) string {
		return api.Expect(200, "PUT", "/v1/releases/"+api.Release(key)+"/review", mine, object{"score": 50}).Text("review.created_at")
	}
	mark("PUT", "blue")
	marked := api.listenedAt(mine, api.Release("blue"))
	created := review("homogenic")
	mark("PUT", "vespertine")
	reviewOfBlue := review("blue")
	review("kid-a")
	equal(t, "rows", api.listenedRows(mine), []string{"kid-a true", "vespertine false", "homogenic true", "blue true"})
	equal(t, "time of a review alone", api.listenedAt(mine, api.Release("homogenic")), created)
	equal(t, "time of a mark before its review", api.listenedAt(mine, api.Release("blue")), marked)
	for _, row := range api.Items("/v1/me/listened", "releases", mine) {
		equal(t, "time in the list", row.Get("marked_at"), api.listenedAt(mine, row.Text("release.id")))
	}
	whole := texts(api.Walk("/v1/me/listened", "releases", mine, 100), "release.id")
	for size := range 4 {
		equal(t, "rows in pages", texts(api.Walk("/v1/me/listened", "releases", mine, size+1), "release.id"), whole)
	}

	review("homogenic")
	equal(t, "time after the review was edited", api.listenedAt(mine, api.Release("homogenic")), created)
	mark("PUT", "homogenic")
	later := api.listenedAt(mine, api.Release("homogenic"))
	if later == created {
		t.Error("a mark after the review did not count")
	}
	equal(t, "rows after marking a reviewed release", api.listenedRows(mine), []string{"homogenic true", "kid-a true", "vespertine false", "blue true"})
	mark("DELETE", "homogenic")
	equal(t, "time after removing the mark", api.listenedAt(mine, api.Release("homogenic")), created)
	api.ExpectError(notFound, "", "DELETE", "/v1/releases/"+api.Release("homogenic")+"/listened", mine, nil)

	for _, key := range []string{"homogenic", "blue"} {
		api.Expect(200, "DELETE", "/v1/releases/"+api.Release(key)+"/review", mine, nil)
	}
	equal(t, "time after deleting the only sign", api.listenedAt(mine, api.Release("homogenic")), nil)
	equal(t, "time after deleting the review of a marked release", api.listenedAt(mine, api.Release("blue")), marked)
	if marked == reviewOfBlue {
		t.Error("the mark and the review have the same time")
	}
	equal(t, "rows after deleting reviews", api.listenedRows(mine), []string{"kid-a true", "vespertine false", "blue false"})
}

func TestReviewsFromBeforeCountAsListened(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	avery := api.Login("avery")
	reviews := api.Items("/v1/users/"+api.User("avery")+"/reviews?page_size=100", "reviews", "")
	listened := api.Walk("/v1/me/listened", "releases", avery, 5)
	equal(t, "releases", sorted(texts(listened, "release.id")), sorted(texts(reviews, "release.id")))
	times := texts(listened, "marked_at")
	if !slices.IsSortedFunc(times, func(a, b string) int { return api.Time(b).Compare(api.Time(a)) }) {
		t.Errorf("times are not newest first: %v", times)
	}
}
