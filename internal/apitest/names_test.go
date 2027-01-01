package apitest

import "testing"

func TestDisplayAndListNamesMustBeVisibleAndOnOneLine(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	token, admin := api.Login("avery"), api.Login("admin")
	list := api.Expect(200, "POST", "/v1/lists", token, object{"name": "Mine", "description": "two\nlines"}).Text("list.id")
	for _, name := range []string{"\u200b", "a\nb", "\u202eabc"} {
		for _, call := range []struct {
			method, path, token, field string
			body                       object
		}{
			{"PATCH", "/v1/me", token, "display_name", object{"display_name": name}},
			{"PATCH", "/v1/admin/users/" + api.User("avery"), admin, "display_name", object{"display_name": name}},
			{"POST", "/v1/admin/users", admin, "display_name", object{"username": "sam", "password": Password, "display_name": name}},
			{"POST", "/v1/lists", token, "name", object{"name": name}},
			{"PATCH", "/v1/lists/" + list, token, "name", object{"name": name}},
		} {
			api.ExpectError(invalidArgument, call.field, call.method, call.path, call.token, call.body)
		}
	}
}
