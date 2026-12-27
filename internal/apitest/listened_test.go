package apitest

import "testing"

func TestListenedMarksArePrivateAndSetByHand(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	avery, blake := api.Login("avery"), api.Login("blake")
	equal(t, "before", len(api.Items("/v1/me/listened", "releases", avery)), 0)
	for _, key := range []string{"blue", "homogenic", "vespertine", "blue"} {
		api.Expect(200, "PUT", "/v1/releases/"+api.Release(key)+"/listened", avery, nil)
	}
	marked := api.Walk("/v1/me/listened", "releases", avery, 2)
	equal(t, "marked", api.Keys(texts(marked, "release.id")), []string{"vespertine", "homogenic", "blue"})
	if marked[0].Text("marked_at") == "" {
		t.Error("no time")
	}
	equal(t, "seen by someone else", len(api.Items("/v1/me/listened", "releases", blake)), 0)
	api.Expect(200, "DELETE", "/v1/releases/"+api.Release("homogenic")+"/listened", avery, nil)
	api.ExpectError(notFound, "", "DELETE", "/v1/releases/"+api.Release("homogenic")+"/listened", avery, nil)
	api.ExpectError(notFound, "", "PUT", "/v1/releases/"+absentID+"/listened", avery, nil)
	equal(t, "left", len(api.Items("/v1/me/listened", "releases", avery)), 2)
}
