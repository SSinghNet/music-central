package apitest

import (
	"maps"
	"slices"
	"testing"
)

func TestVisitorsListEveryReviewNewestFirst(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	admin := api.Login("admin")
	var existing []string
	for _, user := range api.Items("/v1/admin/users", "users", admin) {
		existing = append(existing, texts(api.Walk("/v1/users/"+user.Text("profile.id")+"/reviews", "reviews", "", 100), "id")...)
	}
	id, token := api.CreateUser("newest")
	scored := api.Expect(200, "PUT", "/v1/releases/"+api.Release("blue")+"/review", token, object{"score": 72}).Text("review.id")
	written := api.Expect(200, "PUT", "/v1/releases/"+api.Release("dummy")+"/review", token, object{"score": 81, "text_markdown": "# Héllo 🎧"}).Text("review.id")
	api.Expect(200, "PUT", "/v1/releases/"+api.Release("blue")+"/review", token, object{"score": 73})

	reviews := api.Walk("/v1/reviews", "reviews", "", 100)
	equal(t, "newest reviews", texts(reviews, "id")[:2], []string{written, scored})
	equal(t, "every review", sorted(texts(reviews, "id")), sorted(append(slices.Clone(existing), scored, written)))
	equal(t, "score without text", reviews[1].Get("text_markdown"), "")
	equal(t, "edited score", reviews[1].Get("score"), 73)
	for i := range reviews[1:] {
		if api.Time(reviews[i].Text("created_at")).Before(api.Time(reviews[i+1].Text("created_at"))) {
			t.Errorf("review %d is older than the next", i)
		}
	}
	for _, review := range reviews {
		equal(t, "review as on its own page", review.Body, api.Expect(200, "GET", "/v1/reviews/"+review.Text("id"), "", nil).Get("review"))
	}

	public := func() any { return api.Expect(200, "GET", "/v1/reviews?page_size=1", "", nil).Get("reviews") }
	before := public()
	api.Expect(200, "PATCH", "/v1/admin/users/"+id, admin, object{"disabled": true})
	equal(t, "review by a disabled user", public(), before)

	api.Expect(200, "DELETE", "/v1/admin/reviews/"+written, admin, nil)
	equal(t, "newest review after a removal", texts(api.Items("/v1/reviews?page_size=1", "reviews", ""), "id"), []string{scored})
}

func TestRecentReviewsHoldOnlyPublicFields(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	review := api.Items("/v1/reviews?page_size=1", "reviews", "")[0].Body
	equal(t, "fields of a review", slices.Sorted(maps.Keys(review)), []string{"created_at", "id", "release", "score", "text_cut", "text_markdown", "updated_at", "user"})
	equal(t, "fields of its user", slices.Sorted(maps.Keys(review["user"].(object))), []string{"display_name", "id", "picture_url", "username"})
}

func TestRecentReviewsCanBeEmpty(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	admin := api.Login("admin")
	for _, review := range api.Walk("/v1/reviews", "reviews", "", 100) {
		api.Expect(200, "DELETE", "/v1/admin/reviews/"+review.Text("id"), admin, nil)
	}
	empty := api.Expect(200, "GET", "/v1/reviews", "", nil)
	if empty.Get("reviews") == nil || empty.Len("reviews") != 0 {
		t.Errorf("no reviews = %s", empty.Raw)
	}
	equal(t, "total", empty.Get("total_size"), 0)
	equal(t, "next page", empty.Text("next_page_token"), "")
}
