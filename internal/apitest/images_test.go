package apitest

import (
	"bytes"
	"context"
	"image"
	"image/color"
	_ "image/jpeg"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/SSinghNet/music-central/internal/database/databasetest"
	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/images/imagestest"
	"github.com/SSinghNet/music-central/internal/queue"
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
	return upload.Text("upload_id"), a.sendFile(upload, body)
}

func (a *API) sendFile(upload Response, body []byte) int {
	a.t.Helper()
	req, err := http.NewRequestWithContext(a.t.Context(), "PUT", upload.Text("upload_url"), bytes.NewReader(body))
	if err != nil {
		a.t.Fatal(err)
	}
	headers, _ := upload.Get("headers").(map[string]any)
	for name := range headers {
		req.Header.Set(name, upload.Text("headers."+name))
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		a.t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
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

func TestAnUploadAddressWorksOnce(t *testing.T) {
	api := startWithImages(t)
	token, picture := api.Login("avery"), imagestest.PNG(t, 20, 10, color.Black)
	upload := api.Expect(200, "POST", "/v1/uploads", token, object{"content_type": "image/png", "size_bytes": len(picture)})
	equal(t, "first file", api.sendFile(upload, picture), 200)
	equal(t, "second file", api.sendFile(upload, picture), 412)
	use := object{"upload_id": upload.Text("upload_id")}
	api.Expect(200, "PUT", "/v1/me/picture", token, use)
	equal(t, "file after use", api.sendFile(upload, picture), 412)
	headers, _ := upload.Get("headers").(map[string]any)
	delete(headers, "If-None-Match")
	equal(t, "file without the condition", api.sendFile(upload, picture), 403)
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

func TestDeletingTheOnlyCoverListsItAsMissing(t *testing.T) {
	api := startWithImages(t)
	admin := api.Login("admin")
	statuses := func(release string) []string {
		t.Helper()
		found := []string{}
		for _, item := range api.Items("/v1/admin/pending?kinds=PENDING_KIND_MISSING_COVER", "items", admin) {
			if item.Text("release_id") == release {
				found = append(found, item.Text("status"))
			}
		}
		return found
	}
	add := func(release string) string {
		t.Helper()
		body := object{"upload_id": api.upload(admin, imagestest.PNG(t, 9, 9, color.White))}
		return api.Expect(200, "POST", "/v1/admin/releases/"+release+"/covers", admin, body).Text("cover.id")
	}
	remove := func(release, cover string) {
		t.Helper()
		api.Expect(200, "DELETE", "/v1/admin/releases/"+release+"/covers/"+cover, admin, nil)
	}

	flagged := api.Release("rival-dealer")
	first, second := add(flagged), add(flagged)
	remove(flagged, first)
	equal(t, "with a cover left", statuses(flagged), []string{"PENDING_STATUS_RESOLVED"})
	remove(flagged, second)
	equal(t, "without a cover", statuses(flagged), []string{"PENDING_STATUS_ESCALATED"})
	add(flagged)
	equal(t, "with a new cover", statuses(flagged), []string{"PENDING_STATUS_RESOLVED"})

	added := api.AddAlbums(newAlbum{title: "Handled", artist: "Someone"}, newAlbum{title: "Still waiting", artist: "Someone"})
	handled, waiting := added[0], added[1]
	api.Change(func(ctx context.Context, q *db.Queries) error { return q.CoverHandled(ctx, uuid.MustParse(handled)) })
	for range 2 {
		remove(handled, add(handled))
		equal(t, "never flagged before", statuses(handled), []string{"PENDING_STATUS_ESCALATED"})
	}
	kind := queuePrefix + "COVERS"
	api.Expect(200, "POST", retryPath, admin, object{"kind": kind, "all": true})
	equal(t, "after retrying every cover", statuses(handled), []string{"PENDING_STATUS_ESCALATED"})
	for _, failure := range api.Items(failuresPath+"?kind="+kind, "failures", admin) {
		if failure.Text("release_id") == handled {
			api.Expect(200, "POST", retryPath, admin, object{"kind": kind, "ids": []string{failure.Text("id")}})
		}
	}
	equal(t, "after retrying this cover", statuses(handled), []string{"PENDING_STATUS_RETRYING"})
	remove(handled, add(handled))
	remove(waiting, add(waiting))
	equal(t, "cover still to be looked up", statuses(waiting), []string{})

	item := api.Items("/v1/admin/pending?kinds=PENDING_KIND_MISSING_COVER&q=handled", "items", admin)[0].Text("id")
	api.Expect(200, "POST", "/v1/admin/pending/"+item+"/dismiss", admin, object{})
	remove(handled, add(handled))
	equal(t, "dismissed", statuses(handled), []string{"PENDING_STATUS_DISMISSED"})
}

func TestADeletedCoverThatFailedBeforeIsNotRetriedWithAllOthers(t *testing.T) {
	api := startWithImages(t)
	admin, release := api.Login("admin"), api.Release("rival-dealer")
	item := api.Items("/v1/admin/pending?kinds=PENDING_KIND_MISSING_COVER", "items", admin)[0]
	equal(t, "release", item.Text("release_id"), release)
	equal(t, "failed tries", item.Get("retry_count"), 3)
	path := "/v1/admin/pending/" + item.Text("id")
	api.Expect(200, "POST", path+"/dismiss", admin, object{})
	cover := api.Expect(200, "POST", "/v1/admin/releases/"+release+"/covers", admin, object{"upload_id": api.upload(admin, imagestest.PNG(t, 9, 9, color.White))}).Text("cover.id")
	api.Expect(200, "DELETE", "/v1/admin/releases/"+release+"/covers/"+cover, admin, nil)
	equal(t, "status after the deletion", api.Expect(200, "GET", path, admin, nil).Text("item.status"), "PENDING_STATUS_DISMISSED")
	api.Expect(200, "POST", path+"/restore", admin, object{})
	retried := api.Expect(200, "POST", retryPath, admin, object{"kind": queuePrefix + "COVERS", "all": true})
	equal(t, "retried covers", retried.Get("retried_count"), 0)
	equal(t, "status after retrying all", api.Expect(200, "GET", path, admin, nil).Text("item.status"), "PENDING_STATUS_ESCALATED")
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

func TestAdminRemovesAPicture(t *testing.T) {
	api := startWithImages(t)
	token, admin := api.Login("avery"), api.Login("admin")
	api.Expect(200, "PUT", "/v1/me/picture", token, object{"upload_id": api.upload(token, imagestest.PNG(t, 20, 10, color.Black))})
	path := "/v1/admin/users/" + api.User("avery") + "/picture"
	api.Expect(403, "DELETE", path, token, nil)
	for range 2 {
		api.Expect(200, "DELETE", path, admin, nil)
	}
	equal(t, "picture", api.Expect(200, "GET", "/v1/me", token, nil).Text("profile.picture_url"), "")
	api.ExpectError(notFound, "", "DELETE", "/v1/admin/users/"+absentID+"/picture", admin, nil)
}

func TestAPhotoSetOrRemovedByHandClearsItsFailure(t *testing.T) {
	api := startWithImages(t)
	admin, artist := api.Login("admin"), api.Artist("blue")
	path := "/v1/admin/artists/" + artist + "/image"
	for method, body := range map[string]any{"PUT": object{"upload_id": api.upload(admin, imagestest.PNG(t, 9, 9, color.White))}, "DELETE": nil} {
		api.fail(queue.ArtistPhotos, artist)
		equal(t, "failed before "+method, api.queueCounts("ARTIST_PHOTOS")[2], 1)
		api.Expect(200, method, path, admin, body)
		equal(t, "failed after "+method, api.queueCounts("ARTIST_PHOTOS")[2], 0)
		equal(t, "failures after "+method, databasetest.Count(t, api.Pool, "queue_failures"), 0)
	}
}

func TestAdminSetsAnArtistPhoto(t *testing.T) {
	api := startWithImages(t)
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write(imagestest.PNG(t, 30, 30, color.Black)) }))
	t.Cleanup(source.Close)
	admin, artist := api.Login("admin"), api.Artist("blue")
	path := "/v1/admin/artists/" + artist + "/image"
	first := api.Expect(200, "PUT", path, admin, object{
		"url": source.URL, "credit": object{"author": "Someone", "license": "CC BY 4.0", "license_url": "https://example.com/l", "source_url": "https://example.com/s"},
	})
	address := first.Text("artist.image_url")
	if code, _, _ := imagestest.Get(t, address); code != 200 {
		t.Errorf("photo = %d", code)
	}
	public := api.Expect(200, "GET", "/v1/artists/"+artist, "", nil)
	equal(t, "public photo", public.Text("artist.image_url"), address)
	equal(t, "author", public.Text("artist.image_credit.author"), "Someone")
	equal(t, "license", public.Text("artist.image_credit.license"), "CC BY 4.0")
	equal(t, "license URL", public.Text("artist.image_credit.license_url"), "https://example.com/l")
	equal(t, "source URL", public.Text("artist.image_credit.source_url"), "https://example.com/s")

	second := api.Expect(200, "PUT", path, admin, object{"upload_id": api.upload(admin, imagestest.PNG(t, 9, 9, color.White))})
	if second.Text("artist.image_url") == address || second.Text("artist.image_credit.author") != "" {
		t.Errorf("second photo = %s", second.Raw)
	}
	for field, body := range map[string]object{
		"url": {"url": "file:///etc/passwd"}, "upload_id": {"upload_id": absentID}, "image": {},
		"credit.license_url": {"url": source.URL, "credit": object{"license_url": "javascript:alert(1)"}},
	} {
		api.ExpectError(invalidArgument, field, "PUT", path, admin, body)
	}
	equal(t, "photo after errors", api.Expect(200, "GET", "/v1/artists/"+artist, "", nil).Text("artist.image_url"), second.Text("artist.image_url"))
	for range 2 {
		api.Expect(200, "DELETE", path, admin, nil)
	}
	removed := api.Expect(200, "GET", "/v1/artists/"+artist, "", nil)
	equal(t, "removed photo", removed.Text("artist.image_url"), "")
	equal(t, "removed credit", removed.Get("artist.image_credit"), nil)
	for _, method := range []string{"PUT", "DELETE"} {
		api.ExpectError(notFound, "", method, "/v1/admin/artists/"+absentID+"/image", admin, map[string]any{"PUT": object{"url": source.URL}}[method])
	}
}

func TestDeletingAReleaseDeletesItsCovers(t *testing.T) {
	api := startWithImages(t)
	admin, release := api.Login("admin"), api.AddAlbums(newAlbum{title: "Covered", artist: "Someone"})[0]
	for _, tint := range []color.Color{color.Black, color.White} {
		api.Expect(200, "POST", "/v1/admin/releases/"+release+"/covers", admin, object{"upload_id": api.upload(admin, imagestest.PNG(t, 9, 9, tint))})
	}
	before := databasetest.Count(t, api.Pool, "unused_images")
	api.Expect(200, "DELETE", "/v1/admin/releases/"+release, admin, nil)
	equal(t, "images to delete", databasetest.Count(t, api.Pool, "unused_images"), before+2)
}

func TestSmallCoversAreServedAndDeletedWithTheirCover(t *testing.T) {
	api := startWithImages(t)
	admin, release := api.Login("admin"), api.AddAlbums(newAlbum{title: "Large", artist: "Someone"})[0]
	covers := "/v1/admin/releases/" + release + "/covers"
	add := func(size int) string {
		body := object{"upload_id": api.upload(admin, imagestest.PNG(t, size, size, color.Black)), "shown": true}
		return api.Expect(200, "POST", covers, admin, body).Text("cover.id")
	}
	list := api.Expect(200, "POST", "/v1/lists", admin, object{"name": "Large"}).Text("list.id")
	api.Expect(200, "POST", "/v1/lists/"+list+"/items", admin, object{"release_id": release})
	addresses := func() (full, small string) {
		t.Helper()
		got := api.Expect(200, "GET", "/v1/releases/"+release, "", nil)
		full, small = got.Text("release.cover_url"), got.Text("release.small_cover_url")
		summary := api.Items("/v1/search?q=large&types=SEARCH_TYPE_RELEASE", "releases", "")[0]
		equal(t, "summary", []string{summary.Text("cover_url"), summary.Text("small_cover_url")}, []string{full, small})
		shown := api.Expect(200, "GET", "/v1/lists/"+list, "", nil)
		equal(t, "list", []any{shown.Get("list.cover_urls"), shown.Get("list.small_cover_urls")}, []any{[]any{full}, []any{small}})
		return full, small
	}
	large := add(700)
	full, small := addresses()
	if full == small || small == "" {
		t.Fatalf("addresses = %q and %q", full, small)
	}
	for address, side := range map[string]int{full: 700, small: 640} {
		code, body, _ := imagestest.Get(t, address)
		config, _, err := image.DecodeConfig(bytes.NewReader(body))
		if code != 200 || err != nil || config.Width != side {
			t.Errorf("%s = %d, %d pixels wide, %v", address, code, config.Width, err)
		}
	}
	add(600)
	if full, small := addresses(); full != small {
		t.Errorf("a small original has two addresses, %s and %s", full, small)
	}
	unused := func() int { return databasetest.Count(t, api.Pool, "unused_images") }
	before := unused()
	api.Expect(200, "DELETE", covers+"/"+large, admin, nil)
	equal(t, "deleted with the large cover", unused(), before+2)
	add(700)
	before = unused()
	api.Expect(200, "DELETE", "/v1/lists/"+list, admin, nil)
	api.Expect(200, "DELETE", "/v1/admin/releases/"+release, admin, nil)
	equal(t, "deleted with the release", unused(), before+3)
}
