package apitest

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/genproto/googleapis/type/date"

	"github.com/SSinghNet/music-central/internal/database/db"
)

func (a *API) reviewAt(user, release string, score int32, at time.Time) {
	a.t.Helper()
	a.Change(func(ctx context.Context, q *db.Queries) error {
		_, err := q.InsertLegacyReview(ctx, db.InsertLegacyReviewParams{
			ID: uuid.Must(uuid.NewV7()), UserID: uuid.MustParse(user), ReleaseID: uuid.MustParse(release), Score: score, CreatedAt: at, UpdatedAt: at.AddDate(3, 0, 0),
		})
		return err
	})
}

func (a *API) statistics(user string, year int) Response {
	a.t.Helper()
	return a.Expect(200, "GET", fmt.Sprintf("/v1/users/%s/statistics?year=%d", user, year), "", nil)
}

func summarize(rows []Response, name string) []string {
	out := []string{}
	for _, row := range rows {
		out = append(out, fmt.Sprintf("%v: %v at %.1f", row.Get(name), row.Get("review_count"), row.Get("average_score")))
	}
	return out
}

func TestStatisticsOfAUserWithoutReviews(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	user, token := api.CreateUser("quiet")
	api.Expect(200, "PUT", "/v1/releases/"+api.Release("blue")+"/listened", token, nil)
	for year, months := range map[int]int{0: 0, 2024: 12} {
		got := api.statistics(user, year)
		equal(t, "reviews", got.Get("review_count"), 0)
		equal(t, "average", got.Get("average_score"), nil)
		equal(t, "artists", got.Get("artist_count"), 0)
		equal(t, "score ranges", got.Len("scores"), 10)
		equal(t, "months", got.Len("review_months"), months)
		for _, list := range []string{"release_decades", "tags", "artists", "highest_reviews", "lowest_reviews", "years"} {
			equal(t, list, got.Get(list), []any{})
		}
	}
}

func TestStatistics(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	user, token := api.CreateUser("counted")
	admin := api.Login("admin")
	albums := api.AddAlbums(
		newAlbum{"a", "Zed", &date.Date{Year: 1999, Month: 12, Day: 31}}, newAlbum{"b", "Zed", &date.Date{Year: 1990}}, newAlbum{"c", "Able", &date.Date{Year: 2000}},
		newAlbum{"d", "Bob", nil}, newAlbum{"e", "Cat", &date.Date{Year: 2009, Month: 2}},
	)
	for i, tags := range [][]string{{"Rock", "live"}, {"Rock"}, {"jazz"}, {"ambient"}, {}} {
		for _, tag := range tags {
			api.Expect(200, "POST", "/v1/admin/releases/"+albums[i]+"/tags", admin, object{"name": tag})
		}
	}
	for i, labels := range [][]object{{{"name": "Warp"}, {"name": "Sire"}}, {{"name": "Warp"}}, {{"name": "Hyperdub"}}} {
		api.Expect(200, "PATCH", "/v1/admin/releases/"+albums[i], admin, labelValues(labels...))
	}
	at := func(raw string) time.Time { return api.Time(raw) }
	api.reviewAt(user, albums[0], 100, at("2021-01-01T00:00:00Z"))
	api.reviewAt(user, albums[1], 90, at("2021-12-31T23:59:59Z"))
	api.reviewAt(user, albums[2], 89, at("2021-12-31T20:00:00-05:00"))
	api.reviewAt(user, albums[3], 9, at("2020-12-31T23:59:59Z"))
	api.reviewAt(user, albums[4], 0, at("2021-01-31T12:00:00Z"))

	all := api.statistics(user, 0)
	equal(t, "count", all.Get("review_count"), 5)
	equal(t, "average", all.Get("average_score"), 57.6)
	equal(t, "artists", all.Get("artist_count"), 4)
	equal(t, "years", all.Get("years"), []int{2022, 2021, 2020})
	equal(t, "months of all time", all.Get("review_months"), []any{})
	ranges := []string{}
	for _, row := range items(all, "scores") {
		ranges = append(ranges, fmt.Sprintf("%v-%v:%v", row.Get("lowest_score"), row.Get("highest_score"), row.Get("review_count")))
	}
	equal(t, "scores", ranges, []string{"0-9:2", "10-19:0", "20-29:0", "30-39:0", "40-49:0", "50-59:0", "60-69:0", "70-79:0", "80-89:1", "90-100:2"})
	equal(t, "decades", summarize(items(all, "release_decades"), "period"), []string{"1990: 2 at 95.0", "2000: 2 at 44.5"})
	equal(t, "tags", summarize(items(all, "tags"), "tag.name"), []string{"Rock: 2 at 95.0", "live: 1 at 100.0", "jazz: 1 at 89.0", "ambient: 1 at 9.0"})
	equal(t, "labels", summarize(items(all, "record_labels"), "record_label.name"), []string{"Warp: 2 at 95.0", "Sire: 1 at 100.0", "Hyperdub: 1 at 89.0"})
	equal(t, "ranked artists", summarize(items(all, "artists"), "artist.name"), []string{"Zed: 2 at 95.0", "Able: 1 at 89.0", "Bob: 1 at 9.0", "Cat: 1 at 0.0"})
	equal(t, "highest", texts(items(all, "highest_reviews"), "release.title"), []string{"a", "b", "c"})
	equal(t, "lowest", texts(items(all, "lowest_reviews"), "release.title"), []string{"e", "d"})
	equal(t, "reviewer", all.Text("highest_reviews.0.user.username"), "counted")

	year := api.statistics(user, 2021)
	equal(t, "count in 2021", year.Get("review_count"), 3)
	equal(t, "artists in 2021", year.Get("artist_count"), 2)
	equal(t, "years with a year", year.Get("years"), []int{2022, 2021, 2020})
	equal(t, "labels in 2021", summarize(items(year, "record_labels"), "record_label.name"), []string{"Warp: 2 at 95.0", "Sire: 1 at 100.0"})
	months := summarize(items(year, "review_months"), "period")
	equal(t, "months", []any{len(months), months[0], months[1], months[11]}, []any{12, "1: 2 at 50.0", "2: 0 at 0.0", "12: 1 at 90.0"})
	equal(t, "highest in 2021", texts(items(year, "highest_reviews"), "release.title"), []string{"a", "b"})
	equal(t, "lowest in 2021", texts(items(year, "lowest_reviews"), "release.title"), []string{"e"})
	equal(t, "a year without reviews", api.statistics(user, 1980).Get("review_count"), 0)

	api.Expect(200, "PUT", "/v1/releases/"+albums[3]+"/review", token, object{"score": 80})
	equal(t, "an edited review stays in its year", api.statistics(user, 2020).Get("average_score"), 80)
	for _, wrong := range []string{"-1", "10000"} {
		api.ExpectError(invalidArgument, "year", "GET", "/v1/users/"+user+"/statistics?year="+wrong, "", nil)
	}
	api.statistics(user, 9999)
	api.statistics(user, 1)
}

func TestStatisticsRankAtMostTen(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	user, _ := api.CreateUser("busy")
	var albums []newAlbum
	for i := range 23 {
		albums = append(albums, newAlbum{title: fmt.Sprintf("%02d", i), artist: fmt.Sprintf("Artist %c", 'A'+22-i)})
	}
	moment := time.Date(2024, 3, 1, 0, 0, 0, 0, time.UTC)
	for i, id := range api.AddAlbums(albums...) {
		api.reviewAt(user, id, int32(min(i, 12)), moment.Add(time.Duration(i)*time.Minute))
	}
	got := api.statistics(user, 2024)
	equal(t, "highest, newer first when equal", texts(items(got, "highest_reviews"), "release.title"), []string{"22", "21", "20", "19", "18", "17", "16", "15", "14", "13"})
	equal(t, "lowest", texts(items(got, "lowest_reviews"), "release.title"), []string{"00", "01", "02", "03", "04", "05", "06", "07", "08", "09"})
	equal(t, "artists, by name when equal", texts(items(got, "artists"), "artist.name"),
		[]string{"Artist A", "Artist B", "Artist C", "Artist D", "Artist E", "Artist F", "Artist G", "Artist H", "Artist I", "Artist J"})
}
