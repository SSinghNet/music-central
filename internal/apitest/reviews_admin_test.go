package apitest

import (
	"net/url"
	"strings"
	"testing"
)

func TestAdminListsEveryReview(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	admin := api.Login("admin")
	total := 0
	for _, user := range api.Items("/v1/admin/users", "users", admin) {
		total += len(api.Walk("/v1/users/"+user.Text("profile.id")+"/reviews", "reviews", "", 100))
	}
	_, token := api.CreateUser("newest")
	written := api.Expect(200, "PUT", "/v1/releases/"+api.Release("blue")+"/review", token, object{"score": 72, "text_markdown": "Björk was here"})

	reviews := api.Walk("/v1/admin/reviews", "reviews", admin, 100)
	equal(t, "reviews", len(reviews), total+1)
	equal(t, "newest review", reviews[0].Body, written.Get("review"))
	for i := range reviews[1:] {
		if api.Time(reviews[i].Text("created_at")).Before(api.Time(reviews[i+1].Text("created_at"))) {
			t.Errorf("review %d is older than the next", i)
		}
	}

	api.Expect(200, "DELETE", "/v1/admin/reviews/"+written.Text("review.id"), admin, nil)
	equal(t, "reviews after a removal", api.Expect(200, "GET", "/v1/admin/reviews?page_size=1", admin, nil).Get("total_size"), total)
	api.ExpectError(permissionDenied, "", "GET", "/v1/admin/reviews", token, nil)
	api.ExpectError(unauthenticated, "", "GET", "/v1/admin/reviews", "", nil)
}

func TestAdminSearchesReviews(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	admin := api.Login("admin")
	id, token := api.CreateUser("sigur.fan")
	api.Expect(200, "PATCH", "/v1/admin/users/"+id, admin, object{"display_name": "Þóra 100%"})
	for _, key := range []string{"homogenic", "not-like-us"} {
		api.Expect(200, "PUT", "/v1/releases/"+api.Release(key)+"/review", token, object{"score": 80, "text_markdown": "unsearchable"})
	}
	api.Expect(200, "PATCH", "/v1/admin/users/"+id, admin, object{"disabled": true})
	for query, want := range map[string][]string{
		"sigur.fan":              {"homogenic", "not-like-us"},
		"SIGUR":                  {"homogenic", "not-like-us"},
		"þora":                   {"homogenic", "not-like-us"},
		"thora":                  {"homogenic", "not-like-us"},
		"100%":                   {"homogenic", "not-like-us"},
		"homogenic sigur":        {"homogenic"},
		"  sigur   BJORK  ":      {"homogenic"},
		"björk þóra homogenic":   {"homogenic"},
		"kendrick sigur":         {"not-like-us"},
		"sigur radiohead":        {},
		"unsearchable":           {},
		"s_gur":                  {},
		"'; DROP TABLE users;--": {},
	} {
		found := api.Expect(200, "GET", "/v1/admin/reviews?q="+url.QueryEscape(query), admin, nil)
		equal(t, "reviews for "+query, sorted(api.Keys(texts(items(found, "reviews"), "release.id"))), want)
		equal(t, "total for "+query, found.Get("total_size"), len(want))
		if found.Get("reviews") == nil {
			t.Errorf("reviews for %q = %s", query, found.Raw)
		}
	}
	track := api.Items("/v1/admin/reviews?q="+url.QueryEscape("not like us sigur"), "reviews", admin)
	equal(t, "type of a reviewed track", track[0].Text("release.type"), "RELEASE_TYPE_TRACK")
	equal(t, "disabled reviewer", track[0].Text("user.display_name"), "Þóra 100%")
	api.ExpectError(invalidArgument, "q", "GET", "/v1/admin/reviews?q="+strings.Repeat("x", 201), admin, nil)
}
