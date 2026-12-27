package apitest

import (
	"bytes"
	"image/color"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SSinghNet/music-central/internal/database/databasetest"
	"github.com/SSinghNet/music-central/internal/images/imagestest"
	"github.com/SSinghNet/music-central/internal/server"
)

func startWithImages(t *testing.T) *API {
	t.Helper()
	t.Parallel()
	return StartUsing(t, func(api *API, deps *server.Dependencies) {
		deps.Images, deps.ImagesURL = imagestest.Open(t, api.Pool)
		deps.Metadata = newAdminMetadata(t)
	})
}

func (a *API) sendUpload(token string, declared int, body []byte) (id string, code int) {
	a.t.Helper()
	upload := a.Expect(200, "POST", "/v1/uploads", token, object{"content_type": "image/png", "size_bytes": declared})
	req, err := http.NewRequestWithContext(a.t.Context(), "PUT", upload.Text("upload_url"), bytes.NewReader(body))
	if err != nil {
		a.t.Fatal(err)
	}
	req.Header.Set("Content-Type", upload.Text("headers.Content-Type"))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		a.t.Fatal(err)
	}
	resp.Body.Close()
	return upload.Text("upload_id"), resp.StatusCode
}

func (a *API) upload(token string, body []byte) string {
	a.t.Helper()
	id, code := a.sendUpload(token, len(body), body)
	if code != 200 {
		a.t.Fatalf("upload = %d", code)
	}
	return id
}

func TestProfilePicture(t *testing.T) {
	api := startWithImages(t)
	token, picture := api.Login("avery"), imagestest.PNG(t, 20, 10, color.Black)
	address := api.Expect(200, "PUT", "/v1/me/picture", token, object{"upload_id": api.upload(token, picture)}).Text("profile.picture_url")
	if code, _, _ := imagestest.Get(t, address); code != 200 {
		t.Errorf("picture = %d", code)
	}
	equal(t, "own profile", api.Expect(200, "GET", "/v1/me", token, nil).Text("profile.picture_url"), address)
	equal(t, "public profile", api.Expect(200, "GET", "/v1/users/"+api.User("avery"), "", nil).Text("profile.picture_url"), address)
	equal(t, "reviewer", api.Items("/v1/users/"+api.User("avery")+"/reviews", "reviews", "")[0].Text("user.picture_url"), address)

	again := api.Expect(200, "PUT", "/v1/me/picture", token, object{"upload_id": api.upload(token, picture)}).Text("profile.picture_url")
	if again == address {
		t.Error("the new picture has the old address")
	}
	api.Expect(200, "DELETE", "/v1/me/picture", token, nil)
	api.Expect(200, "DELETE", "/v1/me/picture", token, nil)
	equal(t, "removed", api.Expect(200, "GET", "/v1/me", token, nil).Text("profile.picture_url"), "")
	equal(t, "images to delete", databasetest.Count(t, api.Pool, "unused_images"), 4)
}

func TestUploadRefusals(t *testing.T) {
	api := startWithImages(t)
	token, other := api.Login("avery"), api.Login("blake")
	for field, body := range map[string]object{
		"content_type": {"content_type": "image/svg+xml", "size_bytes": 10}, "size_bytes": {"content_type": "image/png", "size_bytes": 20<<20 + 1},
	} {
		api.ExpectError(invalidArgument, field, "POST", "/v1/uploads", token, body)
	}
	picture := imagestest.PNG(t, 20, 10, color.Black)
	if _, code := api.sendUpload(token, len(picture)-1, picture); code == 200 {
		t.Error("an upload larger than declared was accepted")
	}
	mine := api.upload(token, picture)
	for name, id := range map[string]string{
		"another user's": mine, "missing": absentID, "malformed": "../" + mine, "not an image": api.upload(other, []byte("<svg></svg>")),
	} {
		t.Run(name, func(t *testing.T) {
			api.in(t).ExpectError(invalidArgument, "upload_id", "PUT", "/v1/me/picture", other, object{"upload_id": id})
		})
	}
}

func TestAdminCovers(t *testing.T) {
	api := startWithImages(t)
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/cover":
			w.Write(imagestest.PNG(t, 30, 30, color.Black))
		case "/busy":
			w.WriteHeader(503)
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(source.Close)
	admin, release := api.Login("admin"), api.Release("rival-dealer")
	covers := "/v1/admin/releases/" + release + "/covers"
	missing := api.Items("/v1/admin/pending?kinds=PENDING_KIND_MISSING_COVER", "items", admin)[0].Text("id")

	first := api.Expect(200, "POST", covers, admin, object{"url": source.URL + "/cover"})
	equal(t, "first is shown", first.Get("cover.shown"), true)
	equal(t, "source", first.Text("cover.source"), "COVER_SOURCE_ADMIN")
	equal(t, "missing cover", api.Expect(200, "GET", "/v1/admin/pending/"+missing, admin, nil).Text("item.status"), "PENDING_STATUS_RESOLVED")
	second := api.Expect(200, "POST", covers, admin, object{"upload_id": api.upload(admin, imagestest.PNG(t, 9, 9, color.White))})
	equal(t, "second is shown", second.Get("cover.shown"), false)
	third := api.Expect(200, "POST", covers, admin, object{"url": source.URL + "/cover", "shown": true})
	equal(t, "third is shown", third.Get("cover.shown"), true)
	shown := func(want Response) {
		t.Helper()
		equal(t, "release cover", api.Expect(200, "GET", "/v1/releases/"+release, "", nil).Text("release.cover_url"), want.Text("cover.url"))
		list := api.Items(covers, "covers", admin)
		equal(t, "shown cover", list[0].Text("id"), want.Text("cover.id"))
		for _, cover := range list[1:] {
			equal(t, "other cover shown", cover.Get("shown"), false)
		}
	}
	shown(third)
	api.Expect(200, "PUT", covers+"/"+first.Text("cover.id")+"/shown", admin, object{})
	shown(first)
	api.ExpectError(notFound, "", "PUT", covers+"/"+absentID+"/shown", admin, object{})
	shown(first)
	api.Expect(200, "DELETE", covers+"/"+first.Text("cover.id"), admin, nil)
	shown(third)
	elsewhere := "/v1/admin/releases/" + api.Release("blue") + "/covers/" + third.Text("cover.id")
	api.ExpectError(notFound, "", "DELETE", elsewhere, admin, nil)
	api.ExpectError(notFound, "", "PUT", elsewhere+"/shown", admin, object{})

	for _, address := range []string{source.URL + "/none", "file:///etc/passwd", "nope", "https://example.com/" + strings.Repeat("a", 2000)} {
		api.ExpectError(invalidArgument, "url", "POST", covers, admin, object{"url": address})
	}
	api.ExpectError(invalidArgument, "image", "POST", covers, admin, object{})
	equal(t, "busy source", api.Call("POST", covers, admin, object{"url": source.URL + "/busy"}).Status, 503)
}

func TestRematchCleansUpAfterItself(t *testing.T) {
	api := startWithImages(t)
	admin, release := api.Login("admin"), api.Release("rival-dealer")
	got := api.Expect(200, "POST", "/v1/admin/releases/"+release+"/rematch", admin, adminGroup(adminNewGroup))
	for _, item := range api.Items("/v1/admin/pending?kinds=PENDING_KIND_MISSING_COVER", "items", admin) {
		if item.Text("release_id") == got.Text("release.id") {
			t.Error("the missing cover moved to the right release")
		}
	}
}
