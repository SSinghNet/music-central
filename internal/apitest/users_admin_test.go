package apitest

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
)

func TestListUsers(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	users := api.Items("/v1/admin/users", "users", api.Login("admin"))
	equal(t, "usernames", texts(users, "profile.username"), []string{"admin", "avery", "blake", "casey", "drew", "robin"})
	for _, user := range users {
		name := user.Text("profile.username")
		equal(t, name+" admin", user.Get("admin"), name == "admin")
		equal(t, name+" disabled", user.Get("disabled"), name == "robin")
		api.Time(user.Text("created_at"))
	}
}

func TestCreateUser(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	admin := api.Login("admin")
	user := func(username, password, displayName string) object {
		return object{"username": username, "password": password, "display_name": displayName}
	}
	for _, test := range []struct {
		body                  object
		username, displayName string
	}{
		{object{"username": "sam", "password": Password}, "sam", "sam"},
		{user(" Upper.Case_1- ", Password, "  Üpper 🎧 "), "upper.case_1-", "Üpper 🎧"},
		{user(strings.Repeat("a", 30), strings.Repeat("🎧", 10), strings.Repeat("é", 100)), strings.Repeat("a", 30), strings.Repeat("é", 100)},
		{user("007", strings.Repeat("x", 200), ""), "007", "007"},
		{object{"username": "sneaky", "password": Password, "admin": true, "disabled": true}, "sneaky", "sneaky"},
	} {
		created := api.Expect(200, "POST", "/v1/admin/users", admin, test.body)
		equal(t, "username", created.Text("user.profile.username"), test.username)
		equal(t, "display name", created.Text("user.profile.display_name"), test.displayName)
		equal(t, "admin", created.Get("user.admin"), false)
		equal(t, "disabled", created.Get("user.disabled"), false)
		api.Expect(200, "POST", "/v1/auth/login", "", object{"username": test.username, "password": test.body["password"]})
		api.Expect(200, "GET", "/v1/users/"+created.Text("user.profile.id"), "", nil)
	}
	for _, test := range []struct {
		field string
		body  any
	}{
		{"username", object{}},
		{"username", user("ab", Password, "")},
		{"username", user(strings.Repeat("a", 31), Password, "")},
		{"username", user(".abc", Password, "")},
		{"username", user("a b c", Password, "")},
		{"username", user("björk", Password, "")},
		{"username", user("abc\x00", Password, "")},
		{"username", user("abc\nabc", Password, "")},
		{"password", object{"username": "valid"}},
		{"password", user("valid", "123456789", "")},
		{"password", user("valid", strings.Repeat("x", 201), "")},
		{"display_name", user("valid", Password, strings.Repeat("x", 101))},
		{"display_name", user("valid", Password, "a\x00")},
		{"", object{"username": 1}},
	} {
		api.ExpectError(invalidArgument, test.field, "POST", "/v1/admin/users", admin, test.body)
	}
	for _, taken := range []string{"avery", "AVERY", "robin"} {
		api.ExpectError(alreadyExists, "", "POST", "/v1/admin/users", admin, user(taken, Password, ""))
	}
}

func TestConcurrentCreatesOfOneUsername(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	admin := api.Login("admin")
	statuses := make([]int, 6)
	var wait sync.WaitGroup
	for i := range statuses {
		wait.Go(func() {
			statuses[i] = api.Call("POST", "/v1/admin/users", admin, object{"username": "twin", "password": Password}).Status
		})
	}
	wait.Wait()
	slices.Sort(statuses)
	equal(t, "statuses", statuses, []int{200, 409, 409, 409, 409, 409})
}

func TestUpdateUser(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	admin := api.Login("admin")
	path := "/v1/admin/users/" + api.User("avery")
	_, refresh := api.Session("avery")

	for _, test := range []struct {
		body                  object
		username, displayName string
	}{
		{object{}, "avery", "Avery"},
		{object{"display_name": "Ave"}, "avery", "Ave"},
		{object{"username": "AVERY"}, "avery", "Ave"},
		{object{"username": "avery2"}, "avery2", "Ave"},
		{object{"id": api.User("blake"), "username": "avery3", "admin": true}, "avery3", "Ave"},
	} {
		updated := api.Expect(200, "PATCH", path, admin, test.body)
		equal(t, "id", updated.Text("user.profile.id"), api.User("avery"))
		equal(t, "username", updated.Text("user.profile.username"), test.username)
		equal(t, "display name", updated.Text("user.profile.display_name"), test.displayName)
		equal(t, "bio", updated.Text("user.profile.bio"), "Mostly Radiohead.")
		equal(t, "admin", updated.Get("user.admin"), false)
	}
	refreshed := api.Refresh(refresh)
	equal(t, "refresh after renaming", refreshed.Status, 200)
	api.Expect(401, "POST", "/v1/auth/login", "", object{"username": "avery", "password": Password})

	for _, test := range []struct {
		code  int
		field string
		body  any
	}{
		{alreadyExists, "", object{"username": "Blake", "display_name": "Not saved"}},
		{invalidArgument, "username", object{"username": ""}},
		{invalidArgument, "display_name", object{"display_name": " "}},
		{invalidArgument, "display_name", object{"display_name": strings.Repeat("x", 101)}},
		{invalidArgument, "password", object{"display_name": "Not saved", "password": "short"}},
		{invalidArgument, "", object{"disabled": "yes"}},
	} {
		api.ExpectError(test.code, test.field, "PATCH", path, admin, test.body)
	}
	equal(t, "name after errors", api.Expect(200, "GET", "/v1/users/"+api.User("avery"), "", nil).Text("profile.display_name"), "Ave")

	api.Expect(200, "PATCH", path, admin, object{"password": "a new password"})
	equal(t, "refresh after a reset", api.Refresh(refreshed.Text("tokens.refresh_token")).Status, 401)
	api.Expect(401, "POST", "/v1/auth/login", "", object{"username": "avery3", "password": Password})
	api.Expect(200, "POST", "/v1/auth/login", "", object{"username": "avery3", "password": "a new password"})
}

func TestDisabledUsersLoseAccessImmediately(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	admin := api.Login("admin")
	path := "/v1/admin/users/" + api.User("avery")
	access, refresh := api.Session("avery")
	api.Expect(200, "GET", "/v1/me", access, nil)

	equal(t, "disabled", api.Expect(200, "PATCH", path, admin, object{"disabled": true}).Get("user.disabled"), true)
	api.ExpectError(unauthenticated, "", "GET", "/v1/me", access, nil)
	api.ExpectError(unauthenticated, "", "POST", "/v1/lists", access, object{"name": "x"})
	equal(t, "refresh", api.Refresh(refresh).Status, 401)
	api.Expect(401, "POST", "/v1/auth/login", "", object{"username": "avery", "password": Password})

	equal(t, "disabled", api.Expect(200, "PATCH", path, admin, object{"disabled": false}).Get("user.disabled"), false)
	equal(t, "refresh with a token from before", api.Refresh(refresh).Status, 401)
	api.Expect(200, "GET", "/v1/me", api.Login("avery"), nil)

	self := "/v1/admin/users/" + api.User("admin")
	api.Expect(400, "PATCH", self, admin, object{"disabled": true})
	api.Expect(200, "PATCH", self, admin, object{"disabled": false, "display_name": "Boss"})
	api.Expect(200, "GET", "/v1/me", admin, nil)
}

func TestAdminsCannotSetTheirOwnPasswordAsAnAdmin(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	admin, refresh := api.Session("admin")
	self := "/v1/admin/users/" + api.User("admin")
	refused := api.ExpectError(failedCondition, "", "PATCH", self, admin, object{"password": "a new password", "display_name": "Boss"})
	if !strings.Contains(refused.Text("message"), "/v1/me/password") {
		t.Errorf("message = %q", refused.Text("message"))
	}
	equal(t, "display name", api.Expect(200, "GET", self, admin, nil).Text("user.profile.display_name"), "Admin")
	equal(t, "refresh", api.Refresh(refresh).Status, 200)
	api.Login("admin")
	api.Expect(200, "POST", "/v1/me/password", admin, object{"current_password": Password, "new_password": "a new password"})
}

func TestAdminDeletesAReview(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	admin := api.Login("admin")
	reviews := "/v1/releases/" + api.Release("ok-computer") + "/reviews"
	before := api.Items(reviews, "reviews", "")
	path := fmt.Sprintf("/v1/admin/reviews/%s", before[0].Text("id"))
	api.Expect(200, "DELETE", path, admin, nil)
	equal(t, "reviews", texts(api.Items(reviews, "reviews", ""), "id"), texts(before[1:], "id"))
	api.ExpectError(notFound, "", "DELETE", path, admin, nil)
}

func TestAdminFindsUsers(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	admin := api.Login("admin")
	api.Expect(200, "POST", "/v1/admin/users", admin, object{"username": "sam_1", "password": Password, "display_name": "Björk Samson"})
	for query, want := range map[string][]string{
		"": {"admin", "avery", "blake", "casey", "drew", "robin", "sam_1"}, "AVE": {"avery"}, "bjork": {"sam_1"}, "sam bjo": {"sam_1"},
		"_": {"sam_1"}, "%": {}, "nobody": {}, "  ": {"admin", "avery", "blake", "casey", "drew", "robin", "sam_1"},
	} {
		found := api.Expect(200, "GET", with("/v1/admin/users", "q", query), admin, nil)
		equal(t, "users for "+query, texts(items(found, "users"), "profile.username"), want)
		equal(t, "total for "+query, found.Get("total_size"), len(want))
	}
	api.ExpectError(invalidArgument, "q", "GET", with("/v1/admin/users", "q", strings.Repeat("x", 201)), admin, nil)
	api.ExpectError(invalidArgument, "q", "GET", "/v1/admin/users?q=a%00", admin, nil)
}

func TestAdminReadsAndEditsOneUser(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	admin, path := api.Login("admin"), "/v1/admin/users/"+api.User("robin")
	got := api.Expect(200, "GET", path, admin, nil)
	equal(t, "username", got.Text("user.profile.username"), "robin")
	equal(t, "disabled", got.Get("user.disabled"), true)
	equal(t, "blocked until", got.Get("user.login_blocked_until"), nil)
	equal(t, "bio", api.Expect(200, "PATCH", path, admin, object{"bio": " Hello "}).Text("user.profile.bio"), "Hello")
	equal(t, "bio after another change", api.Expect(200, "PATCH", path, admin, object{"display_name": "Rob"}).Text("user.profile.bio"), "Hello")
	equal(t, "cleared bio", api.Expect(200, "PATCH", path, admin, object{"bio": ""}).Text("user.profile.bio"), "")
	api.ExpectError(invalidArgument, "bio", "PATCH", path, admin, object{"bio": strings.Repeat("x", 2001)})
	api.Expect(501, "DELETE", path+"/picture", admin, nil)
}
