package apitest

import (
	"slices"
	"testing"
)

func TestMain(m *testing.M) { Main(m) }

func TestSmoke(t *testing.T) {
	api := Start(t, nil)
	api.Expect(200, "GET", "/healthz", "", nil)

	first := api.Expect(200, "GET", "/v1/releases", "", nil)
	if first.Len("releases") != 25 || first.Text("next_page_token") == "" {
		t.Errorf("first page has %d releases", first.Len("releases"))
	}
	second := api.Expect(200, "GET", "/v1/releases?page_token="+first.Text("next_page_token"), "", nil)
	if second.Len("releases") != len(api.Data.Releases)-25 || second.Text("next_page_token") != "" {
		t.Errorf("second page has %d releases", second.Len("releases"))
	}

	album := api.Expect(200, "GET", "/v1/releases/"+api.Release("ok-computer"), "", nil)
	if album.Len("release.media.0.tracks") != 12 || album.Text("release.other_editions.0.id") != api.Release("ok-computer-collectors-edition") {
		t.Errorf("album = %s", album.Raw)
	}

	token := api.Login("avery")
	api.Expect(401, "GET", "/v1/me", "", nil)
	if me := api.Expect(200, "GET", "/v1/me", token, nil); me.Text("profile.username") != "avery" {
		t.Errorf("me = %s", me.Raw)
	}
	api.Expect(403, "GET", "/v1/admin/users", token, nil)

	search := api.Expect(200, "GET", "/v1/search?q=agaetis%20sigur%20ros", "", nil)
	if search.Text("releases.0.id") != api.Release("ágætis-byrjun") {
		t.Errorf("search = %s", search.Raw)
	}
}

func TestReissuesChartInTheirOwnYear(t *testing.T) {
	api := Start(t, nil)
	charts := "/v1/users/" + api.Data.Users["avery"].String() + "/charts?year="
	ids := func(year string) (ids []string) {
		resp := api.Expect(200, "GET", charts+year, "", nil)
		for i := range resp.Len("entries") {
			ids = append(ids, resp.Text("entries."+string(rune('0'+i))+".release.id"))
		}
		return ids
	}
	if got := ids("2009"); !slices.Equal(got, []string{api.Release("ok-computer-collectors-edition"), api.Release("in-rainbows-disk-2")}) {
		t.Errorf("2009 = %v", got)
	}
	if got := ids("1997"); len(got) != 3 || got[0] != api.Release("ok-computer") {
		t.Errorf("1997 = %v", got)
	}
}
