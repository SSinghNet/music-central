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

func TestCharts(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	token := api.Login("drew")
	path := "/v1/users/" + api.User("drew") + "/charts?year="
	added := api.AddAlbums(
		newAlbum{"d", "Charts", &date.Date{Year: 1980}}, newAlbum{"B", "Charts", &date.Date{Year: 1980, Month: 2}},
		newAlbum{"á", "Charts", &date.Date{Year: 1980, Month: 1, Day: 1}}, newAlbum{"top", "Charts", &date.Date{Year: 1980, Month: 12, Day: 31}},
		newAlbum{"zero", "Charts", &date.Date{Year: 1980}}, newAlbum{"undated", "Charts", nil},
		newAlbum{"later", "Charts", &date.Date{Year: 1981}}, newAlbum{"not reviewed", "Charts", &date.Date{Year: 1980}},
	)
	for i, score := range []int{50, 50, 50, 100, 0, 99, 99} {
		api.Expect(200, "PUT", "/v1/releases/"+added[i]+"/review", token, object{"score": score})
	}
	describe := func(entries []Response) (out []string) {
		for _, entry := range entries {
			out = append(out, fmt.Sprintf("%v %s %v", entry.Get("rank"), entry.Text("release.title"), entry.Get("score")))
		}
		return out
	}
	want := []string{"1 top 100", "2 á 50", "2 B 50", "2 d 50", "5 zero 0"}
	equal(t, "chart", describe(api.Items(path+"1980", "entries", "")), want)
	equal(t, "chart in pages", describe(api.Walk(path+"1980", "entries", "", 2)), want)
	equal(t, "1981", describe(api.Items(path+"1981", "entries", "")), []string{"1 later 99"})
	equal(t, "year without reviews", api.Expect(200, "GET", path+"1979", "", nil).Get("entries"), []any{})
	for _, year := range []string{"0", "-1", "10000"} {
		api.ExpectError(invalidArgument, "year", "GET", path+year, "", nil)
	}
	api.ExpectError(invalidArgument, "year", "GET", "/v1/users/"+api.User("drew")+"/charts", "", nil)
	api.ExpectError(invalidArgument, "", "GET", path+"x", "", nil)
	api.ExpectError(invalidArgument, "", "GET", path, "", nil)
	for _, year := range []string{"1", "9999"} {
		api.Expect(200, "GET", path+year, "", nil)
	}
}

func TestAlbumsChartApartFromTracksAndSingles(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	token := api.Login("drew")
	path := "/v1/users/" + api.User("drew") + "/charts?year=1980"
	added := api.AddAlbums(newAlbum{"album", "Charts", &date.Date{Year: 1980}}, newAlbum{"ep", "Charts", &date.Date{Year: 1980}}, newAlbum{"single", "Charts", &date.Date{Year: 1980}})
	admin := api.Login("admin")
	api.Expect(200, "PATCH", "/v1/admin/releases/"+added[1], admin, object{"type": "RELEASE_TYPE_EP"})
	api.Expect(200, "PATCH", "/v1/admin/releases/"+added[2], admin, object{"type": "RELEASE_TYPE_SINGLE"})
	api.Change(func(ctx context.Context, q *db.Queries) error {
		for _, title := range []string{"best track", "other track"} {
			id, err := store.SaveTrack(ctx, q, &metadatav1.Recording{
				Id: uuid.NewString(), Title: title, FirstReleaseDate: &date.Date{Year: 1980},
				ArtistCredits: []*metadatav1.ArtistCredit{{ArtistId: uuid.NewString(), Name: "Charts"}},
			}, uuid.NewString())
			if err != nil {
				return err
			}
			added = append(added, id.String())
		}
		return nil
	})
	for i, score := range []int{60, 50, 80, 100, 60} {
		api.Expect(200, "PUT", "/v1/releases/"+added[i]+"/review", token, object{"score": score})
	}
	albums, tracks := []string{"1 album", "2 ep"}, []string{"1 best track", "2 single", "3 other track"}
	for query, want := range map[string][]string{
		"": albums, "&kind=CHART_KIND_UNSPECIFIED": albums, "&kind=CHART_KIND_ALBUM": albums, "&kind=CHART_KIND_TRACK": tracks,
	} {
		for _, entries := range [][]Response{api.Items(path+query, "entries", ""), api.Walk(path+query, "entries", "", 1)} {
			got := []string{}
			for _, entry := range entries {
				got = append(got, fmt.Sprintf("%v %s", entry.Get("rank"), entry.Text("release.title")))
			}
			equal(t, "chart"+query, got, want)
		}
	}
	for _, kind := range []string{"9", "album"} {
		api.ExpectError(invalidArgument, "", "GET", path+"&kind="+kind, "", nil)
	}
}
