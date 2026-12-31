package apitest

import (
	"context"
	"fmt"
	"testing"

	metadatav1 "github.com/SSinghNet/music-contracts/gen/go/music/metadata/v1"
	"github.com/google/uuid"
	"google.golang.org/genproto/googleapis/type/date"

	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/store"
)

func (a *API) score(token, release string, score int) {
	a.t.Helper()
	a.Expect(200, "PUT", "/v1/releases/"+release+"/review", token, object{"score": score})
}

func describeChart(entries []Response) []string {
	out := []string{}
	for _, entry := range entries {
		out = append(out, fmt.Sprintf("%v %s %v from %v", entry.Get("rank"), entry.Text("release.title"), entry.Get("average_score"), entry.Get("review_count")))
	}
	return out
}

func TestSiteChartRanksByAverageThenByNumberOfScores(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	var people []string
	for _, name := range []string{"one", "two", "three"} {
		_, token := api.CreateUser(name)
		people = append(people, token)
	}
	year := &date.Date{Year: 1980}
	added := api.AddAlbums(
		newAlbum{"d", "Charts", year}, newAlbum{"B", "Charts", &date.Date{Year: 1980, Month: 2}}, newAlbum{"á", "Charts", &date.Date{Year: 1980, Month: 12, Day: 31}},
		newAlbum{"loved by one", "Charts", year}, newAlbum{"liked by three", "Charts", year}, newAlbum{"zero", "Charts", year},
		newAlbum{"undated", "Charts", nil}, newAlbum{"later", "Charts", &date.Date{Year: 1981}}, newAlbum{"not reviewed", "Charts", year},
		newAlbum{"thirds", "Charts", year},
	)
	for i, scores := range [][]int{{50}, {40, 60}, {60, 40}, {100}, {50, 40, 60}, {0}, {99}, {98}, nil, {33, 33, 34}} {
		for person, score := range scores {
			api.score(people[person], added[i], score)
		}
	}
	path := "/v1/charts?year="
	want := []string{
		"1 loved by one 100 from 1", "2 liked by three 50 from 3", "3 á 50 from 2", "3 B 50 from 2", "5 d 50 from 1",
		"6 thirds 33.333333333333336 from 3", "7 zero 0 from 1",
	}
	equal(t, "chart", describeChart(api.Items(path+"1980", "entries", "")), want)
	for _, size := range []int{1, 2, 3} {
		equal(t, "chart in pages", describeChart(api.Walk(path+"1980", "entries", "", size)), want)
	}
	equal(t, "second page", describeChart(api.Items(path+"1980&page_size=3&page=2", "entries", "")), want[3:6])
	equal(t, "1981", describeChart(api.Items(path+"1981", "entries", "")), []string{"1 later 98 from 1"})
	for _, entry := range api.Items(path+"1980", "entries", "") {
		release := api.Expect(200, "GET", "/v1/releases/"+entry.Text("release.id"), "", nil)
		equal(t, "average on the release page", entry.Get("average_score"), release.Get("release.stats.average_score"))
		equal(t, "average in the summary", entry.Get("average_score"), entry.Get("release.average_score"))
		equal(t, "number of scores on the release page", entry.Get("review_count"), release.Get("release.stats.review_count"))
	}

	empty := api.Expect(200, "GET", path+"1979", "", nil)
	equal(t, "year without scores", empty.Get("entries"), []any{})
	equal(t, "total of an empty chart", empty.Get("total_size"), 0)
	equal(t, "next page of an empty chart", empty.Text("next_page_token"), "")
	for _, year := range []string{"0", "-1", "10000"} {
		api.ExpectError(invalidArgument, "year", "GET", path+year, "", nil)
	}
	api.ExpectError(invalidArgument, "year", "GET", "/v1/charts", "", nil)
	api.ExpectError(invalidArgument, "", "GET", path+"%25", "", nil)
	for _, year := range []string{"1", "9999"} {
		api.Expect(200, "GET", path+year, "", nil)
	}

	api.Expect(200, "DELETE", "/v1/releases/"+added[3]+"/review", people[0], nil)
	equal(t, "chart after a deleted score", describeChart(api.Items(path+"1980&page_size=1", "entries", "")), []string{"1 liked by three 50 from 3"})
}

func TestSiteChartsKeepKindsAndReissuesApart(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	_, token := api.CreateUser("charter")
	year := &date.Date{Year: 1980}
	added := api.AddAlbums(newAlbum{"album", "Charts", year}, newAlbum{"ep", "Charts", year}, newAlbum{"single", "Charts", year}, newAlbum{"other", "Charts", year},
		newAlbum{"reissue", "Charts", year}, newAlbum{"unscored", "Charts", &date.Date{Year: 1950}}, newAlbum{"undated", "Charts", nil}, newAlbum{"old", "Charts", &date.Date{Year: 987}})
	admin := api.Login("admin")
	for i, kind := range map[int]string{1: "EP", 2: "SINGLE", 3: "OTHER"} {
		api.Expect(200, "PATCH", "/v1/admin/releases/"+added[i], admin, object{"type": "RELEASE_TYPE_" + kind})
	}
	api.Expect(200, "PATCH", "/v1/admin/releases/"+added[4], admin, object{"release_date": object{"year": 1985}})
	api.Change(func(ctx context.Context, q *db.Queries) error {
		id, err := store.SaveTrack(ctx, q, &metadatav1.Recording{
			Id: uuid.NewString(), Title: "track", FirstReleaseDate: year,
			ArtistCredits: []*metadatav1.ArtistCredit{{ArtistId: uuid.NewString(), Name: "Charts"}},
		}, uuid.NewString())
		added = append(added, id.String())
		return err
	})
	for i, score := range []int{60, 50, 80, 40, 90, -1, 90, 30, 100} {
		if score >= 0 {
			api.score(token, added[i], score)
		}
	}
	albums := []string{"1 album 60 from 1", "2 ep 50 from 1", "3 other 40 from 1"}
	tracks := []string{"1 track 100 from 1", "2 single 80 from 1"}
	for query, want := range map[string][]string{
		"": albums, "&kind=CHART_KIND_UNSPECIFIED": albums, "&kind=CHART_KIND_ALBUM": albums, "&kind=CHART_KIND_TRACK": tracks,
	} {
		equal(t, "chart"+query, describeChart(api.Items("/v1/charts?year=1980"+query, "entries", "")), want)
	}
	equal(t, "reissue", describeChart(api.Items("/v1/charts?year=1985", "entries", "")), []string{"1 reissue 90 from 1"})

	years := func(kind string) (years []int) {
		for _, year := range api.Expect(200, "GET", "/v1/chart-years"+kind, "", nil).Get("years").([]any) {
			years = append(years, int(year.(float64)))
		}
		return years
	}
	for _, kind := range []string{"ALBUM", "TRACK"} {
		found := years("?kind=CHART_KIND_" + kind)
		charted := map[int]bool{}
		for i, year := range found {
			charted[year] = true
			if i > 0 && found[i-1] <= year {
				t.Errorf("years are not newest first: %v", found)
			}
			if len(api.Items(fmt.Sprintf("/v1/charts?year=%d&kind=CHART_KIND_%s", year, kind), "entries", "")) == 0 {
				t.Errorf("the %s chart of %d is empty", kind, year)
			}
		}
		equal(t, kind+" years with scores", []bool{charted[1980], charted[1985], charted[987], charted[1950]}, []bool{true, kind == "ALBUM", kind == "ALBUM", false})
	}
	equal(t, "years without a kind", years(""), years("?kind=CHART_KIND_ALBUM"))
	for _, kind := range []string{"9", "album"} {
		api.ExpectError(invalidArgument, "", "GET", "/v1/charts?year=1980&kind="+kind, "", nil)
		api.ExpectError(invalidArgument, "", "GET", "/v1/chart-years?kind="+kind, "", nil)
	}
}

func TestSiteChartsCountTheSameScoresAsReleasePages(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	id, token := api.CreateUser("leaving")
	release := api.AddAlbums(newAlbum{"album", "Charts", &date.Date{Year: 1980}})[0]
	api.score(token, release, 80)
	api.score(api.Login("drew"), release, 60)
	api.Expect(200, "PATCH", "/v1/admin/users/"+id, api.Login("admin"), object{"disabled": true})
	equal(t, "chart", describeChart(api.Items("/v1/charts?year=1980", "entries", "")), []string{"1 album 70 from 2"})
	equal(t, "release page", api.Expect(200, "GET", "/v1/releases/"+release, "", nil).Get("release.stats.average_score"), 70)
}

func TestSiteChartsCanBeEmpty(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	admin := api.Login("admin")
	for _, user := range api.Items("/v1/admin/users", "users", admin) {
		for _, review := range api.Walk("/v1/users/"+user.Text("profile.id")+"/reviews", "reviews", "", 100) {
			api.Expect(200, "DELETE", "/v1/admin/reviews/"+review.Text("id"), admin, nil)
		}
	}
	for _, kind := range []string{"", "?kind=CHART_KIND_TRACK"} {
		equal(t, "years"+kind, api.Expect(200, "GET", "/v1/chart-years"+kind, "", nil).Get("years"), []any{})
	}
	equal(t, "chart", api.Expect(200, "GET", "/v1/charts?year=1997", "", nil).Get("entries"), []any{})
}
