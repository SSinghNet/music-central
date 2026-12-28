package apitest

import (
	"strings"
	"testing"
)

func TestPrivateResponsesAreNotCached(t *testing.T) {
	t.Parallel()
	api := Start(t, unreachableMetadata(t))
	admin := api.Login("admin")
	for _, op := range operations(t) {
		want := ""
		if op.path == "/v1/me" || strings.HasPrefix(op.path, "/v1/me/") || strings.HasPrefix(op.path, "/v1/auth/") || strings.HasPrefix(op.path, "/v1/admin/") {
			want = "no-store"
		}
		for _, token := range []string{"", admin} {
			resp := api.Call(op.method, op.at(absentID), token, op.body())
			equal(t, "Cache-Control of "+op.method+" "+op.path, resp.Header.Get("Cache-Control"), want)
		}
	}
	for path, want := range map[string]string{
		"/v1/me?x=1": "no-store", "/v1/%6De": "no-store", "/v1/me/nothing": "no-store", "/v1/admin/nothing": "no-store", "/v1/me?x=%FF": "no-store", "/v1/men": "",
	} {
		equal(t, "Cache-Control of "+path, api.Call("GET", path, admin, nil).Header.Get("Cache-Control"), want)
	}
	login := api.Expect(200, "POST", "/v1/auth/login", "", object{"username": "avery", "password": Password})
	equal(t, "Cache-Control of a login", login.Header.Get("Cache-Control"), "no-store")
	tooBig := api.Call("POST", "/v1/auth/login", "", `{"username":"`+strings.Repeat("x", 1<<20)+`"}`)
	equal(t, "status of a body that is too big", tooBig.Status, 400)
	equal(t, "Cache-Control of a body that is too big", tooBig.Header.Get("Cache-Control"), "no-store")
}
