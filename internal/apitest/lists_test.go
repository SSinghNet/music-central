package apitest

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"testing"
)

func (a *API) NewList(token string, keys ...string) string {
	a.t.Helper()
	id := a.Expect(200, "POST", "/v1/lists", token, object{"name": "Test"}).Text("list.id")
	for _, key := range keys {
		a.Expect(200, "POST", "/v1/lists/"+id+"/items", token, object{"release_id": a.Release(key)})
	}
	return id
}

func (a *API) ListContents(list string) (itemIDs, keys []string) {
	a.t.Helper()
	found := a.Items("/v1/lists/"+list+"/items?page_size=100", "items", "")
	for i, item := range found {
		if item.Get("position") != float64(i+1) {
			a.t.Errorf("item %d has position %v", i+1, item.Get("position"))
		}
	}
	equal(a.t, "item_count", a.Expect(200, "GET", "/v1/lists/"+list, "", nil).Get("list.item_count"), len(found))
	return texts(found, "id"), a.Keys(texts(found, "release.id"))
}

func TestListLifecycle(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	token := api.Login("drew")
	created := api.Expect(200, "POST", "/v1/lists", token, object{"name": "  Été 🎧 ", "description": " Sun "})
	path := "/v1/lists/" + created.Text("list.id")
	for field, want := range map[string]any{
		"list.name": "Été 🎧", "list.description": "Sun", "list.item_count": 0, "list.user.username": "drew", "list.user.id": api.User("drew"),
	} {
		equal(t, field, created.Get(field), want)
	}
	equal(t, "list", api.Expect(200, "GET", path, "", nil).Raw, created.Raw)
	equal(t, "items", api.Expect(200, "GET", path+"/items", "", nil).Get("items"), []any{})

	for _, test := range []struct {
		body              object
		name, description string
	}{
		{object{"name": "Winter"}, "Winter", "Sun"},
		{object{"description": ""}, "Winter", ""},
		{object{"id": api.List("radiohead"), "description": "Snow"}, "Winter", "Snow"},
		{object{}, "Winter", "Snow"},
		{object{"name": strings.Repeat("🎧", 200), "description": strings.Repeat("é", 5000)}, strings.Repeat("🎧", 200), strings.Repeat("é", 5000)},
	} {
		updated := api.Expect(200, "PATCH", path, token, test.body)
		equal(t, "name", updated.Text("list.name"), test.name)
		equal(t, "description", updated.Text("list.description"), test.description)
		equal(t, "created_at", updated.Text("list.created_at"), created.Text("list.created_at"))
	}
	for _, test := range []struct {
		method, path, field string
		body                any
	}{
		{"POST", "/v1/lists", "name", object{}},
		{"POST", "/v1/lists", "name", object{"name": " "}},
		{"POST", "/v1/lists", "name", object{"name": strings.Repeat("a", 201)}},
		{"POST", "/v1/lists", "name", object{"name": "a\x00"}},
		{"POST", "/v1/lists", "description", object{"name": "a", "description": strings.Repeat("a", 5001)}},
		{"POST", "/v1/lists", "", object{"name": []int{1}}},
		{"PATCH", path, "name", object{"name": ""}},
		{"PATCH", path, "description", object{"name": "a", "description": "\x00"}},
	} {
		api.ExpectError(invalidArgument, test.field, test.method, test.path, token, test.body)
	}

	api.Expect(200, "POST", path+"/items", token, object{"release_id": api.Release("blue")})
	api.Expect(200, "DELETE", path, token, nil)
	for _, gone := range []string{path, path + "/items"} {
		api.ExpectError(notFound, "", "GET", gone, "", nil)
	}
	api.ExpectError(notFound, "", "DELETE", path, token, nil)
}

func TestUserListsAreOrderedByLastChange(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	token := api.Login("avery")
	lists := "/v1/users/" + api.User("avery") + "/lists"
	for _, key := range []string{"radiohead", "empty", "radiohead"} {
		api.Expect(200, "POST", "/v1/lists/"+api.List(key)+"/items", token, object{"release_id": api.Release([]string{"blue", "dummy"}[len(api.Items("/v1/lists/"+api.List(key)+"/items", "items", ""))%2])})
		equal(t, "first list", api.Items(lists, "lists", "")[0].Text("id"), api.List(key))
	}
	equal(t, "no lists", api.Expect(200, "GET", "/v1/users/"+api.User("casey")+"/lists", "", nil).Get("lists"), []any{})
}

func TestInsertAtEveryPosition(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	token := api.Login("drew")
	start := []string{"blue", "dummy", "burial"}
	for position := 1; position <= 4; position++ {
		list := api.NewList(token, start...)
		added := api.Expect(200, "POST", "/v1/lists/"+list+"/items", token, object{"release_id": api.Release("igor"), "position": position})
		equal(t, "position", added.Get("item.position"), position)
		equal(t, "release", added.Text("item.release.title"), "IGOR")
		_, keys := api.ListContents(list)
		equal(t, "items", keys, slices.Insert(slices.Clone(start), position-1, "igor"))
	}
	list := "/v1/lists/" + api.NewList(token, start...)
	for _, test := range []struct {
		code  int
		field string
		body  object
	}{
		{invalidArgument, "position", object{"release_id": api.Release("igor"), "position": 0}},
		{invalidArgument, "position", object{"release_id": api.Release("igor"), "position": -1}},
		{invalidArgument, "position", object{"release_id": api.Release("igor"), "position": 5}},
		{invalidArgument, "position", object{"release_id": api.Release("igor"), "position": 2147483647}},
		{invalidArgument, "", object{"release_id": api.Release("igor"), "position": "first"}},
		{invalidArgument, "release_id", object{}},
		{invalidArgument, "release_id", object{"release_id": "x"}},
		{notFound, "", object{"release_id": absentID}},
		{notFound, "", object{"release_id": absentID, "position": 1}},
		{alreadyExists, "", object{"release_id": api.Release("blue")}},
		{alreadyExists, "", object{"release_id": api.Release("burial"), "position": 1}},
	} {
		api.ExpectError(test.code, test.field, "POST", list+"/items", token, test.body)
	}
	_, keys := api.ListContents(strings.TrimPrefix(list, "/v1/lists/"))
	equal(t, "items after errors", keys, start)
}

func TestMoveAndRemoveEveryItem(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	token := api.Login("drew")
	list := api.NewList(token, "blue", "dummy", "burial", "igor")
	path := "/v1/lists/" + list + "/items/"
	ids, model := api.ListContents(list)
	for from := range 4 {
		for to := range 4 {
			id, key := ids[from], model[from]
			moved := api.Expect(200, "PATCH", path+id, token, object{"position": to + 1})
			equal(t, "position", moved.Get("item.position"), to+1)
			model = slices.Insert(slices.Delete(model, from, from+1), to, key)
			var keys []string
			ids, keys = api.ListContents(list)
			equal(t, fmt.Sprintf("items after moving %d to %d", from+1, to+1), keys, model)
		}
	}
	for _, position := range []int{0, -1, 5, 2147483647} {
		api.ExpectError(invalidArgument, "position", "PATCH", path+ids[0], token, object{"position": position})
	}
	api.ExpectError(invalidArgument, "position", "PATCH", path+ids[0], token, object{})
	api.ExpectError(notFound, "", "PATCH", path+absentID, token, object{"position": 1})
	other := api.NewList(token, "blue")
	otherItems, _ := api.ListContents(other)
	api.ExpectError(notFound, "", "PATCH", path+otherItems[0], token, object{"position": 1})
	api.ExpectError(notFound, "", "DELETE", path+otherItems[0], token, nil)

	for _, index := range []int{1, 2, 0, 0} {
		api.Expect(200, "DELETE", path+ids[index], token, nil)
		api.ExpectError(notFound, "", "DELETE", path+ids[index], token, nil)
		model = slices.Delete(model, index, index+1)
		var keys []string
		ids, keys = api.ListContents(list)
		equal(t, "items after removing", keys, model)
	}
}

func TestOnlyTheOwnerChangesAList(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	list := api.List("radiohead")
	path := "/v1/lists/" + list
	before := api.Expect(200, "GET", path, "", nil)
	itemIDs, keys := api.ListContents(list)
	for _, username := range []string{"blake", "admin"} {
		token := api.Login(username)
		for _, test := range []struct {
			method, path string
			body         any
		}{
			{"PATCH", path, object{"name": "Mine now"}},
			{"DELETE", path, nil},
			{"POST", path + "/items", object{"release_id": api.Release("blue")}},
			{"PATCH", path + "/items/" + itemIDs[0], object{"position": 2}},
			{"DELETE", path + "/items/" + itemIDs[0], nil},
		} {
			api.ExpectError(permissionDenied, "", test.method, test.path, token, test.body)
		}
	}
	equal(t, "list", api.Expect(200, "GET", path, "", nil).Raw, before.Raw)
	_, after := api.ListContents(list)
	equal(t, "items", after, keys)
}

func TestConcurrentChangesKeepPositionsWhole(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	token := api.Login("drew")
	list := api.NewList(token, "blue", "dummy", "burial", "igor")
	path := "/v1/lists/" + list + "/items"
	starting, _ := api.ListContents(list)
	var wait sync.WaitGroup
	try := func(method, path string, body any) {
		wait.Go(func() {
			if resp := api.Call(method, path, token, body); resp.Status != 200 {
				t.Errorf("%s = %d: %s", method, resp.Status, resp.Raw)
			}
		})
	}
	added := 0
	for key, id := range api.Data.Releases {
		if slices.Contains([]string{"blue", "dummy", "burial", "igor"}, key) {
			continue
		}
		body := object{"release_id": id.String()}
		if added%2 == 0 {
			body["position"] = 1 + rand.IntN(3)
		}
		added++
		try("POST", path, body)
	}
	for i := range 12 {
		try("PATCH", path+"/"+starting[i%3], object{"position": 1 + rand.IntN(3)})
	}
	try("DELETE", path+"/"+starting[3], nil)
	wait.Wait()
	ids, _ := api.ListContents(list)
	equal(t, "items", len(ids), added+3)

	statuses := make([]int, 5)
	for i := range statuses {
		wait.Go(func() {
			statuses[i] = api.Call("POST", path, token, object{"release_id": api.Release("igor")}).Status
		})
	}
	wait.Wait()
	slices.Sort(statuses)
	equal(t, "statuses of duplicate adds", statuses, []int{200, 409, 409, 409, 409})
	api.ListContents(list)
}

func TestMyListsShowWhichHoldARelease(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	user, token := api.CreateUser("lister")
	equal(t, "lists of a new user", api.Expect(200, "GET", "/v1/me/lists", token, nil).Get("lists"), []any{})
	first := api.NewList(token, "blue", "dummy")
	api.NewList(token, "blue")
	third := api.NewList(token, "kid-a", "dummy")
	api.NewList(api.Login("drew"), "dummy")
	api.Expect(200, "PATCH", "/v1/lists/"+first, token, object{"name": "Changed last"})

	itemOf := func(list string) string {
		ids, keys := api.ListContents(list)
		return ids[slices.Index(keys, "dummy")]
	}
	path := "/v1/me/lists?release_id=" + api.Release("dummy")
	mine := api.Items(path, "lists", token)
	equal(t, "order", texts(mine, "list.id"), texts(api.Items("/v1/users/"+user+"/lists", "lists", ""), "id"))
	equal(t, "items with the release", texts(mine, "item_id"), []string{itemOf(first), itemOf(third), ""})
	equal(t, "list", mine[0].Get("list"), api.Expect(200, "GET", "/v1/lists/"+first, "", nil).Get("list"))
	for size := range 3 {
		equal(t, "items in pages", texts(api.Walk(path, "lists", token, size+1), "item_id"), texts(mine, "item_id"))
	}
	equal(t, "items without a release", texts(api.Items("/v1/me/lists", "lists", token), "item_id"), []string{"", "", ""})
	equal(t, "items of a release in no list", texts(api.Items("/v1/me/lists?release_id="+api.Release("loveless"), "lists", token), "item_id"), []string{"", "", ""})
	api.ExpectError(invalidArgument, "release_id", "GET", "/v1/me/lists?release_id=x", token, nil)
	api.ExpectError(notFound, "", "GET", "/v1/me/lists?release_id="+absentID, token, nil)
	api.ExpectError(invalidArgument, "page_size", "GET", "/v1/me/lists?page_size=-1", token, nil)
	api.ExpectError(invalidArgument, "page_token", "GET", "/v1/me/lists?page_token=!", token, nil)
	api.ExpectError(unauthenticated, "", "GET", "/v1/me/lists", "", nil)
}
