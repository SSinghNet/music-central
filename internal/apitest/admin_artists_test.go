package apitest

import (
	"strings"
	"testing"
)

func TestAdminEditsAnArtist(t *testing.T) {
	a := startAdmin(t, nil)
	id := a.Artist("blue")
	path, public := "artists/"+id, "/v1/artists/"+id
	before := a.Expect(200, "GET", public, "", nil)
	if got := a.do(200, "PATCH", path, object{}); !adminSameJSON(t, got.Raw, before.Raw) {
		t.Errorf("an empty change gave %s", got.Raw)
	}
	got := a.do(200, "PATCH", path, object{
		"name": " Joni ", "sort_name": "Mitchell, J", "bio": object{"text": "Text", "source_url": "https://example.com", "license": "CC0"},
	})
	equal(t, "name", got.Text("artist.name"), "Joni")
	equal(t, "sort name", got.Text("artist.sort_name"), "Mitchell, J")
	equal(t, "bio", got.Get("artist.bio"), object{"text": "Text", "source_url": "https://example.com", "license": "CC0"})
	equal(t, "country", got.Text("artist.country"), before.Text("artist.country"))
	if after := a.Expect(200, "GET", public, "", nil); !adminSameJSON(t, after.Raw, got.Raw) {
		t.Errorf("public artist = %s", after.Raw)
	}
	got = a.do(200, "PATCH", path, object{"sort_name": "", "bio": object{}})
	equal(t, "cleared bio", got.Get("artist.bio"), nil)
	equal(t, "cleared sort name", got.Text("artist.sort_name"), "")
	equal(t, "kept name", got.Text("artist.name"), "Joni")
	for field, body := range map[string]object{
		"name": {"name": " "}, "sort_name": {"sort_name": strings.Repeat("a", 501)}, "bio.source_url": {"name": "Not saved", "bio": object{"text": "x", "source_url": "nope"}},
	} {
		a.ExpectError(invalidArgument, field, "PATCH", "/v1/admin/"+path, a.token, body)
	}
	equal(t, "name after errors", a.Expect(200, "GET", public, "", nil).Text("artist.name"), "Joni")
	a.do(404, "PATCH", "artists/"+adminMissing, object{"name": "x"})
	a.do(501, "PUT", path+"/image", object{"url": "https://example.com"})
	a.do(501, "DELETE", path+"/image", nil)
}
