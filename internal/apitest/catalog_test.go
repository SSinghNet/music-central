package apitest

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"testing"

	"google.golang.org/genproto/googleapis/type/date"
)

func TestRelease(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	album := api.Expect(200, "GET", "/v1/releases/"+api.Release("ok-computer"), "", nil)
	for path, want := range map[string]any{
		"release.id": api.Release("ok-computer"), "release.title": "OK Computer", "release.type": "RELEASE_TYPE_ALBUM",
		"release.release_date": object{"year": 1997, "month": 5, "day": 21}, "release.first_release_date": object{"year": 1997, "month": 5, "day": 21},
		"release.artist_credits.0.name": "Radiohead", "release.cover_url": "", "release.small_cover_url": "", "release.edition_note": "", "release.duration": nil,
		"release.stats.review_count": 3, "release.musicbrainz.release_group_id": "b1392450-e666-3926-a536-22c65f834433",
		"release.musicbrainz.edition_id": "", "release.musicbrainz.recording_id": "",
		"release.media.0.tracks.1.title": "Paranoid Android", "release.media.0.tracks.1.position": 2,
	} {
		equal(t, path, album.Get(path), want)
	}
	equal(t, "average score", fmt.Sprintf("%.3f", album.Get("release.stats.average_score")), "84.333")
	equal(t, "tags", texts(items(album, "release.tags"), "name"), []string{"all-time favourites", "alternative rock"})
	equal(t, "tag sources", texts(items(album, "release.tags"), "source"), []string{"TAG_SOURCE_MANUAL", "TAG_SOURCE_MUSICBRAINZ"})
	if album.Len("release.links") == 0 || album.Text("release.links.0.url") == "" {
		t.Error("no links")
	}
	equal(t, "other editions", api.Keys(texts(items(album, "release.other_editions"), "id")), []string{"ok-computer-collectors-edition"})

	edition := api.Expect(200, "GET", "/v1/releases/"+api.Release("ok-computer-collectors-edition"), "", nil)
	equal(t, "edition year", edition.Get("release.release_date.year"), 2009)
	equal(t, "edition first year", edition.Get("release.first_release_date.year"), 1997)
	equal(t, "edition note", edition.Text("release.edition_note"), "Collectors Edition")
	equal(t, "other editions", api.Keys(texts(items(edition, "release.other_editions"), "id")), []string{"ok-computer"})

	track := api.Expect(200, "GET", "/v1/releases/"+api.Release("paranoid-android"), "", nil)
	equal(t, "type", track.Text("release.type"), "RELEASE_TYPE_TRACK")
	equal(t, "duration", track.Text("release.duration"), "384s")
	equal(t, "recording", track.Text("release.musicbrainz.recording_id"), "9f9cf187-d6f9-437f-9d98-d59cdbd52757")
	equal(t, "other editions of a track", track.Get("release.other_editions"), []any{})
	equal(t, "media of a track", track.Get("release.media"), []any{})

	unreviewed := api.Expect(200, "GET", "/v1/releases/"+api.Release("blue"), "", nil)
	equal(t, "average without reviews", unreviewed.Get("release.stats.average_score"), nil)
	shared := api.Expect(200, "GET", "/v1/releases/"+api.Release("watch-the-throne"), "", nil)
	equal(t, "credits", texts(items(shared, "release.artist_credits"), "name"), []string{"Jay‐Z", "Kanye West"})
	equal(t, "join phrase", shared.Text("release.artist_credits.0.join_phrase"), " & ")
	equal(t, "average of zero", shared.Get("release.stats.average_score"), 0)
	partial := api.Expect(200, "GET", "/v1/releases/"+api.Release("ágætis-byrjun"), "", nil)
	equal(t, "partial date", partial.Get("release.release_date"), object{"year": 1999, "month": 6, "day": 0})
}

func TestArtist(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	id := api.Artist("kid-a")
	artist := api.Expect(200, "GET", "/v1/artists/"+id, "", nil)
	equal(t, "id", artist.Text("artist.id"), id)
	equal(t, "name", artist.Text("artist.name"), "Radiohead")
	equal(t, "musicbrainz_id", artist.Text("artist.musicbrainz_id"), "a74b1b7f-71a5-4011-9441-d0b5e4122711")

	path := "/v1/artists/" + id + "/releases"
	keys := func(path string) []string { return api.Keys(texts(api.Items(path, "releases", ""), "id")) }
	equal(t, "newest first", keys(path)[:2], []string{"kid-a-mnesia", "in-rainbows-disk-2"})
	equal(t, "EPs", keys(path+"?types=RELEASE_TYPE_EP"), []string{"in-rainbows-disk-2"})
	equal(t, "oldest", keys(path + "?sort=RELEASE_SORT_OLDEST&types=RELEASE_TYPE_ALBUM")[0], "ok-computer")
	equal(t, "second credit", keys("/v1/artists/"+api.Expect(200, "GET", "/v1/releases/"+api.Release("watch-the-throne"), "", nil).Text("release.artist_credits.1.artist_id")+"/releases"), []string{"watch-the-throne"})
	api.ExpectError(invalidArgument, "types", "GET", path+"?types=99", "", nil)
	api.ExpectError(invalidArgument, "sort", "GET", path+"?sort=99", "", nil)
}

func TestTags(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	tags := api.Items("/v1/tags", "tags", "")
	names := texts(tags, "name")
	if len(names) != 10 || !slices.Contains(names, "100% headphones") {
		t.Errorf("tags = %v", names)
	}
	for _, tag := range tags {
		releases := api.Items("/v1/tags/"+tag.Text("id")+"/releases?page_size=100", "releases", "")
		equal(t, "release_count of "+tag.Text("name"), tag.Get("release_count"), len(releases))
	}
	path := "/v1/tags/" + api.Tag("dubstep") + "/releases"
	equal(t, "newest first", api.Keys(texts(api.Items(path, "releases", ""), "id")), []string{"rival-dealer", "archangel", "burial"})
	equal(t, "tracks", api.Keys(texts(api.Items(path+"?types=RELEASE_TYPE_TRACK", "releases", ""), "id")), []string{"archangel"})
	equal(t, "highest score", api.Keys(texts(api.Items(path+"?sort=RELEASE_SORT_HIGHEST_SCORE", "releases", ""), "id")), []string{"archangel", "burial", "rival-dealer"})
}

func TestTag(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	id := api.Tag("dubstep")
	tag := api.Expect(200, "GET", "/v1/tags/"+id, "", nil)
	equal(t, "id", tag.Text("tag.id"), id)
	equal(t, "name", tag.Text("tag.name"), "dubstep")
	equal(t, "release_count", tag.Get("tag.release_count"), 3)
	missing := api.ExpectError(notFound, "", "GET", "/v1/tags/"+absentID, "", nil)
	equal(t, "message for a missing tag", missing.Text("message"), "tag not found")
	api.ExpectError(invalidArgument, "id", "GET", "/v1/tags/not-an-id", "", nil)
}

func TestReleaseFiltersCombine(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	find := func(t *testing.T, query string) []string {
		t.Helper()
		return sorted(api.in(t).Keys(texts(api.in(t).Items("/v1/releases?page_size=100"+query, "releases", ""), "id")))
	}
	filters := []struct {
		query string
		want  []string
	}{
		{"&artist_id=" + api.Artist("kid-a"), []string{"in-rainbows", "in-rainbows-disk-2", "kid-a", "kid-a-mnesia", "ok-computer", "ok-computer-collectors-edition", "paranoid-android"}},
		{"&tag_id=" + api.Tag("alternative rock"), []string{"in-rainbows", "in-rainbows-disk-2", "ok-computer", "ok-computer-collectors-edition", "weezer-blue", "weezer-blue-deluxe-edition", "weezer-green"}},
		{"&types=RELEASE_TYPE_EP&types=RELEASE_TYPE_ALBUM", nil},
		{"&released_from.year=1997&released_from.month=5", nil},
		{"&released_to.year=2009&released_to.month=6&released_to.day=9", nil},
		{"&musicbrainz_id=b1392450-e666-3926-a536-22c65f834433", []string{"ok-computer", "ok-computer-collectors-edition", "paranoid-android"}},
	}
	all := find(t, "")
	alone := make([][]string, len(filters))
	for i, filter := range filters {
		alone[i] = find(t, filter.query)
		if filter.want != nil {
			equal(t, filter.query, alone[i], filter.want)
		}
		if len(alone[i]) == 0 || len(alone[i]) == len(all) {
			t.Errorf("%s matches %d of %d releases, so it proves nothing", filter.query, len(alone[i]), len(all))
		}
	}
	for chosen := range 1 << len(filters) {
		query, want := "", slices.Clone(all)
		for i, filter := range filters {
			if chosen&(1<<i) != 0 {
				query += filter.query
				want = slices.DeleteFunc(want, func(key string) bool { return !slices.Contains(alone[i], key) })
			}
		}
		equal(t, "releases with "+query, find(t, query), want)
	}

	for query, want := range map[string][]string{
		"&types=RELEASE_TYPE_TRACK":  {"archangel", "not-like-us", "paranoid-android"},
		"&types=6":                   {"archangel", "not-like-us", "paranoid-android"},
		"&types=RELEASE_TYPE_EP":     {"in-rainbows-disk-2", "rival-dealer"},
		"&types=RELEASE_TYPE_SINGLE": {},
		"&types=RELEASE_TYPE_BROADCAST&types=RELEASE_TYPE_OTHER": {},
		"&musicbrainz_id=9f9cf187-d6f9-437f-9d98-d59cdbd52757":   {"paranoid-android"},
		"&musicbrainz_id=" + api.Expect(200, "GET", "/v1/releases/"+api.Release("weezer-blue-deluxe-edition"), "", nil).Text("release.musicbrainz.edition_id"): {"weezer-blue-deluxe-edition"},
		"&musicbrainz_id=" + absentID: {},
		"&artist_id=" + absentID:      {},
		"&tag_id=" + absentID:         {},
	} {
		equal(t, "releases with "+query, find(t, query), want)
	}
}

func dateQuery(field string, parts ...int) string {
	query := ""
	for i, part := range parts {
		query += fmt.Sprintf("&%s.%s=%d", field, []string{"year", "month", "day"}[i], part)
	}
	return query
}

func TestReleaseDateRanges(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	albums := []newAlbum{
		{"year", "Dates", &date.Date{Year: 1980}},
		{"month", "Dates", &date.Date{Year: 1980, Month: 6}},
		{"day", "Dates", &date.Date{Year: 1980, Month: 6, Day: 15}},
		{"last day", "Dates", &date.Date{Year: 1980, Month: 12, Day: 31}},
		{"next year", "Dates", &date.Date{Year: 1981, Month: 1, Day: 1}},
		{"unknown", "Dates", nil},
	}
	first := api.AddAlbums(albums...)[0]
	artist := "/v1/releases?sort=RELEASE_SORT_OLDEST&artist_id=" + api.Expect(200, "GET", "/v1/releases/"+first, "", nil).Text("release.artist_credits.0.artist_id")
	from := func(parts ...int) string { return dateQuery("released_from", parts...) }
	to := func(parts ...int) string { return dateQuery("released_to", parts...) }
	for _, test := range []struct{ query, want string }{
		{"", "year month day last day next year unknown"},
		{from(1980), "year month day last day next year"},
		{from(1980, 6), "year month day last day next year"},
		{from(1980, 6, 15), "year month day last day next year"},
		{from(1980, 6, 16), "year month last day next year"},
		{from(1980, 7), "year last day next year"},
		{from(1980, 12, 31), "year last day next year"},
		{from(1981), "next year"},
		{from(1981, 1, 2), ""},
		{to(1981), "year month day last day next year"},
		{to(1980), "year month day last day"},
		{to(1980, 12), "year month day last day"},
		{to(1980, 6), "year month day"},
		{to(1980, 6, 14), "year month"},
		{to(1980, 6, 15), "year month day"},
		{to(1980, 5), "year"},
		{to(1979, 12, 31), ""},
		{from(1980, 6, 1) + to(1980, 6, 30), "year month day"},
		{from(1980) + to(1980), "year month day last day"},
		{from(1981) + to(1980), ""},
		{from(1) + to(9999), "year month day last day next year"},
	} {
		equal(t, "titles with "+test.query, strings.Join(texts(api.Items(artist+test.query, "releases", ""), "title"), " "), test.want)
	}
	for _, field := range []string{"released_from", "released_to"} {
		for _, parts := range [][]int{{1997, 13}, {1997, 2, 30}, {1997, 2, 29}, {1997, 0, 5}, {-1}, {10000}, {0, 5}, {1997, -1}, {1997, 1, 32}, {1997, 1, -1}} {
			api.ExpectError(invalidArgument, field, "GET", "/v1/releases?"+dateQuery(field, parts...), "", nil)
		}
		api.Expect(200, "GET", "/v1/releases?"+dateQuery(field, 1996, 2, 29), "", nil)
		api.ExpectError(invalidArgument, "", "GET", "/v1/releases?"+field+".year=x", "", nil)
	}
}

func TestInvalidReleaseFilters(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	for query, field := range map[string]string{
		"artist_id=x": "artist_id", "tag_id=1": "tag_id", "musicbrainz_id=x": "musicbrainz_id", "artist_id=%00": "artist_id",
		"types=RELEASE_TYPE_UNSPECIFIED": "types", "types=99": "types", "types=polka": "", "types=RELEASE_TYPE_EP&types=0": "types",
		"sort=99": "sort", "sort=-1": "sort", "sort=random": "", "artist_id=%FF": "",
	} {
		api.ExpectError(invalidArgument, field, "GET", "/v1/releases?"+query, "", nil)
	}
	api.Expect(200, "GET", "/v1/releases?unknown=1", "", nil)
}

func releaseDate(release Response) string {
	if release.Get("release_date") == nil {
		return ""
	}
	text := fmt.Sprintf("%04.0f", release.Get("release_date.year"))
	for _, part := range []string{"month", "day"} {
		if value := release.Get("release_date." + part); value != float64(0) {
			text += fmt.Sprintf("-%02.0f", value)
		}
	}
	return text
}

func TestReleaseSorts(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	added := api.AddAlbums(
		newAlbum{"éclair", "Sorts", nil}, newAlbum{"Zebra", "Sorts", &date.Date{Year: 1997}}, newAlbum{"zebra", "Sorts", nil},
		newAlbum{"apple", "Sorts", &date.Date{Year: 1997, Month: 5}}, newAlbum{"Eclair", "Sorts", &date.Date{Year: 1997, Month: 5, Day: 21}},
	)
	token := api.Login("casey")
	api.Expect(200, "PUT", "/v1/releases/"+added[0]+"/review", token, object{"score": 0})
	api.Expect(200, "PUT", "/v1/releases/"+added[1]+"/review", token, object{"score": 100})

	idDescending := func(a, b Response) int { return strings.Compare(b.Text("id"), a.Text("id")) }
	dates := func(direction int) func(a, b Response) int {
		return func(a, b Response) int {
			if left, right := releaseDate(a), releaseDate(b); left != right {
				if left == "" || right == "" {
					return strings.Compare(right, left)
				}
				return direction * strings.Compare(left, right)
			}
			return idDescending(a, b)
		}
	}
	score := func(release Response) float64 {
		if value, ok := release.Get("average_score").(float64); ok {
			return value
		}
		return -1
	}
	all := api.Items("/v1/releases?page_size=100", "releases", "")
	equal(t, "releases", len(all), len(api.Data.Releases)+len(added))
	for sort, compare := range map[string]func(a, b Response) int{
		"RELEASE_SORT_UNSPECIFIED":   dates(-1),
		"RELEASE_SORT_NEWEST":        dates(-1),
		"RELEASE_SORT_OLDEST":        dates(1),
		"RELEASE_SORT_HIGHEST_SCORE": func(a, b Response) int { return cmp.Or(cmp.Compare(score(b), score(a)), idDescending(a, b)) },
	} {
		want := texts(slices.SortedFunc(slices.Values(all), compare), "id")
		equal(t, "order with sort "+sort, api.Keys(texts(api.Items("/v1/releases?page_size=100&sort="+sort, "releases", ""), "id")), api.Keys(want))
	}
	newest := texts(api.Items("/v1/releases?sort=RELEASE_SORT_RECENTLY_ADDED&page_size=5", "releases", ""), "id")
	slices.Reverse(newest)
	equal(t, "recently added", newest, added)

	artist := "/v1/releases?sort=RELEASE_SORT_TITLE&artist_id="
	sorts := artist + api.Expect(200, "GET", "/v1/releases/"+added[0], "", nil).Text("release.artist_credits.0.artist_id")
	equal(t, "titles", texts(api.Items(sorts, "releases", ""), "title"), []string{"apple", "Eclair", "éclair", "zebra", "Zebra"})
	equal(t, "Radiohead titles", texts(api.Items(artist+api.Artist("kid-a"), "releases", ""), "title"),
		[]string{"In Rainbows", "In Rainbows Disk 2", "Kid A", "KID A MNESIA", "OK Computer", "OK Computer", "Paranoid Android"})
}

func TestReleaseSummary(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	for _, release := range api.Items("/v1/releases?page_size=100", "releases", "") {
		whole := api.Expect(200, "GET", "/v1/releases/"+release.Text("id"), "", nil)
		for _, field := range []string{"id", "title", "artist_credits", "type", "release_date", "disambiguation", "edition_note", "cover_url", "small_cover_url"} {
			equal(t, field+" of "+release.Text("title"), release.Get(field), whole.Get("release."+field))
		}
		equal(t, "average of "+release.Text("title"), release.Get("average_score"), whole.Get("release.stats.average_score"))
	}
}
