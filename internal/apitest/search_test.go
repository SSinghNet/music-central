package apitest

import (
	"context"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/store"
)

func TestSearchReleases(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	added := api.AddAlbums(newAlbum{title: `50%_off \ "quoted"`, artist: "O'Brien"}, newAlbum{title: "Straße", artist: "Мотор"}, newAlbum{title: "Blue Album", artist: "Someone"})
	names := map[string]string{added[0]: "percent", added[1]: "strasse", added[2]: "blue-album"}
	for _, test := range []struct {
		query string
		want  []string
	}{
		{"homogenic", []string{"homogenic"}},
		{"HOMOGENIC", []string{"homogenic"}},
		{"  homogenic  ", []string{"homogenic"}},
		{"moge", []string{"homogenic"}},
		{"bjork", []string{"homogenic", "vespertine"}},
		{"Björk", []string{"homogenic", "vespertine"}},
		{"BJÖRK", []string{"homogenic", "vespertine"}},
		{"Bjo\u0308rk", []string{"homogenic", "vespertine"}},
		{"ágætis", []string{"ágætis-byrjun"}},
		{"AGAETIS", []string{"ágætis-byrjun"}},
		{"björk vespertine", []string{"vespertine"}},
		{"vespertine bjork", []string{"vespertine"}},
		{"bjork computer", []string{}},
		{"kanye throne jay-z", []string{"watch-the-throne"}},
		{"radiohead ok\tcomputer", []string{"ok-computer", "ok-computer-collectors-edition"}},
		{"%", []string{"percent"}},
		{"_", []string{"percent"}},
		{`\`, []string{"percent"}},
		{`50%_off`, []string{"percent"}},
		{"k%d", []string{}},
		{"k_d", []string{}},
		{`"quoted"`, []string{"percent"}},
		{"o'brien", []string{"percent"}},
		{"'; DROP TABLE releases; --", []string{}},
		{"strasse", []string{"strasse"}},
		{"мотор", []string{"strasse"}},
		{"🎧", []string{}},
		{strings.Repeat("x", 200), []string{}},
	} {
		t.Run(test.query, func(t *testing.T) {
			got := api.in(t).Keys(texts(api.in(t).Items("/v1/search?types=SEARCH_TYPE_RELEASE&q="+url.QueryEscape(test.query), "releases", ""), "id"))
			for i, key := range got {
				if names[key] != "" {
					got[i] = names[key]
				}
			}
			equal(t, "releases", sorted(got), test.want)
		})
	}
	blue := api.Items("/v1/search?q=blue", "releases", "")
	equal(t, "an exact title comes first", api.Keys(texts(blue, "id"))[0], "blue")
}

func TestSearchFindsDecomposedText(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	id := api.AddAlbums(newAlbum{title: "Cafe\u0301", artist: "Zoe\u0308"})[0]
	for _, query := range []string{"café", "cafe", "Cafe\u0301", "zoë", "zoe"} {
		equal(t, "releases for "+query, texts(api.Items("/v1/search?q="+url.QueryEscape(query), "releases", ""), "id"), []string{id})
	}
}

func TestSearchIgnoresPunctuationAroundWords(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	albums := []newAlbum{
		{title: "Back in Black", artist: "AC/DC"}, {title: "Louden Up Now", artist: "!!!"}, {title: "÷", artist: "Ed Sheeran"}, {title: "?", artist: "XXXTENTACION"},
		{title: "Coder", artist: "C++"}, {title: "Mezzanine", artist: "森田童子"}, {title: "雨", artist: "森田童子"}, {title: "One Two", artist: "M.I.A."},
	}
	names := map[string]string{}
	for i, id := range api.AddAlbums(albums...) {
		names[id] = albums[i].title
	}
	for query, want := range map[string][]string{
		"Radiohead - OK Computer": {"ok-computer", "ok-computer-collectors-edition"},
		"Radiohead: Kid A":        {"kid-a", "kid-a-mnesia"},
		"Radiohead, “Kid A”":      {"kid-a", "kid-a-mnesia"},
		`"kid a"`:                 {"kid-a", "kid-a-mnesia"},
		"(Kid A) | Radiohead…":    {"kid-a", "kid-a-mnesia"},
		"AC/DC – Back in Black":   {"Back in Black"},
		"ac/dc":                   {"Back in Black"},
		"!!! - Louden Up Now":     {"Louden Up Now"},
		"!!!":                     {"Louden Up Now"},
		"Ed Sheeran - ÷":          {"÷"},
		"÷":                       {"Back in Black", "÷"},
		"XXXTENTACION - ?":        {"?"},
		"?":                       {"?"},
		"C++":                     {"Coder"},
		"森田童子 - 雨":                {"雨"},
		"雨":                       {"雨"},
		"「雨」":                     {},
		"M.I.A. & One":            {"One Two"},
		"M.I.A":                   {"One Two"},
		"Radiohead - Vespertine":  {},
		"radiohead \u0301 kid a":  {"kid-a", "kid-a-mnesia"},
	} {
		got := api.Keys(texts(api.Items("/v1/search?types=SEARCH_TYPE_RELEASE&q="+url.QueryEscape(query), "releases", ""), "id"))
		for i, key := range got {
			if names[key] != "" {
				got[i] = names[key]
			}
		}
		equal(t, "releases for "+query, sorted(got), want)
	}
}

func TestSearchForOnlyAccentsFindsNothing(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	admin := api.Login("admin")
	query := url.QueryEscape("\u0301")
	found := api.Expect(200, "GET", "/v1/search?q="+query, "", nil)
	for _, key := range []string{"releases", "artists", "tags", "lists"} {
		equal(t, key, found.Len(key), 0)
	}
	for _, path := range []string{"users", "reviews", "pending"} {
		equal(t, path, api.Expect(200, "GET", "/v1/admin/"+path+"?q="+query, admin, nil).Get("total_size"), 0)
	}
}

func TestSearchLeavesOutArtistsWithoutAnyCredit(t *testing.T) {
	t.Parallel()
	a := startAdmin(t, nil)
	artists := func(query string) []string {
		return texts(a.Items("/v1/search?types=SEARCH_TYPE_ARTIST&q="+query, "artists", ""), "name")
	}
	ids := a.AddAlbums(newAlbum{title: "First", artist: "Uncredited"}, newAlbum{title: "Second", artist: "Uncredited"})
	a.do(200, "DELETE", "releases/"+ids[0], nil)
	equal(t, "with a release left", artists("uncredited"), []string{"Uncredited"})
	a.do(200, "DELETE", "releases/"+ids[1], nil)
	equal(t, "without a release", artists("uncredited"), []string{})
}

func TestSearchTypes(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	api.Change(func(ctx context.Context, q *db.Queries) error {
		return store.AddTag(ctx, q, api.Data.Releases["kid-a"], "Rádiohead-like", "manual")
	})
	kinds := map[string]string{"SEARCH_TYPE_RELEASE": "releases", "SEARCH_TYPE_ARTIST": "artists", "SEARCH_TYPE_TAG": "tags", "SEARCH_TYPE_LIST": "lists"}
	counts := map[string]int{"releases": 7, "artists": 1, "tags": 1, "lists": 1}
	check := func(query string, wanted ...string) {
		t.Helper()
		resp := api.Expect(200, "GET", "/v1/search?q=radiohead"+query, "", nil)
		for key, count := range counts {
			if len(wanted) > 0 && !slices.Contains(wanted, key) {
				count = 0
			}
			equal(t, key+" with "+query, resp.Len(key), count)
			equal(t, "total "+key+" with "+query, resp.Get("total_"+key), count)
		}
	}
	check("")
	for kind, key := range kinds {
		check("&types="+kind, key)
	}
	check("&types=SEARCH_TYPE_ARTIST&types=SEARCH_TYPE_LIST", "artists", "lists")

	all := api.Expect(200, "GET", "/v1/search?q=radiohead", "", nil)
	equal(t, "artist", all.Text("artists.0.name"), "Radiohead")
	equal(t, "tag", all.Get("tags.0.release_count"), 1)
	equal(t, "list", all.Text("lists.0.id"), api.List("radiohead"))
	equal(t, "list owner", all.Text("lists.0.user.username"), "avery")
	equal(t, "list size", all.Get("lists.0.item_count"), 4)
	equal(t, "tag with a percent sign", texts(api.Items("/v1/search?q=%25&types=SEARCH_TYPE_TAG", "tags", ""), "name"), []string{"100% headphones"})
}

func TestSearchPagesThroughEveryType(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	whole := api.Expect(200, "GET", "/v1/search?q=a&page_size=100", "", nil)
	found := map[string][]string{}
	for token, page := "", 0; page < 100; page++ {
		resp := api.Expect(200, "GET", with("/v1/search?q=a&page_size=2", "page_token", token), "", nil)
		for _, key := range []string{"releases", "artists", "tags", "lists"} {
			found[key] = append(found[key], texts(items(resp, key), "id")...)
		}
		if token = resp.Text("next_page_token"); token == "" {
			break
		}
	}
	for key, ids := range found {
		equal(t, key, ids, texts(items(whole, key), "id"))
	}
}

func TestInvalidSearches(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	for query, field := range map[string]string{
		"": "q", "q=": "q", "q=%20%09": "q", "q=a%00b": "q", "q=" + strings.Repeat("x", 201): "q",
		"q=a&types=99": "types", "q=a&types=SEARCH_TYPE_UNSPECIFIED": "types", "q=a&types=x": "", "q=%FF": "", "q=%C3%28": "", "q=%zz": "",
	} {
		api.ExpectError(invalidArgument, field, "GET", "/v1/search?"+query, "", nil)
	}
	api.Expect(200, "GET", "/v1/search?q="+url.QueryEscape(strings.Repeat("é", 200)), "", nil)
}
