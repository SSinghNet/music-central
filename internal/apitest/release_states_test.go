package apitest

import (
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func statesOf(ids ...string) string {
	return "/v1/me/release-states?" + url.Values{"release_ids": ids}.Encode()
}

func TestMyReleaseStates(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	_, mine := api.CreateUser("listener")
	other := api.Login("avery")
	reviewed, listened, both, neither := api.Release("ok-computer"), api.Release("blue"), api.Release("vespertine"), api.Release("kid-a")
	for _, id := range []string{reviewed, both} {
		api.Expect(200, "PUT", "/v1/releases/"+id+"/review", mine, object{"score": 71, "text_markdown": "Mine"})
	}
	for _, id := range []string{listened, both} {
		api.Expect(200, "PUT", "/v1/releases/"+id+"/listened", mine, nil)
	}
	api.Expect(200, "PUT", "/v1/releases/"+neither+"/listened", other, nil)
	api.Expect(200, "PUT", "/v1/releases/"+neither+"/review", other, object{"score": 1})

	states := api.Items(statesOf(neither, both, absentID, strings.ToUpper(both), reviewed, listened, neither), "states", mine)
	equal(t, "releases", texts(states, "release_id"), []string{neither, both, reviewed, listened})
	for i, want := range []struct{ listened, reviewed, marked bool }{{}, {true, true, true}, {true, true, false}, {true, false, true}} {
		equal(t, fmt.Sprint(i, " is listened to"), states[i].Get("listened_at") != nil, want.listened)
		equal(t, fmt.Sprint(i, " is reviewed"), states[i].Get("review") != nil, want.reviewed)
		equal(t, fmt.Sprint(i, " is marked"), states[i].Get("marked"), want.marked)
	}
	review := states[1]
	for path, want := range map[string]any{
		"review.score": 71, "review.text_markdown": "Mine", "review.user.username": "listener", "review.release.id": both, "review.release.title": "Vespertine",
	} {
		equal(t, path, review.Get(path), want)
	}
	api.Time(review.Text("listened_at"))
	api.Time(review.Text("review.created_at"))

	theirs := api.Items(statesOf(neither, listened), "states", other)
	equal(t, "score seen by its owner", theirs[0].Get("review.score"), 1)
	equal(t, "mark seen by someone else", theirs[1].Get("listened_at"), nil)
	equal(t, "someone else's mark", theirs[1].Get("marked"), false)
	api.Expect(200, "DELETE", "/v1/releases/"+both+"/listened", mine, nil)
	unmarked := api.Items(statesOf(both), "states", mine)[0]
	equal(t, "marked after removing the mark", unmarked.Get("marked"), false)
	equal(t, "listened to because of the review", unmarked.Get("listened_at"), unmarked.Get("review.created_at"))
	equal(t, "states of unknown releases", len(api.Items(statesOf(absentID), "states", mine)), 0)
}

func TestReleaseStatesTakeOneToOneHundredIDs(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	token := api.Login("avery")
	ids := []string{api.Release("blue")}
	for len(ids) < 100 {
		ids = append(ids, uuid.NewString())
	}
	equal(t, "states", len(api.Items(statesOf(ids...), "states", token)), 1)
	for _, path := range []string{"/v1/me/release-states", statesOf(append(ids, absentID)...), statesOf(ids[0], "x"), statesOf(""), statesOf(strings.Join(ids[:2], ","))} {
		api.ExpectError(invalidArgument, "release_ids", "GET", path, token, nil)
	}
	api.ExpectError(unauthenticated, "", "GET", statesOf(ids[0]), "", nil)
}

func TestUserIsFoundByUsername(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	for _, name := range []string{"avery", "AVERY", "Avery", "robin", "%20avery%20"} {
		found := api.Expect(200, "GET", "/v1/usernames/"+name, "", nil)
		id := api.User(strings.ToLower(strings.Trim(name, "%20")))
		equal(t, name, found.Raw, api.Expect(200, "GET", "/v1/users/"+id, "", nil).Raw)
	}
	for _, name := range []string{"nobody", "aver", "avery_", "av%25", "a", "%00avery", "%F0%9F%8E%A7", strings.Repeat("a", 5000)} {
		api.ExpectError(notFound, "", "GET", "/v1/usernames/"+name, "", nil)
	}
}
