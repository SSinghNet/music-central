package apitest

import (
	"fmt"
	"testing"

	"google.golang.org/genproto/googleapis/type/date"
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
