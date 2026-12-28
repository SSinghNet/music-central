package apitest

import (
	"strings"
	"testing"
)

func TestMe(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	token := api.Login("avery")
	me := api.Expect(200, "GET", "/v1/me", token, nil)
	equal(t, "me", me.Body, object{"admin": false, "listened_count": 12, "profile": object{
		"id": api.User("avery"), "username": "avery", "display_name": "Avery", "bio": "Mostly Radiohead.", "picture_url": "",
		"review_count": 12, "list_count": 2, "follower_count": 0, "following_count": 0,
	}})
	equal(t, "admin", api.Expect(200, "GET", "/v1/me", api.Login("admin"), nil).Get("admin"), true)
}

func TestUpdateMe(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	token := api.Login("avery")
	for _, test := range []struct {
		name             string
		body             any
		displayName, bio string
	}{
		{"nothing", object{}, "Avery", "Mostly Radiohead."},
		{"bio only", object{"bio": "New"}, "Avery", "New"},
		{"name only", object{"display_name": "  Åvery 🎧 "}, "Åvery 🎧", "New"},
		{"nulls", object{"display_name": nil, "bio": nil}, "Åvery 🎧", "New"},
		{"empty bio", object{"bio": ""}, "Åvery 🎧", ""},
		{"longest", object{"display_name": strings.Repeat("🎧", 100), "bio": strings.Repeat("é", 2000)}, strings.Repeat("🎧", 100), strings.Repeat("é", 2000)},
		{"shortest", object{"display_name": "a", "bio": "b"}, "a", "b"},
		{"fields that are not editable", object{"username": "root", "admin": true, "id": absentID}, "a", "b"},
		{"camel case", `{"displayName": "Camel"}`, "Camel", "b"},
	} {
		t.Run(test.name, func(t *testing.T) {
			api := api.in(t)
			updated := api.Expect(200, "PATCH", "/v1/me", token, test.body)
			me := api.Expect(200, "GET", "/v1/me", token, nil)
			equal(t, "response", updated.Get("profile"), me.Get("profile"))
			equal(t, "display name", me.Text("profile.display_name"), test.displayName)
			equal(t, "bio", me.Text("profile.bio"), test.bio)
			equal(t, "username", me.Text("profile.username"), "avery")
			equal(t, "admin", me.Get("admin"), false)
		})
	}
	for _, test := range []struct {
		field string
		body  any
	}{
		{"display_name", object{"display_name": ""}},
		{"display_name", object{"display_name": " \t\n"}},
		{"display_name", object{"display_name": strings.Repeat("a", 101)}},
		{"display_name", object{"display_name": "a\x00b"}},
		{"bio", object{"bio": strings.Repeat("a", 2001)}},
		{"bio", object{"bio": "\x00"}},
		{"bio", object{"display_name": "Not saved", "bio": "\x00"}},
		{"", object{"display_name": 1}},
		{"", object{"bio": []string{"x"}}},
		{"", `{"bio": "\ud800"}`},
	} {
		api.ExpectError(invalidArgument, test.field, "PATCH", "/v1/me", token, test.body)
	}
	equal(t, "name after errors", api.Expect(200, "GET", "/v1/me", token, nil).Text("profile.display_name"), "Camel")
}

func TestChangePassword(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	token, refresh := api.Session("avery")
	_, otherRefresh := api.Session("avery")
	_, blakeRefresh := api.Session("blake")
	change := func(current, next string) object { return object{"current_password": current, "new_password": next} }

	for _, test := range []struct {
		field string
		body  any
	}{
		{"new_password", object{}},
		{"new_password", object{"current_password": Password}},
		{"new_password", change(Password, "123456789")},
		{"new_password", change(Password, strings.Repeat("🎧", 9))},
		{"new_password", change(Password, strings.Repeat("x", 201))},
		{"current_password", object{"new_password": "long enough"}},
		{"current_password", change("wrong password", "long enough")},
		{"", object{"current_password": 5}},
	} {
		api.ExpectError(invalidArgument, test.field, "POST", "/v1/me/password", token, test.body)
	}
	equal(t, "refresh after failed changes", api.Refresh(refresh).Status, 200)

	current := Password
	for _, next := range []string{strings.Repeat("a", 10), strings.Repeat("🎧", 200), " spaces matter ", "null \x00 inside"} {
		api.Expect(200, "POST", "/v1/me/password", token, change(current, next))
		api.ExpectError(unauthenticated, "", "POST", "/v1/auth/login", "", object{"username": "avery", "password": current})
		api.Expect(200, "POST", "/v1/auth/login", "", object{"username": "avery", "password": next})
		current = next
	}
	equal(t, "refresh of another session", api.Refresh(otherRefresh).Status, 401)
	equal(t, "refresh of another user", api.Refresh(blakeRefresh).Status, 200)
}

func TestUserProfile(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	equal(t, "profile", api.Expect(200, "GET", "/v1/users/"+api.User("blake"), "", nil).Body, object{"profile": object{
		"id": api.User("blake"), "username": "blake", "display_name": "Blake 🎧", "bio": "Electronic music, and Björk.", "picture_url": "",
		"review_count": 6, "list_count": 1, "follower_count": 0, "following_count": 0,
	}})
}
