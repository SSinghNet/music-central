package apitest

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/SSinghNet/music-central/internal/database/db"
)

func adminSameJSON(t testing.TB, a, b string) bool {
	t.Helper()
	var first, second any
	if err := json.Unmarshal([]byte(a), &first); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(b), &second); err != nil {
		t.Fatal(err)
	}
	return reflect.DeepEqual(first, second)
}

func TestAdminUpdatesOnlySentFields(t *testing.T) {
	a := startAdmin(t, nil)
	id := a.Release("loveless")
	path := "releases/" + id
	before := a.release(id)
	if got := a.do(200, "PATCH", path, map[string]any{}); !adminSameJSON(t, got.Raw, before.Raw) {
		t.Errorf("an empty change gave %s", got.Raw)
	}
	artist := a.release(a.Release("blue")).Text("release.artist_credits.0.artist_id")
	got := a.do(200, "PATCH", path, map[string]any{
		"title": " Edited ", "type": "RELEASE_TYPE_EP", "secondary_types": map[string]any{"values": []string{"Live"}},
		"artist_credits": map[string]any{"values": []any{map[string]any{"artist_id": artist, "name": "One", "join_phrase": " & "}, map[string]any{"artist_id": artist, "name": "Two"}}},
		"release_date":   map[string]any{"year": 1991, "month": 11}, "edition_note": "note", "disambiguation": "other",
		"links":       map[string]any{"values": []any{map[string]any{"type": "official", "url": "https://example.com"}}},
		"description": map[string]any{"text": "Text", "source_url": "https://example.com/s", "license": "CC0"},
	})
	if got.Text("release.title") != "Edited" || got.Text("release.type") != "RELEASE_TYPE_EP" || got.Text("release.secondary_types.0") != "Live" ||
		got.Text("release.artist_credits.0.join_phrase") != " & " || got.Text("release.artist_credits.1.name") != "Two" || got.Get("release.release_date.month") != 11.0 ||
		got.Text("release.edition_note") != "note" || got.Len("release.links") != 1 || got.Text("release.description.license") != "CC0" ||
		!reflect.DeepEqual(got.Get("release.first_release_date"), before.Get("release.first_release_date")) || got.Len("release.media") != before.Len("release.media") {
		t.Errorf("updated = %s", got.Raw)
	}
	got = a.do(200, "PATCH", path, map[string]any{
		"release_date": map[string]any{}, "description": map[string]any{}, "links": map[string]any{}, "secondary_types": map[string]any{}, "disambiguation": "",
	})
	if got.Get("release.release_date") != nil || got.Get("release.first_release_date") == nil || got.Get("release.description") != nil ||
		got.Len("release.links") != 0 || got.Len("release.secondary_types") != 0 || got.Text("release.disambiguation") != "" || got.Text("release.title") != "Edited" {
		t.Errorf("cleared = %s", got.Raw)
	}
}

func TestAdminRejectsBadUpdates(t *testing.T) {
	a := startAdmin(t, nil)
	album, track := a.Release("loveless"), a.Release("archangel")
	before := a.release(album).Raw
	credit := func(id, name string) map[string]any {
		return map[string]any{"title": "Changed", "artist_credits": map[string]any{"values": []any{map[string]any{"artist_id": id, "name": name}}}}
	}
	link := func(kind, url string) map[string]any {
		return map[string]any{"links": map[string]any{"values": []any{map[string]any{"type": kind, "url": url}}}}
	}
	for _, body := range []map[string]any{
		{"title": " "}, {"title": strings.Repeat("a", 501)}, {"title": "a\x00b"}, {"type": "RELEASE_TYPE_UNSPECIFIED"}, {"type": 99}, {"type": "RELEASE_TYPE_TRACK"},
		{"release_date": map[string]any{"year": 2023, "month": 2, "day": 30}}, {"first_release_date": map[string]any{"month": 2}},
		{"artist_credits": map[string]any{}}, credit("nope", "x"), credit(adminMissing, ""), link("", "https://example.com"), link("x", "javascript:alert(1)"), link("x", ""),
		{"secondary_types": map[string]any{"values": []string{""}}}, {"description": map[string]any{"text": "x", "source_url": "nope"}},
	} {
		a.do(400, "PATCH", "releases/"+album, body)
	}
	a.do(404, "PATCH", "releases/"+album, credit(adminMissing, "Nobody"))
	a.do(404, "PATCH", "releases/"+adminMissing, map[string]any{"title": "x"})
	if after := a.release(album).Raw; !adminSameJSON(t, before, after) {
		t.Errorf("release changed to %s", after)
	}
	a.do(400, "PATCH", "releases/"+track, map[string]any{"type": "RELEASE_TYPE_SINGLE"})
	a.do(200, "PATCH", "releases/"+track, map[string]any{"type": "RELEASE_TYPE_TRACK", "title": "Kept"})
}

func TestAdminRematchMovesEverything(t *testing.T) {
	a := startAdmin(t, nil)
	wrong, wrongID := a.Release("rival-dealer"), a.Data.Releases["rival-dealer"]
	pending := a.addPending(db.InsertPendingItemParams{Kind: "review_without_score", Status: "escalated", Topic: "legacy-albums", ReleaseID: &wrongID})
	a.do(200, "POST", "releases/"+wrong+"/tags", map[string]any{"name": "new genre"})
	a.do(200, "POST", "releases/"+wrong+"/tags", map[string]any{"name": "by hand"})
	reviews := a.Expect(200, "GET", "/v1/releases/"+wrong+"/reviews", "", nil)
	_, listener := a.CreateUser("listener")
	a.Expect(200, "PUT", "/v1/releases/"+wrong+"/listened", listener, nil)
	_, saver := a.CreateUser("saver")
	a.Expect(200, "PUT", "/v1/releases/"+wrong+"/to-listen", saver, nil)

	got := a.do(200, "POST", "releases/"+wrong+"/rematch", adminGroup(adminNewGroup))
	right := got.Text("release.id")
	if tags := adminTags(got); len(tags) != 2 || tags["new genre"] != "TAG_SOURCE_MANUAL" || tags["by hand"] != "TAG_SOURCE_MANUAL" {
		t.Errorf("tags = %v", tags)
	}
	moved := a.Expect(200, "GET", "/v1/releases/"+right+"/reviews", "", nil)
	if moved.Len("reviews") != 1 || moved.Text("reviews.0.id") != reviews.Text("reviews.0.id") || moved.Text("reviews.0.updated_at") != reviews.Text("reviews.0.updated_at") {
		t.Errorf("reviews = %s", moved.Raw)
	}
	items := a.Expect(200, "GET", "/v1/lists/"+a.Data.Lists["night"].String()+"/items", "", nil)
	if items.Text("items.1.release.id") != right || items.Len("items") != 4 {
		t.Errorf("list = %s", items.Raw)
	}
	if mentions := a.Expect(200, "GET", "/v1/new-music?sources=Bandcamp", "", nil); mentions.Text("items.0.release.id") != right {
		t.Errorf("mentions = %s", mentions.Raw)
	}
	if got.Len("release.new_music") != 1 || got.Text("release.new_music.0.source") != "Bandcamp" {
		t.Errorf("mentions in the answer = %s", got.Raw)
	}
	if listened := a.Expect(200, "GET", "/v1/me/listened", listener, nil); listened.Len("releases") != 1 || listened.Text("releases.0.release.id") != right {
		t.Errorf("listened = %s", listened.Raw)
	}
	saved := a.Expect(200, "GET", "/v1/me/to-listen", saver, nil)
	equal(t, "saved releases", saved.Len("releases"), 1)
	equal(t, "saved release", saved.Text("releases.0.release.id"), right)
	if item := a.do(200, "GET", "pending/"+pending, nil); item.Text("item.release_id") != right {
		t.Errorf("pending = %s", item.Raw)
	}
	a.Expect(404, "GET", "/v1/releases/"+wrong, "", nil)
	a.do(404, "POST", "releases/"+wrong+"/rematch", adminGroup(adminNewGroup))
}

func TestAdminRematchKeepsListenedOnce(t *testing.T) {
	a := startAdmin(t, nil)
	wrong := a.Release("dummy")
	right := a.do(200, "POST", "releases", adminGroup(adminNewGroup)).Text("release.id")
	mark := func(token, release string) string {
		a.Expect(200, "PUT", "/v1/releases/"+release+"/listened", token, nil)
		return fmt.Sprint(a.listenedAt(token, release))
	}
	review := func(token, release string) string {
		return a.Expect(200, "PUT", "/v1/releases/"+release+"/review", token, object{"score": 50}).Text("review.created_at")
	}
	type listened struct {
		at       string
		reviewed bool
	}
	want := map[string]listened{}
	_, reviewer := a.CreateUser("reviewer")
	want[reviewer] = listened{review(reviewer, wrong), true}
	_, markedWrong := a.CreateUser("marked-wrong")
	review(markedWrong, right)
	want[markedWrong] = listened{mark(markedWrong, wrong), true}
	_, markedRight := a.CreateUser("marked-right")
	review(markedRight, wrong)
	want[markedRight] = listened{mark(markedRight, right), true}
	_, markedBoth := a.CreateUser("marked-both")
	mark(markedBoth, wrong)
	want[markedBoth] = listened{mark(markedBoth, right), false}
	_, markedWrongLast := a.CreateUser("marked-wrong-last")
	mark(markedWrongLast, right)
	want[markedWrongLast] = listened{mark(markedWrongLast, wrong), false}

	a.do(200, "POST", "releases/"+wrong+"/rematch", adminGroup(adminNewGroup))
	for token, want := range want {
		got := a.Expect(200, "GET", "/v1/me/listened", token, nil)
		equal(t, "rows", got.Len("releases"), 1)
		equal(t, "total", got.Get("total_size"), 1)
		equal(t, "release", got.Text("releases.0.release.id"), right)
		equal(t, "time", got.Text("releases.0.marked_at"), want.at)
		equal(t, "reviewed", got.Get("releases.0.reviewed"), want.reviewed)
	}
}

func TestAdminRematchTakesHeardReleasesOffToListen(t *testing.T) {
	a := startAdmin(t, nil)
	wrong := a.Release("dummy")
	right := a.do(200, "POST", "releases", adminGroup(adminNewGroup)).Text("release.id")
	put := func(token, release, what string) {
		t.Helper()
		var body any
		if what == "review" {
			body = object{"score": 50}
		}
		a.Expect(200, "PUT", "/v1/releases/"+release+"/"+what, token, body)
	}
	want := map[string]int{}
	user := func(name string, left int) string {
		_, token := a.CreateUser(name)
		want[token] = left
		return token
	}
	for i, what := range []string{"review", "listened"} {
		saver := user(fmt.Sprint("saved-right", i), 0)
		put(saver, right, "to-listen")
		put(saver, wrong, what)
		saver = user(fmt.Sprint("saved-wrong", i), 0)
		put(saver, wrong, "to-listen")
		put(saver, right, what)
		again := user(fmt.Sprint("hear-again", i), 1)
		put(again, wrong, what)
		put(again, right, "to-listen")
	}
	for i, what := range []string{"review", "listened"} {
		both := user(fmt.Sprint("saved-both", i), 1)
		put(both, right, "to-listen")
		put(both, wrong, what)
		put(both, wrong, "to-listen")
	}
	heardBoth := user("heard-both", 0)
	put(heardBoth, right, "listened")
	put(heardBoth, right, "to-listen")
	put(heardBoth, wrong, "listened")
	put(user("only-saved", 1), wrong, "to-listen")
	reviewedAgain := user("reviewed-again", 0)
	put(reviewedAgain, wrong, "review")
	put(reviewedAgain, right, "to-listen")
	put(reviewedAgain, wrong, "review")

	a.do(200, "POST", "releases/"+wrong+"/rematch", adminGroup(adminNewGroup))
	for token, left := range want {
		name := a.Expect(200, "GET", "/v1/me", token, nil).Text("profile.username")
		equal(t, "to listen of "+name, a.Expect(200, "GET", "/v1/me/to-listen", token, nil).Get("total_size"), left)
	}
}

func TestAdminRematchRefusesToLoseData(t *testing.T) {
	a := startAdmin(t, nil)
	collectors, disk2 := a.Release("ok-computer-collectors-edition"), a.Release("in-rainbows-disk-2")
	before := a.release(collectors).Raw
	if got := a.do(400, "POST", "releases/"+collectors+"/rematch", adminGroup(adminOKGroup)); !strings.Contains(got.Raw, "reviewed both releases: 1") {
		t.Errorf("both reviewed = %s", got.Raw)
	}
	a.Expect(200, "DELETE", "/v1/releases/"+disk2+"/review", a.Login("avery"), nil)
	if got := a.do(400, "POST", "releases/"+disk2+"/rematch", adminGroup(adminOKGroup)); !strings.Contains(got.Raw, "contain both releases: 1") || strings.Contains(got.Raw, "reviewed") {
		t.Errorf("both listed = %s", got.Raw)
	}
	if after := a.release(collectors).Raw; !adminSameJSON(t, before, after) {
		t.Errorf("release changed to %s", after)
	}
	a.do(400, "POST", "releases/"+a.Release("ok-computer")+"/rematch", adminGroup(adminOKGroup))
	a.do(400, "POST", "releases/"+collectors+"/rematch", nil)
	a.do(404, "POST", "releases/"+adminMissing+"/rematch", adminGroup(adminOKGroup))
	a.do(404, "POST", "releases/"+collectors+"/rematch", adminGroup(adminMissing))
}

func TestAdminOppositeRematchesKeepOneRelease(t *testing.T) {
	a := startAdmin(t, nil)
	pinkMoon, dummy := a.Release("pink-moon"), a.Release("dummy")
	groups := []string{a.release(dummy).Text("release.musicbrainz.release_group_id"), a.release(pinkMoon).Text("release.musicbrainz.release_group_id")}
	responses := a.race("POST", []string{"releases/" + pinkMoon + "/rematch", "releases/" + dummy + "/rematch"}, func(i int) any { return adminGroup(groups[i]) })
	if adminCountStatus(responses, 200) == 0 || adminCountStatus(responses, 500) != 0 {
		t.Errorf("responses = %v", responses)
	}
	items := a.Expect(200, "GET", "/v1/lists/"+a.Data.Lists["night"].String()+"/items", "", nil)
	a.release(items.Text("items.3.release.id"))
}

func TestAdminRematchKeepsReviewsWrittenMeanwhile(t *testing.T) {
	a := startAdmin(t, nil)
	wrong := a.Release("pink-moon")
	var tokens []string
	for _, user := range []string{"avery", "blake", "casey", "drew"} {
		tokens = append(tokens, a.Login(user))
	}
	statuses := make([]int, len(tokens))
	var group sync.WaitGroup
	for i, token := range tokens {
		group.Go(func() {
			statuses[i] = a.Call("PUT", "/v1/releases/"+wrong+"/review", token, map[string]any{"score": 50}).Status
		})
	}
	right := a.do(200, "POST", "releases/"+wrong+"/rematch", adminGroup(adminNewGroup)).Text("release.id")
	group.Wait()
	written := 0
	for _, status := range statuses {
		switch status {
		case 200:
			written++
		case 404:
		default:
			t.Errorf("review = %d", status)
		}
	}
	if got := a.Expect(200, "GET", "/v1/releases/"+right+"/reviews", "", nil); got.Len("reviews") != written {
		t.Errorf("%d reviews were written, but %d are left", written, got.Len("reviews"))
	}
}
