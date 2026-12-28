package apitest

import (
	"context"
	"encoding/csv"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/genproto/googleapis/type/date"

	"github.com/SSinghNet/music-central/internal/database/databasetest"
	"github.com/SSinghNet/music-central/internal/database/db"
)

func (a *API) export(token, kind string) []map[string]string {
	a.t.Helper()
	got := a.Expect(200, "GET", "/v1/me/export?kind=EXPORT_KIND_"+strings.ToUpper(kind), token, nil)
	equal(a.t, "file name", got.Text("file_name"), kind+"-"+time.Now().UTC().Format(time.DateOnly)+".csv")
	equal(a.t, "content type", got.Text("content_type"), "text/csv; charset=utf-8")
	records, err := csv.NewReader(strings.NewReader(got.Text("content"))).ReadAll()
	if err != nil {
		a.t.Fatal(err)
	}
	rows := []map[string]string{}
	for _, record := range records[1:] {
		row := map[string]string{}
		for i, name := range records[0] {
			row[name] = record[i]
		}
		rows = append(rows, row)
	}
	return rows
}

func TestExport(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	_, token := api.CreateUser("owner")
	for _, kind := range []string{"reviews", "listened", "lists"} {
		equal(t, "empty "+kind, len(api.export(token, kind)), 0)
	}
	album := api.AddAlbums(newAlbum{"=HYPERLINK(\"x\")", "+Plus, \"Quoted\"", &date.Date{Year: 1999, Month: 2}})[0]
	group := api.Expect(200, "GET", "/v1/releases/"+album, "", nil).Text("release.musicbrainz.release_group_id")
	text := "-first, \"line\"\n\n=second 🎧 Björk"
	review := api.Expect(200, "PUT", "/v1/releases/"+album+"/review", token, object{"score": 87, "text_markdown": text})
	track, edition := api.Release("archangel"), api.Release("ok-computer-collectors-edition")
	api.Expect(200, "PUT", "/v1/releases/"+track+"/listened", token, nil)
	filled := api.Expect(200, "POST", "/v1/lists", token, object{"name": "@Filled", "description": "a,b"}).Text("list.id")
	for _, release := range []string{edition, album} {
		api.Expect(200, "POST", "/v1/lists/"+filled+"/items", token, object{"release_id": release})
	}
	empty := api.Expect(200, "POST", "/v1/lists", token, object{"name": "Empty"}).Text("list.id")

	created := api.Time(review.Text("review.created_at")).UTC().Format(time.RFC3339)
	reviews := api.export(token, "reviews")
	equal(t, "reviews", len(reviews), 1)
	equal(t, "review", reviews[0], map[string]string{
		"title": "'=HYPERLINK(\"x\")", "artists": "'+Plus, \"Quoted\"", "type": "album", "release_date": "1999-02", "musicbrainz_id": group, "musicbrainz_edition_id": "",
		"score": "87", "text": "'" + text, "created_at": created, "updated_at": created,
	})
	listened := api.export(token, "listened")
	equal(t, "listened", len(listened), 2)
	recording := api.Expect(200, "GET", "/v1/releases/"+track, "", nil).Text("release.musicbrainz.recording_id")
	equal(t, "marked", []string{listened[0]["musicbrainz_id"], listened[0]["marked"], listened[0]["reviewed"]}, []string{recording, "true", "false"})
	equal(t, "reviewed", []string{listened[1]["musicbrainz_id"], listened[1]["marked"], listened[1]["reviewed"], listened[1]["listened_at"]}, []string{group, "false", "true", created})
	lists := api.export(token, "lists")
	equal(t, "list rows", len(lists), 3)
	equal(t, "empty list", []string{lists[0]["list_id"], lists[0]["list_name"], lists[0]["position"], lists[0]["title"]}, []string{empty, "Empty", "", ""})
	deluxe := api.Expect(200, "GET", "/v1/releases/"+edition, "", nil)
	equal(t, "first item", []string{lists[1]["list_name"], lists[1]["position"], lists[1]["title"], lists[1]["musicbrainz_edition_id"]},
		[]string{"'@Filled", "1", deluxe.Text("release.title"), deluxe.Text("release.musicbrainz.edition_id")})
	equal(t, "second item", []string{lists[2]["list_description"], lists[2]["position"], lists[2]["musicbrainz_id"]}, []string{"a,b", "2", group})
	equal(t, "another user's reviews", len(api.export(api.Login("avery"), "reviews")), 12)

	api.Expect(401, "GET", "/v1/me/export?kind=EXPORT_KIND_REVIEWS", "", nil)
	for _, query := range []string{"", "?kind=0", "?kind=9"} {
		api.ExpectError(invalidArgument, "kind", "GET", "/v1/me/export"+query, token, nil)
	}
}

func TestLargeExport(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	id, token := api.CreateUser("prolific")
	const reviews, length = 20_000, 3000
	databasetest.AddReviews(t, api.Pool, uuid.MustParse(id), reviews, length)
	rows := api.export(token, "reviews")
	equal(t, "reviews", len(rows), reviews)
	seen := map[string]bool{}
	for _, row := range rows {
		seen[row["title"]] = true
		if len(row["text"]) != length {
			t.Fatalf("text has %d bytes", len(row["text"]))
		}
	}
	equal(t, "different reviews", len(seen), reviews)
	equal(t, "listened", len(api.export(token, "listened")), reviews)
}

func TestExportThatIsTooLargeIsRefused(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	id, token := api.CreateUser("endless")
	databasetest.AddReviews(t, api.Pool, uuid.MustParse(id), 3000, 50_000)
	got := api.ExpectError(failedCondition, "", "GET", "/v1/me/export?kind=EXPORT_KIND_REVIEWS", token, nil)
	if !strings.Contains(got.Text("message"), "128 MB") {
		t.Errorf("message = %q", got.Text("message"))
	}
}

func TestExportKeepsListsInOrder(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	id, token := api.CreateUser("lister")
	api.Change(func(ctx context.Context, q *db.Queries) error {
		for i := range 230 {
			if err := q.InsertList(ctx, db.InsertListParams{ID: uuid.Must(uuid.NewV7()), UserID: uuid.MustParse(id), Name: fmt.Sprintf("%03d", i)}); err != nil {
				return err
			}
		}
		return nil
	})
	rows := api.export(token, "lists")
	equal(t, "lists", len(rows), 230)
	for i, row := range rows {
		equal(t, "list", row["list_name"], fmt.Sprintf("%03d", 229-i))
	}
}
