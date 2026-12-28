package apitest

import (
	"maps"
	"net/url"
	"strings"
	"testing"
	"time"

	centralv1 "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/SSinghNet/music-central/internal/database/databasetest"
)

const injectedSleep = 5 * time.Second

var injections = []string{
	`' OR '1'='1`,
	`' OR 1=1 --`,
	`'; DROP TABLE users CASCADE; --`,
	`'); DELETE FROM reviews; --`,
	`' || pg_sleep(5) || '`,
	`1; SELECT pg_sleep(5)`,
	`' UNION SELECT password_hash FROM users --`,
	`\'; TRUNCATE releases CASCADE; --`,
	`$1`, `@id`, `{'},{"`, `" OR ""="`, `$$; DROP TABLE tags; $$`,
}

func textFields(message protoreflect.MessageDescriptor, prefix string) map[string]bool {
	fields := map[string]bool{}
	for i := range message.Fields().Len() {
		field := message.Fields().Get(i)
		name := prefix + string(field.Name())
		switch {
		case field.Kind() == protoreflect.StringKind:
			fields[name] = field.IsList()
		case field.Kind() == protoreflect.MessageKind && !field.IsList():
			maps.Copy(fields, textFields(field.Message(), name+"."))
		}
	}
	return fields
}

func requests(t testing.TB) map[string]protoreflect.MessageDescriptor {
	t.Helper()
	inputs := map[string]protoreflect.MessageDescriptor{}
	for _, file := range []protoreflect.FileDescriptor{
		centralv1.File_music_central_v1_account_proto, centralv1.File_music_central_v1_catalog_proto,
		centralv1.File_music_central_v1_library_proto, centralv1.File_music_central_v1_admin_proto,
		centralv1.File_music_central_v1_spotify_proto, centralv1.File_music_central_v1_social_proto,
	} {
		for i := range file.Services().Len() {
			service := file.Services().Get(i)
			for j := range service.Methods().Len() {
				method := service.Methods().Get(j)
				inputs["/"+string(service.FullName())+"/"+string(method.Name())] = method.Input()
			}
		}
	}
	return inputs
}

func bodyWith(field string, value any) object {
	names := strings.Split(field, ".")
	body := object{names[len(names)-1]: value}
	for i := len(names) - 2; i >= 0; i-- {
		body = object{names[i]: body}
	}
	return body
}

func TestNoTextFieldAllowsSQLInjection(t *testing.T) {
	t.Parallel()
	api := Start(t, unreachableMetadata(t))
	admin := api.Login("admin")
	catalog := []string{"releases", "artists", "reviews", "tags", "release_tags", "new_music", "pending_items", "legacy_albums"}
	before, users := databasetest.Snapshot(t, api.Pool, catalog...), databasetest.Count(t, api.Pool, "users")
	inputs := requests(t)
	sent := 0
	for _, op := range operations(t) {
		for field, list := range textFields(inputs[op.name], "") {
			for _, injection := range injections {
				path, body := op.at(absentID), op.body()
				switch {
				case strings.Contains(op.path, "{"+field+"}"):
					path = op.at(url.PathEscape(injection))
				case op.hasBody && list:
					body = bodyWith(field, []string{injection})
				case op.hasBody:
					body = bodyWith(field, injection)
				default:
					path = with(path, field, injection)
				}
				started := time.Now()
				resp := api.Call(op.method, path, admin, body)
				sent++
				if resp.Status == 500 || strings.Contains(resp.Raw, "SQLSTATE") || strings.Contains(resp.Raw, "$argon2id") {
					t.Errorf("%s %s with %s = %q got %d: %.300s", op.method, op.path, field, injection, resp.Status, resp.Raw)
				}
				if took := time.Since(started); took >= injectedSleep {
					t.Errorf("%s %s with %s = %q took %s", op.method, op.path, field, injection, took)
				}
			}
		}
	}
	if sent < 500 {
		t.Errorf("only %d requests were sent", sent)
	}
	for table, rows := range databasetest.Snapshot(t, api.Pool, catalog...) {
		if rows != before[table] {
			t.Errorf("%s changed", table)
		}
	}
	equal(t, "users", databasetest.Count(t, api.Pool, "users"), users)
}

func TestInjectedTextIsStoredAsText(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	admin, avery := api.Login("admin"), api.Login("avery")
	release := api.Release("blue")
	before := databasetest.Snapshot(t, api.Pool, "releases", "artists", "new_music", "covers")
	for _, injection := range injections {
		list := api.Expect(200, "POST", "/v1/lists", avery, object{"name": injection, "description": injection})
		equal(t, "list name", list.Text("list.name"), injection)
		equal(t, "saved list name", api.Expect(200, "GET", "/v1/lists/"+list.Text("list.id"), "", nil).Text("list.name"), injection)
		api.Expect(200, "PATCH", "/v1/me", avery, object{"display_name": injection, "bio": injection})
		equal(t, "bio", api.Expect(200, "GET", "/v1/users/"+api.User("avery"), "", nil).Text("profile.bio"), injection)
		review := api.Expect(200, "PUT", "/v1/releases/"+release+"/review", avery, object{"score": 50, "text_markdown": injection})
		equal(t, "review", review.Text("review.text_markdown"), injection)
		tag := api.Expect(200, "POST", "/v1/admin/releases/"+release+"/tags", admin, object{"name": injection})
		equal(t, "tag", tag.Text("tag.name"), injection)
		found := api.Items("/v1/search?types=SEARCH_TYPE_TAG&q="+url.QueryEscape(injection), "tags", "")
		equal(t, "tag found by its name", texts(found, "name"), []string{injection})
	}
	for table, rows := range databasetest.Snapshot(t, api.Pool, "releases", "artists", "new_music", "covers") {
		if rows != before[table] {
			t.Errorf("%s changed", table)
		}
	}
	equal(t, "users", databasetest.Count(t, api.Pool, "users"), len(api.Data.Users))
}

func TestInjectionCannotWidenAFilterOrALogin(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	admin := api.Login("admin")
	for _, injection := range injections {
		escaped := url.QueryEscape(injection)
		equal(t, "new music", len(api.Items("/v1/new-music?sources="+escaped, "items", "")), 0)
		equal(t, "new music by label", len(api.Items("/v1/new-music?special_labels="+escaped, "items", "")), 0)
		equal(t, "pending items", len(api.Items("/v1/admin/pending?sources="+escaped, "items", admin)), 0)
		equal(t, "releases found", len(api.Items("/v1/search?types=SEARCH_TYPE_RELEASE&q="+escaped, "releases", "")), 0)
		for _, login := range []object{
			{"username": "admin" + injection, "password": "x"}, {"username": injection, "password": injection}, {"username": "admin", "password": injection},
		} {
			if got := api.Call("POST", "/v1/auth/login", "", login).Status; got != 401 && got != 429 {
				t.Errorf("login with %v got %d", login, got)
			}
		}
		equal(t, "refresh status", api.Call("POST", "/v1/auth/refresh", "", object{"refresh_token": injection}).Status, 401)
		for _, raw := range []string{injection, pageToken(injection), pageToken("1" + injection)} {
			equal(t, "page token status", api.Call("GET", with("/v1/releases", "page_token", raw), "", nil).Status, 400)
		}
	}
}
