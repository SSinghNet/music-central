package apitest

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	metadatav1 "github.com/SSinghNet/music-contracts/gen/go/music/metadata/v1"
	"github.com/google/uuid"

	"github.com/SSinghNet/music-central/internal/database/databasetest"
	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/ingest"
	"github.com/SSinghNet/music-central/internal/server"
	"github.com/SSinghNet/music-central/internal/spotify"
)

const spotifyTrack = `{"type": "track", "name": "Airbag", "duration_ms": 284000, "external_urls": {"spotify": "https://open.spotify.com/track/1"},
	"artists": [{"name": "Radiohead", "external_urls": {"spotify": "https://open.spotify.com/artist/1"}}],
	"album": {"name": "OK Computer", "release_date": "1997-05-28", "external_urls": {"spotify": "https://open.spotify.com/album/1"},
		"artists": [{"name": "Radiohead"}], "images": [{"url": "https://i.scdn.co/image/large"}, {"url": "https://i.scdn.co/image/small"}]}}`

type fakeSpotify struct {
	mu         sync.Mutex
	expiresIn  int
	valid      string
	issued     int
	refreshes  int
	calls      int
	tokenError string
	status     int
	retryAfter string
	current    string
	recent     string
	forms      []url.Values
	hang       chan struct{}
}

func (f *fakeSpotify) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	hang := f.hang
	f.mu.Unlock()
	if hang != nil && r.URL.Path == "/api/token" {
		<-hang
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if r.URL.Path == "/api/token" {
		r.ParseForm()
		f.forms = append(f.forms, r.PostForm)
		id, secret, _ := r.BasicAuth()
		if f.tokenError != "" || id != "client" || secret != "secret" || r.PostForm.Get("code") == "bad" {
			w.WriteHeader(400)
			fmt.Fprintf(w, `{"error": %q}`, map[bool]string{true: "invalid_grant", false: f.tokenError}[f.tokenError == ""])
			return
		}
		f.issued++
		f.valid = fmt.Sprintf("access-%d", f.issued)
		refresh := ""
		if r.PostForm.Get("grant_type") == "refresh_token" {
			f.refreshes++
		} else {
			refresh = `, "refresh_token": "first-refresh"`
		}
		fmt.Fprintf(w, `{"access_token": %q, "expires_in": %d%s}`, f.valid, f.expiresIn, refresh)
		return
	}
	f.calls++
	switch {
	case f.status != 0:
		w.Header().Set("Retry-After", f.retryAfter)
		w.WriteHeader(f.status)
		fmt.Fprint(w, `{"error": {"status": 429, "reason": "QUOTA_EXCEEDED"}}`)
	case r.Header.Get("Authorization") != "Bearer "+f.valid:
		w.WriteHeader(401)
	case r.URL.Path == "/v1/me/player/currently-playing" && f.current == "":
		w.WriteHeader(204)
	case r.URL.Path == "/v1/me/player/currently-playing":
		fmt.Fprint(w, f.current)
	case r.URL.Path == "/v1/me/player/recently-played" && r.URL.Query().Get("limit") == "50":
		fmt.Fprint(w, f.recent)
	default:
		w.WriteHeader(404)
	}
}

func (f *fakeSpotify) change(edit func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	edit()
}

func startSpotify(t *testing.T, metadata metadatav1.MetadataServiceClient) (*API, *fakeSpotify) {
	t.Helper()
	fake := &fakeSpotify{
		expiresIn: 3600, current: `{"is_playing": true, "progress_ms": 61000, "item": ` + spotifyTrack + `}`,
		recent: `{"items": [{"track": ` + spotifyTrack + `, "played_at": "2026-12-27T10:00:00.123Z"}, {"track": null, "played_at": "2026-12-27T09:00:00Z"}]}`,
	}
	web := httptest.NewServer(fake)
	t.Cleanup(web.Close)
	return StartWith(t, server.Dependencies{
		Metadata: metadata, Completer: ingest.Completer{},
		Spotify: &spotify.App{ClientID: "client", ClientSecret: "secret", RedirectURI: "http://127.0.0.1:8000/callback", AccountsURL: web.URL, APIURL: web.URL},
	}), fake
}

func (a *API) spotifyState(token string) string {
	a.t.Helper()
	address, err := url.Parse(a.Expect(200, "POST", "/v1/me/spotify/link", token, object{}).Text("authorize_url"))
	if err != nil {
		a.t.Fatal(err)
	}
	query := address.Query()
	if address.Path != "/authorize" || query.Get("client_id") != "client" || query.Get("response_type") != "code" || strings.Contains(address.String(), "secret") ||
		query.Get("redirect_uri") != "http://127.0.0.1:8000/callback" || query.Get("scope") != "user-read-currently-playing user-read-recently-played" {
		a.t.Errorf("authorize URL = %s", address)
	}
	return query.Get("state")
}

func (a *API) linkSpotify(token string) {
	a.t.Helper()
	a.Expect(200, "POST", "/v1/me/spotify/link/complete", token, object{"code": "good", "state": a.spotifyState(token)})
}

func (a *API) expectSpotifyNotLinked(method, path, token string, body any) {
	a.t.Helper()
	resp := a.ExpectError(failedCondition, "", method, path, token, body)
	equal(a.t, "message", resp.Text("message"), "Spotify is not linked, or the link has ended; link it again")
	equal(a.t, "details", resp.Get("details"), []any{object{
		"@type": "type.googleapis.com/google.rpc.ErrorInfo", "reason": "SPOTIFY_NOT_LINKED", "domain": "music-central", "metadata": object{},
	}})
}

func TestSpotifyLinkAndPlays(t *testing.T) {
	t.Parallel()
	api, fake := startSpotify(t, nil)
	token := api.Login("avery")
	api.expectSpotifyNotLinked("GET", "/v1/me/spotify/plays", token, nil)
	equal(t, "linked", api.Expect(200, "GET", "/v1/me/spotify", token, nil).Get("linked"), false)
	api.linkSpotify(token)
	equal(t, "exchange redirect", fake.forms[0].Get("redirect_uri"), "http://127.0.0.1:8000/callback")
	status := api.Expect(200, "GET", "/v1/me/spotify", token, nil)
	if status.Get("available") != true || status.Get("linked") != true || status.Text("linked_at") == "" {
		t.Errorf("status = %s", status.Raw)
	}
	saved := databasetest.Snapshot(t, api.Pool, "spotify_links")["spotify_links"]
	if strings.Contains(saved, "access-1") || strings.Contains(saved, "first-refresh") || strings.Contains(saved, fmt.Sprintf("%x", "first-refresh")) {
		t.Errorf("tokens are stored in the clear: %s", saved)
	}

	plays := api.Expect(200, "GET", "/v1/me/spotify/plays", token, nil)
	track := "now_playing.track."
	if plays.Get("now_playing.playing") != true || plays.Text("now_playing.progress") != "61s" || plays.Text(track+"title") != "Airbag" || plays.Text(track+"duration") != "284s" ||
		plays.Text(track+"url") != "https://open.spotify.com/track/1" || plays.Text(track+"artists.0.url") != "https://open.spotify.com/artist/1" ||
		plays.Text(track+"album.title") != "OK Computer" || plays.Get(track+"album.release_date.month") != 5.0 || plays.Text(track+"album.cover_url") != "https://i.scdn.co/image/large" {
		t.Errorf("now playing = %s", plays.Raw)
	}
	if plays.Len("recent") != 1 || plays.Text("recent.0.played_at") != "2026-12-27T10:00:00.123Z" || plays.Text("recent.0.track.album.artists.0.name") != "Radiohead" {
		t.Errorf("recent = %s", plays.Raw)
	}
	api.Expect(200, "GET", "/v1/me/spotify/plays", token, nil)
	equal(t, "calls after a second look", fake.calls, 2)

	for table, rows := range databasetest.Snapshot(t, api.Pool, "spotify_links", "listened", "releases", "new_music", "pending_items") {
		if strings.Contains(rows, "open.spotify.com") || strings.Contains(rows, "2026-12-27T10:00:00.123") {
			t.Errorf("a play was stored in %s", table)
		}
	}
	other := api.Login("blake")
	api.expectSpotifyNotLinked("GET", "/v1/me/spotify/plays", other, nil)

	for range 2 {
		api.Expect(200, "DELETE", "/v1/me/spotify", token, nil)
	}
	equal(t, "links left", databasetest.Count(t, api.Pool, "spotify_links"), 0)
	api.expectSpotifyNotLinked("GET", "/v1/me/spotify/plays", token, nil)
}

func TestSpotifyShowsOnlyTracks(t *testing.T) {
	t.Parallel()
	api, fake := startSpotify(t, nil)
	for user, current := range map[string]string{
		"avery": "", "blake": `{"is_playing": true, "item": null}`, "casey": `{"is_playing": true, "item": {"type": "episode", "name": "A podcast"}}`,
	} {
		token := api.Login(user)
		api.linkSpotify(token)
		fake.change(func() {
			fake.current = current
			fake.recent = `{"items": [{"played_at": "2026-12-27T10:00:00Z", "track": {"type": "track", "name": "Local file", "album": {"name": "", "release_date": "0000", "images": []}}}]}`
		})
		plays := api.Expect(200, "GET", "/v1/me/spotify/plays", token, nil)
		if plays.Get("now_playing") != nil || plays.Text("recent.0.track.title") != "Local file" || plays.Get("recent.0.track.album.release_date") != nil {
			t.Errorf("%s = %s", user, plays.Raw)
		}
	}
}

func TestSpotifyLinkBelongsToWhoStartedIt(t *testing.T) {
	t.Parallel()
	api, _ := startSpotify(t, nil)
	avery, blake := api.Login("avery"), api.Login("blake")
	state := api.spotifyState(avery)
	flipped := "B" + state[1:]
	for _, bad := range []string{"", "x", "!", state[:len(state)-4], flipped, state + "AAAA"} {
		api.ExpectError(invalidArgument, "state", "POST", "/v1/me/spotify/link/complete", avery, object{"code": "good", "state": bad})
	}
	api.ExpectError(invalidArgument, "state", "POST", "/v1/me/spotify/link/complete", blake, object{"code": "good", "state": state})
	api.ExpectError(invalidArgument, "code", "POST", "/v1/me/spotify/link/complete", avery, object{"code": "bad", "state": state})
	api.ExpectError(invalidArgument, "code", "POST", "/v1/me/spotify/link/complete", avery, object{"state": state})
	equal(t, "links", databasetest.Count(t, api.Pool, "spotify_links"), 0)
}

func TestDisablingAUserDeletesTheirSpotifyLink(t *testing.T) {
	t.Parallel()
	api, fake := startSpotify(t, nil)
	admin := api.Login("admin")
	other := api.Login("casey")
	api.linkSpotify(other)
	for user, change := range map[string]object{"avery": {"disabled": true}, "blake": {"disabled": true, "password": "another " + Password}} {
		api.linkSpotify(api.Login(user))
		path := "/v1/admin/users/" + api.User(user)
		api.Expect(200, "PATCH", path, admin, object{"disabled": false, "bio": "x"})
		equal(t, "links while "+user+" is enabled", databasetest.Count(t, api.Pool, "spotify_links"), 2)
		api.Expect(200, "PATCH", path, admin, change)
		equal(t, "links after disabling "+user, databasetest.Count(t, api.Pool, "spotify_links"), 1)
	}
	equal(t, "link of someone else", api.Expect(200, "GET", "/v1/me/spotify", other, nil).Get("linked"), true)

	old := api.Login("casey")
	api.Expect(200, "PATCH", "/v1/admin/users/"+api.User("casey"), admin, object{"disabled": true})
	api.ExpectError(unauthenticated, "", "GET", "/v1/me/spotify/plays", old, nil)
	api.Expect(200, "PATCH", "/v1/admin/users/"+api.User("casey"), admin, object{"disabled": false})
	api.expectSpotifyNotLinked("GET", "/v1/me/spotify/plays", api.Login("casey"), nil)
	equal(t, "calls with the deleted token", fake.calls, 0)

	api.Expect(200, "PATCH", "/v1/admin/users/"+api.User("avery"), admin, object{"disabled": false})
	token := api.Login("avery")
	equal(t, "linked after enabling", api.Expect(200, "GET", "/v1/me/spotify", token, nil).Get("linked"), false)
	api.linkSpotify(token)
	equal(t, "linked again", api.Expect(200, "GET", "/v1/me/spotify", token, nil).Get("linked"), true)
}

func TestALinkFinishedWhileTheUserIsDisabledIsNotSaved(t *testing.T) {
	t.Parallel()
	api, _ := startSpotify(t, nil)
	api.Change(func(ctx context.Context, q *db.Queries) error {
		return q.PutSpotifyLink(ctx, db.PutSpotifyLinkParams{UserID: api.Data.Users["robin"], ID: uuid.New(), AccessToken: []byte("x"), RefreshToken: []byte("x")})
	})
	equal(t, "links", databasetest.Count(t, api.Pool, "spotify_links"), 0)
}

func TestSpotifyTokenIsRefreshed(t *testing.T) {
	t.Parallel()
	api, fake := startSpotify(t, nil)
	expired, revoked := api.Login("avery"), api.Login("blake")
	fake.change(func() { fake.expiresIn = 30 })
	api.linkSpotify(expired)
	fake.change(func() { fake.expiresIn = 3600 })
	api.Expect(200, "GET", "/v1/me/spotify/plays", expired, nil)
	equal(t, "refreshes", fake.refreshes, 1)
	equal(t, "refresh token", fake.forms[len(fake.forms)-1].Get("refresh_token"), "first-refresh")

	api.linkSpotify(revoked)
	fake.change(func() { fake.valid = "something else" })
	api.Expect(200, "GET", "/v1/me/spotify/plays", revoked, nil)
	equal(t, "refreshes after a rejected token", fake.refreshes, 2)
}

func TestASlowSpotifyLeavesConnectionsForOthers(t *testing.T) {
	t.Parallel()
	api, fake := startSpotify(t, nil)
	token := api.Login("avery")
	fake.change(func() { fake.expiresIn = 30 })
	api.linkSpotify(token)
	hang := make(chan struct{})
	fake.change(func() { fake.expiresIn, fake.hang = 3600, hang })

	const looks = 20
	statuses := make(chan int, looks)
	for range looks {
		go func() { statuses <- api.Call("GET", "/v1/me/spotify/plays", token, nil).Status }()
	}
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline) && api.Pool.Stat().AcquiredConns() < api.Pool.Stat().MaxConns(); {
		time.Sleep(10 * time.Millisecond)
	}
	other := make(chan int, 1)
	go func() { other <- api.Call("GET", "/v1/releases", "", nil).Status }()
	select {
	case status := <-other:
		equal(t, "status for someone else", status, 200)
	case <-time.After(5 * time.Second):
		t.Error("a slow Spotify held up the list of releases")
	}
	close(hang)
	for range looks {
		equal(t, "status after recovery", <-statuses, 200)
	}
	equal(t, "refreshes", fake.refreshes, 1)
}

func TestAValidSpotifyTokenDoesNotWaitForSlowRefreshes(t *testing.T) {
	t.Parallel()
	api, fake := startSpotify(t, nil)
	fake.change(func() { fake.expiresIn = 30 })
	slow := []string{api.Login("avery"), api.Login("blake"), api.Login("casey"), api.Login("admin")}
	for _, token := range slow {
		api.linkSpotify(token)
	}
	fake.change(func() { fake.expiresIn = 3600 })
	_, valid := api.CreateUser("valid")
	api.linkSpotify(valid)
	hang := make(chan struct{})
	fake.change(func() { fake.hang = hang })

	var done sync.WaitGroup
	for _, token := range slow {
		done.Go(func() { api.Call("GET", "/v1/me/spotify/plays", token, nil) })
	}
	for deadline := time.Now().Add(5 * time.Second); api.Pool.Stat().AcquiredConns() < int32(len(slow)); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the slow refreshes did not start")
		}
	}
	answer := make(chan int, 1)
	go func() { answer <- api.Call("GET", "/v1/me/spotify/plays", valid, nil).Status }()
	select {
	case status := <-answer:
		equal(t, "status with a valid token", status, 200)
	case <-time.After(5 * time.Second):
		t.Error("a valid token waited for the slow refreshes of others")
	}
	close(hang)
	done.Wait()
}

func TestSpotifyFailures(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name       string
		edit       func(*fakeSpotify)
		want       int
		stillLinks bool
	}{
		{"access was removed", func(f *fakeSpotify) { f.valid, f.tokenError = "", "invalid_grant" }, 400, false},
		{"client is wrong", func(f *fakeSpotify) { f.valid, f.tokenError = "", "invalid_client" }, 503, true},
		{"account not allowed", func(f *fakeSpotify) { f.status = 403 }, 403, true},
		{"Spotify is down", func(f *fakeSpotify) { f.status = 502 }, 503, true},
		{"quota is used up", func(f *fakeSpotify) { f.status, f.retryAfter = 429, "120" }, 429, true},
		{"not JSON", func(f *fakeSpotify) { f.recent = "<html>" }, 503, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			api, fake := startSpotify(t, nil)
			token := api.Login("avery")
			api.linkSpotify(token)
			fake.change(func() { test.edit(fake) })
			resp := api.Expect(test.want, "GET", "/v1/me/spotify/plays", token, nil)
			if resp.Text("message") == "" || strings.Contains(resp.Raw, "secret") || strings.Contains(resp.Raw, "access-") {
				t.Errorf("error = %s", resp.Raw)
			}
			equal(t, "linked", api.Expect(200, "GET", "/v1/me/spotify", token, nil).Get("linked"), test.stillLinks)
			equal(t, "error says that Spotify is not linked", strings.Contains(resp.Raw, "SPOTIFY_NOT_LINKED"), !test.stillLinks)
			if test.want == 429 {
				calls := fake.calls
				api.Expect(429, "GET", "/v1/me/spotify/plays", token, nil)
				equal(t, "calls while paused", fake.calls, calls)
			}
		})
	}
}

func TestAddSpotifyRelease(t *testing.T) {
	t.Parallel()
	metadata := newAdminMetadata(t)
	api, _ := startSpotify(t, metadata)
	token := api.Login("avery")
	pick := object{"title": "Loveless", "artists": []string{"My Bloody Valentine"}, "type": "RELEASE_TYPE_ALBUM", "release_date": object{"year": 1991}}
	api.expectSpotifyNotLinked("POST", "/v1/me/spotify/releases", token, pick)
	api.linkSpotify(token)
	api.ExpectError(notFound, "", "POST", "/v1/me/spotify/releases", token, pick)
	metadata.match = &metadatav1.ReleaseMatch{Release: &metadatav1.ReleaseSummary{Id: adminNewGroup}}
	added := api.Expect(200, "POST", "/v1/me/spotify/releases", token, pick).Text("release.id")
	equal(t, "second add", api.Expect(200, "POST", "/v1/me/spotify/releases", token, pick).Text("release.id"), added)
	api.Expect(200, "PUT", "/v1/releases/"+added+"/listened", token, nil)
	for field, value := range map[string]any{"title": " ", "artists": []string{}, "artists[0]": []string{""}, "type": "RELEASE_TYPE_EP", "release_date": object{"month": 13, "year": 1}} {
		bad := object{"title": "x", "artists": []string{"y"}, "type": "RELEASE_TYPE_TRACK"}
		bad[strings.TrimSuffix(field, "[0]")] = value
		api.ExpectError(invalidArgument, field, "POST", "/v1/me/spotify/releases", token, bad)
	}
	metadata.fail(14, "busy")
	equal(t, "status when music-metadata is down", api.Call("POST", "/v1/me/spotify/releases", token, pick).Status, 503)
}

func TestSpotifyIsOptional(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	token := api.Login("avery")
	equal(t, "available", api.Expect(200, "GET", "/v1/me/spotify", token, nil).Get("available"), false)
	api.Expect(501, "POST", "/v1/me/spotify/link", token, object{})
	api.Expect(501, "GET", "/v1/me/spotify/plays", token, nil)
	for _, redirect := range []string{"", "http://localhost:8000/callback", "http://example.com/callback", "/callback"} {
		if (spotify.App{ClientID: "a", ClientSecret: "b", RedirectURI: redirect}).Check() == nil {
			t.Errorf("redirect %q was accepted", redirect)
		}
	}
	for _, redirect := range []string{"https://example.com/callback", "http://127.0.0.1:8000/callback", "http://[::1]:8000/callback"} {
		if err := (spotify.App{ClientID: "a", ClientSecret: "b", RedirectURI: redirect}).Check(); err != nil {
			t.Errorf("redirect %q: %v", redirect, err)
		}
	}
}
