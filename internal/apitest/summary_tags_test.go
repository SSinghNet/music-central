package apitest

import "testing"

func releasesIn(value any) []object {
	var found []object
	switch value := value.(type) {
	case object:
		if _, ok := value["edition_note"]; ok {
			found = append(found, value)
		}
		for _, child := range value {
			found = append(found, releasesIn(child)...)
		}
	case []any:
		for _, child := range value {
			found = append(found, releasesIn(child)...)
		}
	}
	return found
}

func TestReleaseSummariesHaveTheTagsOfTheRelease(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	avery, blake, admin := api.Login("avery"), api.Login("blake"), api.Login("admin")
	album, untagged := api.Release("ok-computer"), api.Release("dummy")
	api.follow(blake, api.User("avery"))
	api.Expect(200, "PUT", "/v1/releases/"+album+"/listened", avery, nil)
	api.Expect(200, "PUT", "/v1/releases/"+album+"/to-listen", avery, nil)
	review := api.Items("/v1/releases/"+album+"/reviews", "reviews", "")[0].Text("id")
	tags := map[string]any{}
	for _, id := range api.Data.Releases {
		tags[id.String()] = api.Expect(200, "GET", "/v1/releases/"+id.String(), "", nil).Get("release.tags")
	}
	equal(t, "tags of a release without any", tags[untagged], []any{})

	for _, test := range []struct{ path, token string }{
		{"/v1/releases?page_size=100", ""},
		{"/v1/releases/" + api.Release("ok-computer-collectors-edition"), ""},
		{"/v1/new-music", ""},
		{"/v1/search?q=computer", ""},
		{"/v1/artists/" + api.Artist("ok-computer") + "/releases", ""},
		{"/v1/tags/" + api.Tag("alternative rock") + "/releases", ""},
		{"/v1/releases/" + album + "/reviews", ""},
		{"/v1/reviews/" + review, ""},
		{"/v1/users/" + api.User("avery") + "/reviews", ""},
		{"/v1/users/" + api.User("avery") + "/charts?year=1997", ""},
		{"/v1/charts?year=1997", ""},
		{"/v1/users/" + api.User("avery") + "/statistics", ""},
		{"/v1/lists/" + api.List("radiohead") + "/items", ""},
		{"/v1/lists/" + api.List("night") + "/items", ""},
		{"/v1/me/feed", blake},
		{"/v1/me/listened", avery},
		{"/v1/me/to-listen", avery},
		{"/v1/me/release-states?release_ids=" + album, avery},
		{"/v1/admin/pending", admin},
	} {
		t.Run(test.path, func(t *testing.T) {
			tagged := 0
			for _, release := range releasesIn(api.in(t).Expect(200, "GET", test.path, test.token, nil).Body) {
				id, _ := release["id"].(string)
				equal(t, "tags of "+id, release["tags"], tags[id])
				if list, _ := release["tags"].([]any); len(list) > 0 {
					tagged++
				}
			}
			if tagged == 0 {
				t.Error("no release with tags")
			}
		})
	}
	first := api.Items("/v1/users/"+api.User("avery")+"/charts?year=1997", "entries", "")[0]
	equal(t, "tags by name", texts(items(first, "release.tags"), "name"), []string{"all-time favourites", "alternative rock"})
	equal(t, "tag sources", texts(items(first, "release.tags"), "source"), []string{"TAG_SOURCE_MANUAL", "TAG_SOURCE_MUSICBRAINZ"})
}
