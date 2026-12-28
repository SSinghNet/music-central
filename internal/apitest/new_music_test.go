package apitest

import (
	"maps"
	"slices"
	"testing"
)

func TestNewMusic(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	all := api.Items("/v1/new-music", "items", "")
	newestFirst := []string{"blonde", "igor", "rival-dealer", "ok-computer-collectors-edition", "not-like-us", "brat", "brat"}
	equal(t, "releases", api.Keys(texts(all, "release.id")), newestFirst)
	first := all[len(all)-1]
	for path, want := range map[string]any{
		"source": "Pitchfork", "link": "https://example.com/new-music/1", "publish_date": "2026-12-01T08:00:00Z", "special_label": "Best New Album",
		"release.title": "BRAT", "release.artist_credits.0.name": "Charli xcx",
	} {
		equal(t, path, first.Get(path), want)
	}

	from := func(parts ...int) string { return dateQuery("published_from", parts...) }
	to := func(parts ...int) string { return dateQuery("published_to", parts...) }
	for _, test := range []struct {
		query string
		want  []string
	}{
		{"&sources=Pitchfork", []string{"ok-computer-collectors-edition", "not-like-us", "brat"}},
		{"&sources=NPR&sources=The%20Needle%20Drop", []string{"blonde", "igor"}},
		{"&sources=pitchfork%25", []string{}},
		{"&special_labels=Best%20New%20Track", []string{"not-like-us"}},
		{"&special_labels=Best%20New%20Track&special_labels=Best%20New%20Album", []string{"not-like-us", "brat"}},
		{"&types=RELEASE_TYPE_EP", []string{"rival-dealer"}},
		{"&types=RELEASE_TYPE_EP&types=RELEASE_TYPE_TRACK", []string{"rival-dealer", "not-like-us"}},
		{from(2026), newestFirst},
		{from(2026, 12), newestFirst},
		{from(2026, 12, 1), newestFirst},
		{from(2026, 12, 15), []string{"blonde", "igor", "rival-dealer"}},
		{from(2026, 12, 16), []string{"blonde", "igor"}},
		{from(2027), []string{}},
		{to(2026), newestFirst},
		{to(2026, 12), newestFirst},
		{to(2026, 11), []string{}},
		{to(2025), []string{}},
		{to(2026, 12, 1), []string{"brat"}},
		{to(2026, 12, 15), newestFirst[2:]},
		{from(2026, 12, 15) + to(2026, 12, 15), []string{"rival-dealer"}},
		{from(2026, 12, 2) + to(2026, 12, 10) + "&sources=Pitchfork&types=RELEASE_TYPE_ALBUM&special_labels=Best%20New%20Reissue", []string{"ok-computer-collectors-edition"}},
	} {
		equal(t, "releases with "+test.query, api.Keys(texts(api.Items("/v1/new-music?"+test.query, "items", ""), "release.id")), test.want)
	}
	for query, field := range map[string]string{
		"types=99": "types", "types=RELEASE_TYPE_UNSPECIFIED": "types", "published_from.year=2026&published_from.month=13": "published_from",
		"published_to.month=1": "published_to", "sources=%00": "sources", "special_labels=a%00": "special_labels", "sources=%FF": "",
	} {
		api.ExpectError(invalidArgument, field, "GET", "/v1/new-music?"+query, "", nil)
	}
	if slices.Contains(texts(all, "id"), "") {
		t.Error("an item has no ID")
	}
}

func TestReleaseNewMusic(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	mentions := func(key string) any {
		return api.Expect(200, "GET", "/v1/releases/"+api.Release(key), "", nil).Get("release.new_music")
	}
	ids := map[string]string{}
	for _, item := range api.Items("/v1/new-music", "items", "") {
		ids[item.Text("link")] = item.Text("id")
	}
	mention := func(number, source, published, label string) object {
		link := "https://example.com/new-music/" + number
		return object{"id": ids[link], "source": source, "link": link, "publish_date": published, "special_label": label}
	}
	equal(t, "mentions of an album, newest first", mentions("brat"), []any{
		mention("2", "Stereogum", "2026-12-02T09:30:00Z", ""), mention("1", "Pitchfork", "2026-12-01T08:00:00Z", "Best New Album"),
	})
	equal(t, "mentions of a track", mentions("not-like-us"), []any{mention("3", "Pitchfork", "2026-12-03T10:00:00Z", "Best New Track")})
	equal(t, "mentions of another edition", mentions("ok-computer"), []any{})
	equal(t, "mentions of a track without any", mentions("paranoid-android"), []any{})
}

func TestNewMusicFilters(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	filters := api.Expect(200, "GET", "/v1/new-music/filters", "", nil)
	wanted := map[string]map[string]bool{"source": {}, "special_label": {}}
	for _, item := range api.Items("/v1/new-music", "items", "") {
		for field, values := range wanted {
			if value := item.Text(field); value != "" {
				values[value] = true
			}
		}
	}
	for field, values := range wanted {
		equal(t, field+" values", filters.Get(field+"s"), slices.Sorted(maps.Keys(values)))
		for value := range values {
			if len(api.Items(with("/v1/new-music", field+"s", value), "items", "")) == 0 {
				t.Errorf("nothing has %s %q", field, value)
			}
		}
	}
	equal(t, "special labels", filters.Get("special_labels"), []string{"Best New Album", "Best New Reissue", "Best New Track"})
}
