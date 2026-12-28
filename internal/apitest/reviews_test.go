package apitest

import (
	"strings"
	"sync"
	"testing"
)

func TestPutReview(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	token := api.Login("drew")
	path := "/v1/releases/" + api.Release("blue") + "/review"

	first := api.Expect(200, "PUT", path, token, object{"score": 40, "text_markdown": "# Héllo 🎧\n\n- *one*\n"})
	for field, want := range map[string]any{
		"review.score": 40, "review.text_markdown": "# Héllo 🎧\n\n- *one*", "review.user.username": "drew", "review.user.display_name": "Drew",
		"review.release.id": api.Release("blue"), "review.release.title": "Blue", "review.release.average_score": 40,
	} {
		equal(t, field, first.Get(field), want)
	}
	second := api.Expect(200, "PUT", path, token, object{"score": 0, "release_id": api.Release("dummy")})
	equal(t, "id", second.Text("review.id"), first.Text("review.id"))
	equal(t, "release", second.Text("review.release.id"), api.Release("blue"))
	equal(t, "score", second.Get("review.score"), 0)
	equal(t, "text", second.Get("review.text_markdown"), "")
	equal(t, "created_at", second.Text("review.created_at"), first.Text("review.created_at"))
	if !api.Time(second.Text("review.updated_at")).After(api.Time(first.Text("review.updated_at"))) {
		t.Error("updated_at did not move")
	}
	equal(t, "reviews", len(api.Items("/v1/releases/"+api.Release("blue")+"/reviews", "reviews", "")), 1)

	for _, test := range []struct {
		field string
		body  any
	}{
		{"score", object{}},
		{"score", object{"text_markdown": "No score"}},
		{"score", object{"score": nil}},
		{"score", object{"score": -1}},
		{"score", object{"score": 101}},
		{"score", object{"score": 2147483647}},
		{"", object{"score": 2147483648}},
		{"", object{"score": 50.5}},
		{"", object{"score": "high"}},
		{"text_markdown", object{"score": 1, "text_markdown": strings.Repeat("a", 50_001)}},
		{"text_markdown", object{"score": 1, "text_markdown": "a\x00"}},
		{"", object{"score": 1, "text_markdown": 5}},
	} {
		api.ExpectError(invalidArgument, test.field, "PUT", path, token, test.body)
	}
	equal(t, "score after errors", api.Items("/v1/releases/"+api.Release("blue")+"/reviews", "reviews", "")[0].Get("score"), 0)
	longest := strings.Repeat("é", 50_000)
	equal(t, "longest text is kept", api.Expect(200, "PUT", path, token, object{"score": 100, "text_markdown": longest}).Text("review.text_markdown") == longest, true)
}

func TestAverageScore(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	path := "/v1/releases/" + api.Release("blue")
	check := func(count int, average any) {
		t.Helper()
		stats := api.Expect(200, "GET", path, "", nil)
		equal(t, "review count", stats.Get("release.stats.review_count"), count)
		equal(t, "average", stats.Get("release.stats.average_score"), average)
	}
	avery, blake := api.Login("avery"), api.Login("blake")
	check(0, nil)
	api.Expect(200, "PUT", path+"/review", avery, object{"score": 0})
	check(1, 0)
	api.Expect(200, "PUT", path+"/review", blake, object{"score": 75})
	check(2, 37.5)
	api.Expect(200, "PUT", path+"/review", avery, object{"score": 100})
	check(2, 87.5)
	api.Expect(200, "DELETE", path+"/review", blake, nil)
	check(1, 100)
	api.ExpectError(notFound, "", "DELETE", path+"/review", blake, nil)
	api.Expect(200, "DELETE", path+"/review", avery, nil)
	check(0, nil)
}

func TestListReviews(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	reviews := api.Items("/v1/releases/"+api.Release("ok-computer")+"/reviews", "reviews", "")
	equal(t, "newest first", texts(reviews, "user.username"), []string{"casey", "blake", "avery"})
	equal(t, "release", reviews[0].Text("release.title"), "OK Computer")
	none := api.Expect(200, "GET", "/v1/users/"+api.User("drew")+"/reviews", "", nil)
	equal(t, "no reviews", none.Get("reviews"), []any{})

	api.Expect(200, "PUT", "/v1/releases/"+api.Release("blue")+"/review", api.Login("casey"), object{"score": 1})
	mine := api.Items("/v1/users/"+api.User("casey")+"/reviews", "reviews", "")
	equal(t, "newest first", api.Keys(texts(mine, "release.id")), []string{"blue", "ok-computer", "to-pimp-a-butterfly", "not-like-us"})
}

func TestGetReview(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	token := api.Login("casey")
	release := "/v1/releases/" + api.Release("blue")
	written := api.Expect(200, "PUT", release+"/review", token, object{"score": 72, "text_markdown": "# Héllo 🎧\n\n- *one*"})
	path := "/v1/reviews/" + written.Text("review.id")
	review := api.Expect(200, "GET", path, "", nil)
	for field, want := range map[string]any{
		"review.score": 72, "review.text_markdown": "# Héllo 🎧\n\n- *one*", "review.user.username": "casey",
		"review.release.id": api.Release("blue"), "review.release.title": "Blue",
	} {
		equal(t, field, review.Get(field), want)
	}
	listed := func() any { return api.Items(release+"/reviews", "reviews", "")[0].Body }
	equal(t, "review", review.Get("review"), listed())

	api.Expect(200, "PATCH", "/v1/admin/users/"+api.User("casey"), api.Login("admin"), object{"disabled": true})
	equal(t, "review by a disabled user", api.Expect(200, "GET", path, "", nil).Get("review"), listed())
	api.Expect(200, "PATCH", "/v1/admin/users/"+api.User("casey"), api.Login("admin"), object{"disabled": false})

	api.Expect(200, "DELETE", release+"/review", api.Login("casey"), nil)
	missing := api.ExpectError(notFound, "", "GET", path, "", nil)
	equal(t, "message for a deleted review", missing.Text("message"), "review not found")
	api.ExpectError(notFound, "", "GET", "/v1/reviews/"+absentID, "", nil)
	api.ExpectError(invalidArgument, "id", "GET", "/v1/reviews/not-an-id", "", nil)
}

func TestConcurrentReviewsKeepOne(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	token := api.Login("drew")
	path := "/v1/releases/" + api.Release("blue") + "/review"
	var wait sync.WaitGroup
	for score := range 10 {
		wait.Go(func() {
			if status := api.Call("PUT", path, token, object{"score": score}).Status; status != 200 {
				t.Errorf("status = %d", status)
			}
		})
	}
	wait.Wait()
	equal(t, "reviews", len(api.Items(path+"s", "reviews", "")), 1)
}
