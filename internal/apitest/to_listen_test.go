package apitest

import (
	"testing"
)

func (a *API) toListen(token string) []string {
	a.t.Helper()
	return a.Keys(texts(a.Walk("/v1/me/to-listen", "releases", token, 2), "release.id"))
}

func TestToListenIsPrivateAndNewestFirst(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	_, mine := api.CreateUser("listener")
	_, other := api.CreateUser("someone-else")
	equal(t, "before", len(api.toListen(mine)), 0)
	for _, key := range []string{"blue", "homogenic", "vespertine", "blue"} {
		api.Expect(200, "PUT", "/v1/releases/"+api.Release(key)+"/to-listen", mine, nil)
	}
	equal(t, "saved", api.toListen(mine), []string{"vespertine", "homogenic", "blue"})
	equal(t, "seen by someone else", len(api.toListen(other)), 0)

	states := api.Items(statesOf(api.Release("blue"), api.Release("kid-a")), "states", mine)
	row := api.Walk("/v1/me/to-listen", "releases", mine, 100)[2]
	equal(t, "saved at", states[0].Text("to_listen_at"), row.Text("saved_at"))
	api.Time(row.Text("saved_at"))
	equal(t, "not saved", states[1].Get("to_listen_at"), nil)
	equal(t, "listened to", states[0].Get("listened_at"), nil)
	equal(t, "state of someone else", api.Items(statesOf(api.Release("blue")), "states", other)[0].Get("to_listen_at"), nil)

	path := "/v1/releases/" + api.Release("homogenic") + "/to-listen"
	api.ExpectError(notFound, "", "DELETE", path, other, nil)
	api.Expect(200, "DELETE", path, mine, nil)
	api.ExpectError(notFound, "", "DELETE", path, mine, nil)
	api.ExpectError(notFound, "", "PUT", "/v1/releases/"+absentID+"/to-listen", mine, nil)
	equal(t, "left", api.toListen(mine), []string{"vespertine", "blue"})
}

func TestListeningTakesAReleaseOffToListen(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	_, mine := api.CreateUser("listener")
	_, other := api.CreateUser("someone-else")
	path := func(key, what string) string { return "/v1/releases/" + api.Release(key) + "/" + what }
	for _, key := range []string{"blue", "homogenic", "vespertine"} {
		api.Expect(200, "PUT", path(key, "to-listen"), mine, nil)
		api.Expect(200, "PUT", path(key, "to-listen"), other, nil)
	}
	api.Expect(200, "PUT", path("blue", "listened"), mine, nil)
	equal(t, "after marking", api.toListen(mine), []string{"vespertine", "homogenic"})
	api.Expect(200, "PUT", path("homogenic", "review"), mine, object{"score": 50})
	equal(t, "after reviewing", api.toListen(mine), []string{"vespertine"})
	equal(t, "of someone else", len(api.toListen(other)), 3)

	api.Expect(200, "DELETE", path("blue", "listened"), mine, nil)
	api.Expect(200, "DELETE", path("homogenic", "review"), mine, nil)
	equal(t, "after undoing both", api.toListen(mine), []string{"vespertine"})

	api.Expect(200, "PUT", path("blue", "listened"), mine, nil)
	api.Expect(200, "PUT", path("blue", "to-listen"), mine, nil)
	equal(t, "saved to hear again", api.toListen(mine), []string{"blue", "vespertine"})
	api.Expect(200, "PUT", path("blue", "listened"), mine, nil)
	equal(t, "heard again", api.toListen(mine), []string{"vespertine"})
}
