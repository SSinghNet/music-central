package apitest

import (
	"testing"

	"github.com/google/uuid"

	"github.com/SSinghNet/music-central/internal/database/db"
)

func TestAdminResetsArtistFields(t *testing.T) {
	a := startAdmin(t, nil)
	id := a.Artist("blue")
	path := "artists/" + id
	edits, reset := path+"/edits", path+"/edits/reset"
	equal(t, "edits at first", a.do(200, "GET", edits, nil).Get("fields"), []any{})

	a.do(200, "PATCH", path, object{"name": "Joni", "bio": object{"text": "Text"}})
	if err := db.New(a.Pool).SetArtistImageByHand(t.Context(), db.SetArtistImageByHandParams{ID: uuid.MustParse(id), ImageKey: "photo", ImageAuthor: "Ann"}); err != nil {
		t.Fatal(err)
	}
	equal(t, "edits", a.do(200, "GET", edits, nil).Get("fields"), []any{"ARTIST_FIELD_NAME", "ARTIST_FIELD_BIO", "ARTIST_FIELD_IMAGE"})

	listed := a.Expect(200, "GET", "/v1/search?types=SEARCH_TYPE_ARTIST&q=joni", "", nil)
	equal(t, "photo credit in a list", listed.Text("artists.0.image_credit.author"), "Ann")

	got := a.do(200, "POST", reset, object{"fields": []string{"ARTIST_FIELD_NAME", "ARTIST_FIELD_IMAGE"}})
	equal(t, "name until the lookup", got.Text("artist.name"), "Joni")
	equal(t, "photo credit", got.Get("artist.image_credit"), nil)
	equal(t, "edits after the reset", a.do(200, "GET", edits, nil).Get("fields"), []any{"ARTIST_FIELD_BIO"})

	for _, fields := range [][]string{{}, {"ARTIST_FIELD_UNSPECIFIED"}} {
		a.ExpectError(invalidArgument, "fields", "POST", "/v1/admin/"+reset, a.token, object{"fields": fields})
	}
	a.do(404, "GET", "artists/"+adminMissing+"/edits", nil)
	a.do(404, "POST", "artists/"+adminMissing+"/edits/reset", object{"fields": []string{"ARTIST_FIELD_BIO"}})
	a.Expect(401, "GET", "/v1/admin/"+edits, "", nil)
}
