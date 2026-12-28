package apitest

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	metadatav1 "github.com/SSinghNet/music-contracts/gen/go/music/metadata/v1"
	"github.com/google/uuid"
	"google.golang.org/genproto/googleapis/type/date"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/SSinghNet/music-central/internal/database"
	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/store"
)

type object = map[string]any

const (
	absentID = "00000000-0000-7000-8000-000000000000"

	invalidArgument  = 3
	notFound         = 5
	alreadyExists    = 6
	failedCondition  = 9
	permissionDenied = 7
	unauthenticated  = 16
)

var statusOfCode = map[int]int{invalidArgument: 400, notFound: 404, alreadyExists: 409, failedCondition: 400, permissionDenied: 403, unauthenticated: 401}

func (a *API) in(t testing.TB) *API {
	copied := *a
	copied.t = t
	return &copied
}

func (a *API) ExpectError(code int, field, method, path, token string, body any) Response {
	a.t.Helper()
	resp := a.Expect(statusOfCode[code], method, path, token, body)
	if resp.Get("code") != float64(code) || resp.Text("message") == "" {
		a.t.Errorf("%s %s error = %s, want code %d and a message", method, path, resp.Raw, code)
	}
	if field != "" && resp.Text("details.0.field_violations.0.field") != field {
		a.t.Errorf("%s %s error = %s, want a problem with %s", method, path, resp.Raw, field)
	}
	return resp
}

func (a *API) Items(path, key, token string) []Response {
	a.t.Helper()
	return items(a.Expect(200, "GET", path, token, nil), key)
}

func items(resp Response, key string) []Response {
	raw, _ := resp.Get(key).([]any)
	var out []Response
	for _, item := range raw {
		body, _ := item.(object)
		out = append(out, Response{Body: body})
	}
	return out
}

func (a *API) Walk(path, key, token string, size int) []Response {
	a.t.Helper()
	var (
		all    []Response
		totals []any
	)
	pageToken := ""
	for range 1000 {
		resp := a.Expect(200, "GET", with(path, "page_size", fmt.Sprint(size), "page_token", pageToken), token, nil)
		page := items(resp, key)
		pageToken = resp.Text("next_page_token")
		if len(page) > size || (pageToken != "" && len(page) != size) {
			a.t.Fatalf("%s with page_size %d returned %d items, next = %q", path, size, len(page), pageToken)
		}
		all = append(all, page...)
		totals = append(totals, resp.Get(totalKey(path, key)))
		if pageToken == "" {
			for _, total := range totals {
				equal(a.t, "total of "+path, total, len(all))
			}
			return all
		}
	}
	a.t.Fatalf("%s never ends", path)
	return nil
}

func totalKey(path, key string) string {
	if strings.HasPrefix(path, "/v1/search") {
		return "total_" + key
	}
	return "total_size"
}

func with(path string, pairs ...string) string {
	values := url.Values{}
	for i := 0; i < len(pairs); i += 2 {
		values.Add(pairs[i], pairs[i+1])
	}
	separator := "?"
	if strings.Contains(path, "?") {
		separator = "&"
	}
	return path + separator + values.Encode()
}

func texts(items []Response, path string) []string {
	out := []string{}
	for _, item := range items {
		out = append(out, item.Text(path))
	}
	return out
}

func sorted(values []string) []string {
	return slices.Sorted(slices.Values(values))
}

func (a *API) Keys(ids []string) []string {
	names := map[string]string{}
	for name, id := range a.Data.Releases {
		names[id.String()] = name
	}
	out := []string{}
	for _, id := range ids {
		if names[id] == "" {
			out = append(out, id)
		} else {
			out = append(out, names[id])
		}
	}
	return out
}

func (a *API) User(name string) string { return a.Data.Users[name].String() }
func (a *API) List(key string) string  { return a.Data.Lists[key].String() }

func (a *API) Tag(name string) string {
	a.t.Helper()
	for _, tag := range a.Items("/v1/tags?page_size=100", "tags", "") {
		if tag.Text("name") == name {
			return tag.Text("id")
		}
	}
	a.t.Fatalf("no tag named %q", name)
	return ""
}

func (a *API) Artist(release string) string {
	a.t.Helper()
	return a.Expect(200, "GET", "/v1/releases/"+a.Release(release), "", nil).Text("release.artist_credits.0.artist_id")
}

type newAlbum struct {
	title    string
	artist   string
	released *date.Date
}

func (a *API) AddAlbums(albums ...newAlbum) []string {
	a.t.Helper()
	var ids []string
	a.Change(func(ctx context.Context, q *db.Queries) error {
		for _, album := range albums {
			id, err := store.SaveAlbum(ctx, q, &metadatav1.Release{
				Id: uuid.NewString(), Title: album.title, PrimaryType: metadatav1.ReleaseType_RELEASE_TYPE_ALBUM, FirstReleaseDate: album.released,
				ArtistCredits: []*metadatav1.ArtistCredit{{ArtistId: uuid.NewSHA1(uuid.Nil, []byte(album.artist)).String(), Name: album.artist}},
			}, store.Edition{})
			if err != nil {
				return err
			}
			ids = append(ids, id.String())
		}
		return nil
	})
	return ids
}

func (a *API) Change(work func(context.Context, *db.Queries) error) {
	a.t.Helper()
	ctx := a.t.Context()
	if err := database.InTransaction(ctx, a.Pool, func(q *db.Queries) error { return work(ctx, q) }); err != nil {
		a.t.Fatal(err)
	}
}

func (a *API) CreateUser(username string) (id, token string) {
	a.t.Helper()
	id = a.Expect(200, "POST", "/v1/admin/users", a.Login("admin"), object{"username": username, "password": Password}).Text("user.profile.id")
	return id, a.Login(username)
}

func (a *API) Time(raw string) time.Time {
	a.t.Helper()
	at, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		a.t.Fatal(err)
	}
	return at
}

func (a *API) StatusWithHeader(path, name, value string) int {
	a.t.Helper()
	req, err := http.NewRequestWithContext(a.t.Context(), "GET", a.URL+path, nil)
	if err != nil {
		a.t.Fatal(err)
	}
	req.Header.Set(name, value)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		a.t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func pageToken(raw string) string { return base64.RawURLEncoding.EncodeToString([]byte(raw)) }

func equal(t testing.TB, what string, got, want any) {
	t.Helper()
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}

func unreachableMetadata(t testing.TB) metadatav1.MetadataServiceClient {
	t.Helper()
	conn, err := grpc.NewClient("passthrough:///unreachable", grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return nil, errors.New("unreachable") }))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return metadatav1.NewMetadataServiceClient(conn)
}
