package apitest

import (
	"strings"
	"testing"
)

func TestListsCutTheTextOfLongReviews(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	admin := api.Login("admin")
	user, token := api.CreateUser("wordy")
	long, short, other := api.Release("blue"), api.Release("dummy"), api.Release("vespertine")
	start := strings.Repeat("🎧é", 500)
	put := func(release, text string) Response {
		t.Helper()
		saved := api.Expect(200, "PUT", "/v1/releases/"+release+"/review", token, object{"score": 50, "text_markdown": text})
		equal(t, "saved text", saved.Text("review.text_markdown"), text)
		equal(t, "saved text is cut", saved.Get("review.text_cut"), false)
		return saved
	}
	id := put(long, start+"!").Text("review.id")
	shortID := put(short, start).Text("review.id")

	own := api.Expect(200, "GET", "/v1/reviews/"+id, "", nil)
	equal(t, "text on its own page", own.Text("review.text_markdown"), start+"!")
	equal(t, "text on its own page is cut", own.Get("review.text_cut"), false)

	for path, list := range map[string]string{
		"/v1/reviews?page_size=100":                 "reviews",
		"/v1/releases/" + long + "/reviews":         "reviews",
		"/v1/releases/" + short + "/reviews":        "reviews",
		"/v1/users/" + user + "/reviews":            "reviews",
		"/v1/admin/reviews?q=wordy":                 "reviews",
		"/v1/users/" + user + "/statistics#highest": "highest_reviews",
		"/v1/users/" + user + "/statistics#lowest":  "lowest_reviews",
		statesOf(long, other):                       "states",
		statesOf(short, other):                      "states",
	} {
		address, _, _ := strings.Cut(path, "#")
		bearer := token
		if strings.HasPrefix(path, "/v1/admin") {
			bearer = admin
		}
		found := 0
		for _, item := range items(api.Expect(200, "GET", address, bearer, nil), list) {
			review := item
			if list == "states" {
				state, _ := item.Get("review").(object)
				review = Response{Body: state}
			}
			if got := review.Get("id"); got != id && got != shortID {
				continue
			}
			found++
			equal(t, "text in "+path, review.Get("text_markdown"), start)
			equal(t, "cut in "+path, review.Get("text_cut"), review.Get("id") == id)
		}
		if found == 0 {
			t.Errorf("%s has none of the reviews", path)
		}
	}
}

func TestTheStateOfOneReleaseHasTheFullReviewForTheEditForm(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	_, token := api.CreateUser("wordy")
	release, text := api.Release("blue"), strings.Repeat("🎧", 50_000)
	api.Expect(200, "PUT", "/v1/releases/"+release+"/review", token, object{"score": 50, "text_markdown": text})
	for _, path := range []string{statesOf(release), statesOf(release, strings.ToUpper(release))} {
		state := api.Items(path, "states", token)[0]
		equal(t, "the full text is sent", state.Text("review.text_markdown") == text, true)
		equal(t, "cut", state.Get("review.text_cut"), false)
	}
}
