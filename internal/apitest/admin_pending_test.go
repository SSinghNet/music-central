package apitest

import (
	"strconv"
	"strings"
	"testing"
	"time"

	metadatav1 "github.com/SSinghNet/music-contracts/gen/go/music/metadata/v1"
	"github.com/google/uuid"
	"google.golang.org/grpc/codes"

	"github.com/SSinghNet/music-central/internal/database/db"
)

func (a *adminAPI) findPending(title string) string {
	a.t.Helper()
	items, _ := a.do(200, "GET", "pending", nil).Get("items").([]any)
	for _, item := range items {
		if (Response{Body: item.(map[string]any)}).Text("original.title") == title {
			return item.(map[string]any)["id"].(string)
		}
	}
	a.t.Fatalf("no pending item titled %q", title)
	return ""
}

func (a *adminAPI) pendingStatus(id string) string {
	a.t.Helper()
	return a.do(200, "GET", "pending/"+id, nil).Text("item.status")
}

func TestAdminListsPendingItems(t *testing.T) {
	a := startAdmin(t, nil)
	today, tomorrow := time.Now().UTC(), time.Now().UTC().AddDate(0, 0, 1)
	day := func(prefix string, at time.Time) string {
		return at.Format("?" + prefix + ".year=2006&" + prefix + ".month=1&" + prefix + ".day=2")
	}
	for query, want := range map[string]int{
		"":                                      4,
		"?kinds=PENDING_KIND_UNMATCHED_RELEASE": 2,
		"?kinds=PENDING_KIND_MISSING_COVER&kinds=PENDING_KIND_REVIEW_WITHOUT_SCORE": 2,
		"?statuses=PENDING_STATUS_RETRYING":                                         1,
		"?statuses=PENDING_STATUS_ESCALATED&sources=Stereogum":                      1,
		"?sources=Bandcamp&sources=Stereogum":                                       2,
		"?sources=Nobody":                                                           0,
		day("created_from", tomorrow):                                               0,
		day("created_to", tomorrow):                                                 4,
		day("created_to", today.AddDate(-1, 0, 0)):                                  0,
	} {
		got := a.do(200, "GET", "pending"+query, nil)
		if got.Len("items") != want {
			t.Errorf("%q has %d items, want %d", query, got.Len("items"), want)
		}
		equal(t, "total with "+query, got.Get("total_size"), want)
	}
	first := a.do(200, "GET", "pending?page_size=3", nil)
	second := a.do(200, "GET", "pending?page_size=3&page_token="+first.Text("next_page_token"), nil)
	if first.Len("items") != 3 || second.Len("items") != 1 || second.Text("next_page_token") != "" {
		t.Errorf("pages have %d and %d items", first.Len("items"), second.Len("items"))
	}
	for _, query := range []string{"?kinds=0", "?statuses=99", "?page_size=-1", "?page_token=!", "?created_from.month=13&created_from.year=2020"} {
		a.do(400, "GET", "pending"+query, nil)
	}
}

func TestAdminReadsOriginalItems(t *testing.T) {
	a := startAdmin(t, nil)
	scraped := a.addPending(db.InsertPendingItemParams{Kind: "unmatched_release", Status: "escalated", Topic: "releases", Payload: []byte(`{
		"id": "x", "name": "Song", "artists": ["One", "Two"], "publish_date": "2026-12-01T23:30:00-05:00", "link": "https://example.com/a",
		"source": "NPR", "release_type": "track", "special": "Best New Track"}`)})
	item := a.do(200, "GET", "pending/"+scraped, nil)
	if item.Text("item.source") != "NPR" || item.Text("item.link") != "https://example.com/a" || item.Text("item.original.title") != "Song" ||
		item.Text("item.original.artists.1") != "Two" || item.Text("item.original.type") != "RELEASE_TYPE_TRACK" || item.Get("item.original.reference_date.day") != 2.0 {
		t.Errorf("scraped = %s", item.Raw)
	}
	if a.metadata.matched.GetKind() != metadatav1.ReleaseKind_RELEASE_KIND_TRACK || a.metadata.matched.GetReferenceDate().GetDay() != 2 {
		t.Errorf("matched = %v", a.metadata.matched)
	}
	legacy := a.addPending(db.InsertPendingItemParams{Kind: "unmatched_release", Status: "escalated", Topic: "legacy-albums", Payload: []byte(`{
		"legacy_id": 5, "name": "Old", "artists": ["One"], "release_date": "2023-05-12", "score": 87, "review": "*Good*", "tags": ["art rock"]}`)})
	item = a.do(200, "GET", "pending/"+legacy, nil)
	if item.Text("item.original.type") != "RELEASE_TYPE_ALBUM" || item.Get("item.original.score") != 87.0 || item.Text("item.original.review_markdown") != "*Good*" ||
		item.Text("item.original.tags.0") != "art rock" || item.Get("item.original.reference_date.year") != 2023.0 {
		t.Errorf("legacy = %s", item.Raw)
	}
}

func TestAdminSurvivesMalformedPayloads(t *testing.T) {
	a := startAdmin(t, nil)
	for _, topic := range []string{"releases", "legacy-albums", "unknown"} {
		for i, payload := range []string{"", "null", "[]", `"text"`, "7", `{"name": 5, "artists": [1, "x"], "publish_date": "soon", "release_date": 3, "score": "high", "tags": {}, "source": [], "link": null}`} {
			item := db.InsertPendingItemParams{Kind: "unmatched_release", Status: "escalated", Topic: topic, MessageKey: strconv.Itoa(i)}
			if payload != "" {
				item.Payload = []byte(payload)
			}
			got := a.do(200, "GET", "pending/"+a.addPending(item), nil)
			if got.Text("item.original.title") != "" || got.Len("item.original.artists") != 0 {
				t.Errorf("%s %s = %s", topic, payload, got.Raw)
			}
		}
	}
	if got := a.do(200, "GET", "pending?page_size=100&sources=Bandcamp", nil); got.Len("items") != 1 {
		t.Errorf("list = %s", got.Raw)
	}
	if a.metadata.lookups != 0 {
		t.Errorf("items without a title were looked up %d times", a.metadata.lookups)
	}
}

func TestAdminGetsCandidatesAndAttempts(t *testing.T) {
	a := startAdmin(t, nil)
	id := a.findPending(`Untitled 7"`)
	a.metadata.matches = []*metadatav1.ReleaseMatch{
		{Release: &metadatav1.ReleaseSummary{
			Id: adminLovelessGroup, Title: "Loveless", PrimaryType: metadatav1.ReleaseType_RELEASE_TYPE_ALBUM, CoverArtUrl: "https://example.com/c",
			ArtistCredits: []*metadatav1.ArtistCredit{{ArtistId: adminNewArtist, Name: "Unknown"}, {ArtistId: "a74b1b7f-71a5-4011-9441-d0b5e4122711", Name: "Radiohead"}},
		}, Confidence: 0.7, EditionId: adminNewEdition, EditionNote: "Deluxe"},
		{Release: &metadatav1.ReleaseSummary{Id: adminLovelessGroup}, RecordingId: adminNewRecording},
	}
	got := a.do(200, "GET", "pending/"+id, nil)
	if got.Len("attempts") != 3 || got.Text("attempts.0.error") != "no match" || got.Text("attempts.0.attempted_at") <= got.Text("attempts.1.attempted_at") {
		t.Errorf("attempts = %s", got.Raw)
	}
	radiohead := a.release(a.Release("ok-computer")).Text("release.artist_credits.0.artist_id")
	if got.Get("candidates_unavailable") != false || got.Len("candidates") != 2 || got.Get("candidates.0.confidence") != 0.7 || got.Text("candidates.0.musicbrainz.edition_id") != adminNewEdition ||
		got.Text("candidates.0.edition_note") != "Deluxe" || got.Text("candidates.0.type") != "RELEASE_TYPE_ALBUM" || got.Text("candidates.1.type") != "RELEASE_TYPE_TRACK" ||
		got.Text("candidates.0.artist_credits.0.artist_id") != "" || got.Text("candidates.0.artist_credits.1.artist_id") != radiohead {
		t.Errorf("candidates = %s", got.Raw)
	}
	a.metadata.fail(codes.Unavailable, "busy")
	if got := a.do(200, "GET", "pending/"+id, nil); got.Get("candidates_unavailable") != true || got.Len("candidates") != 0 || got.Len("attempts") != 3 {
		t.Errorf("without music-metadata = %s", got.Raw)
	}
	a.metadata.err, a.metadata.matches = nil, nil
	if got := a.do(200, "GET", "pending/"+id, nil); got.Get("candidates_unavailable") != false || got.Len("candidates") != 0 {
		t.Errorf("without candidates = %s", got.Raw)
	}
	a.do(404, "GET", "pending/"+adminMissing, nil)
	a.do(400, "GET", "pending/nope", nil)
}

func TestAdminPendingItemsShowTheirRelease(t *testing.T) {
	a := startAdmin(t, nil)
	want := map[string]string{}
	for _, key := range []string{"dummy", "blue"} {
		release := a.Data.Releases[key]
		id := a.addPending(db.InsertPendingItemParams{Kind: "review_without_score", Status: "escalated", Topic: "legacy-albums", MessageKey: key, ReleaseID: &release, Payload: []byte(`{"review": "Text"}`)})
		want[id] = release.String()
	}
	found := 0
	for _, item := range items(a.do(200, "GET", "pending?page_size=100", nil), "items") {
		equal(t, "release of a listed item", item.Text("release.id"), item.Text("release_id"))
		if release, ok := want[item.Text("id")]; ok {
			found++
			equal(t, "release ID", item.Text("release.id"), release)
			equal(t, "release", item.Get("release.title"), a.release(release).Get("release.title"))
			equal(t, "release of one item", a.do(200, "GET", "pending/"+item.Text("id"), nil).Get("item.release"), item.Get("release"))
			equal(t, "release of a retried item", a.do(200, "POST", "pending/"+item.Text("id")+"/retry", nil).Get("item.release"), item.Get("release"))
		}
	}
	equal(t, "items found", found, 2)
	equal(t, "release of an unmatched item", a.do(200, "GET", "pending/"+a.findPending("Unreleased Demo"), nil).Get("item.release"), nil)
}

func TestAdminResolvesPendingItem(t *testing.T) {
	a := startAdmin(t, nil)
	id := a.findPending("Unreleased Demo")
	got := a.do(200, "POST", "pending/"+id+"/resolve", adminGroup(adminNewGroup))
	if got.Text("release.title") != "New Album" || adminTags(got)["new genre"] != "TAG_SOURCE_MUSICBRAINZ" {
		t.Errorf("release = %s", got.Raw)
	}
	if done := a.completer.completed; len(done) != 1 || done[0].item.String() != id || done[0].release.String() != got.Text("release.id") || done[0].score != nil {
		t.Errorf("completed = %v", done)
	}
	item := a.do(200, "GET", "pending/"+id, nil)
	if item.Text("item.status") != "PENDING_STATUS_RESOLVED" || item.Text("item.release_id") != got.Text("release.id") || item.Get("item.next_retry_at") != nil {
		t.Errorf("item = %s", item.Raw)
	}
	for _, action := range []string{"resolve", "retry", "dismiss"} {
		a.do(400, "POST", "pending/"+id+"/"+action, adminGroup(adminNewGroup))
	}

	track := a.findPending(`Untitled 7"`)
	got = a.do(200, "POST", "pending/"+track+"/resolve", map[string]any{"musicbrainz": map[string]any{"recording_id": adminNewRecording}})
	if got.Text("release.type") != "RELEASE_TYPE_TRACK" || got.Text("release.musicbrainz.release_group_id") != adminNewGroup {
		t.Errorf("track = %s", got.Raw)
	}
}

func TestAdminResolvesReviewWithOnlyAScore(t *testing.T) {
	a := startAdmin(t, nil)
	release := a.Data.Releases["dummy"]
	id := a.addPending(db.InsertPendingItemParams{Kind: "review_without_score", Status: "escalated", Topic: "legacy-albums", ReleaseID: &release, Payload: []byte(`{"review": "Text"}`)})
	path := "pending/" + id + "/resolve"
	if got := a.do(400, "POST", path, nil); !strings.Contains(got.Raw, "score") {
		t.Errorf("without a score = %s", got.Raw)
	}
	a.do(400, "POST", path, map[string]any{"score": 101})
	a.do(400, "POST", path, map[string]any{"score": -1})
	wrong := adminGroup(adminNewGroup)
	wrong["score"] = 5
	a.do(400, "POST", path, wrong)
	if got := a.Expect(200, "GET", "/v1/releases?musicbrainz_id="+adminNewGroup, "", nil); got.Len("releases") != 0 {
		t.Errorf("the refused release was kept: %s", got.Raw)
	}
	if got := a.do(200, "POST", path, map[string]any{"score": 0}); got.Text("release.id") != release.String() {
		t.Errorf("release = %s", got.Raw)
	}
	if done := a.completer.completed; len(done) != 1 || done[0].score == nil || *done[0].score != 0 {
		t.Errorf("completed = %v", done)
	}
}

func TestAdminResolveRefusals(t *testing.T) {
	a := startAdmin(t, nil)
	scraped, review := a.findPending("Unreleased Demo"), a.findPending("Dummy")
	a.do(400, "POST", "pending/"+scraped+"/resolve", nil)
	a.do(400, "POST", "pending/"+review+"/resolve", map[string]any{"score": 50})
	a.do(400, "POST", "pending/"+review+"/resolve", adminGroup(adminNewGroup))
	scored := adminGroup(adminNewGroup)
	scored["score"] = 50
	a.do(400, "POST", "pending/"+scraped+"/resolve", scored)
	cover := a.do(200, "GET", "pending?kinds=PENDING_KIND_MISSING_COVER", nil).Text("items.0.id")
	a.do(400, "POST", "pending/"+cover+"/resolve", adminGroup(adminNewGroup))
	a.do(404, "POST", "pending/"+adminMissing+"/resolve", adminGroup(adminNewGroup))
	for _, reference := range []map[string]any{
		{}, {"edition_id": adminNewEdition}, {"release_group_id": "nope"}, {"recording_id": adminNewRecording, "edition_id": adminNewEdition},
	} {
		a.do(400, "POST", "pending/"+scraped+"/resolve", map[string]any{"musicbrainz": reference})
	}
	if a.metadata.lookups != 0 {
		t.Errorf("refused requests made %d lookups", a.metadata.lookups)
	}
	a.do(404, "POST", "pending/"+scraped+"/resolve", adminGroup(adminMissing))
	a.metadata.fail(codes.DeadlineExceeded, "slow")
	a.do(503, "POST", "pending/"+scraped+"/resolve", adminGroup(adminNewGroup))
	if got := a.pendingStatus(scraped); got != "PENDING_STATUS_RETRYING" {
		t.Errorf("status = %s", got)
	}
}

func TestAdminFailedResolveChangesNothing(t *testing.T) {
	a := startAdmin(t, nil)
	a.completer.err = errAdminBroken
	id := a.findPending("Unreleased Demo")
	a.do(500, "POST", "pending/"+id+"/resolve", adminGroup(adminNewGroup))
	if got := a.pendingStatus(id); got != "PENDING_STATUS_RETRYING" {
		t.Errorf("status = %s", got)
	}
	if got := a.Expect(200, "GET", "/v1/releases?musicbrainz_id="+adminNewGroup, "", nil); got.Len("releases") != 0 {
		t.Errorf("release was kept: %s", got.Raw)
	}
	if got := a.Expect(200, "GET", "/v1/new-music?sources=Completed", "", nil); got.Len("items") != 0 {
		t.Errorf("completion was kept: %s", got.Raw)
	}
}

func TestAdminRetriesAndDismisses(t *testing.T) {
	a := startAdmin(t, nil)
	id := a.findPending(`Untitled 7"`)
	got := a.do(200, "POST", "pending/"+id+"/retry", nil)
	next, err := time.Parse(time.RFC3339, got.Text("item.next_retry_at"))
	if err != nil || time.Since(next).Abs() > time.Minute || got.Text("item.status") != "PENDING_STATUS_RETRYING" || got.Get("item.retry_count") != 0.0 {
		t.Errorf("retry = %s", got.Raw)
	}
	a.do(200, "POST", "pending/"+id+"/dismiss", nil)
	if got := a.pendingStatus(id); got != "PENDING_STATUS_DISMISSED" {
		t.Errorf("status = %s", got)
	}
	for _, action := range []string{"resolve", "retry", "dismiss"} {
		a.do(400, "POST", "pending/"+id+"/"+action, adminGroup(adminNewGroup))
		a.do(404, "POST", "pending/"+adminMissing+"/"+action, adminGroup(adminNewGroup))
	}
}

func TestAdminRacingPendingActionsHaveOneWinner(t *testing.T) {
	a := startAdmin(t, nil)
	id := a.findPending("Unreleased Demo")
	path := "pending/" + id + "/"
	responses := a.race("POST", []string{path + "resolve", path + "dismiss", path + "resolve", path + "dismiss", path + "resolve"}, func(int) any { return adminGroup(adminNewGroup) })
	if adminCountStatus(responses, 200) != 1 || adminCountStatus(responses, 400) != 4 {
		t.Errorf("responses = %v", responses)
	}
	resolved := a.pendingStatus(id) == "PENDING_STATUS_RESOLVED"
	if resolved != (len(a.completer.completed) == 1) {
		t.Errorf("resolved = %v, completed = %v", resolved, a.completer.completed)
	}
}

func TestAdminResolvingTwoItemsToOneReleaseSavesItOnce(t *testing.T) {
	a := startAdmin(t, nil)
	var paths []string
	for range 5 {
		id := a.addPending(db.InsertPendingItemParams{Kind: "unmatched_release", Status: "escalated", Topic: "releases", MessageKey: uuid.NewString()})
		paths = append(paths, "pending/"+id+"/resolve")
	}
	responses := a.race("POST", paths, func(int) any { return adminGroup(adminNewGroup) })
	for _, response := range responses {
		if response.Status != 200 || response.Text("release.id") != responses[0].Text("release.id") {
			t.Errorf("response = %s", response.Raw)
		}
	}
}

func TestAdminGetsCandidatesOnTheirOwn(t *testing.T) {
	a := startAdmin(t, nil)
	id := a.findPending(`Untitled 7"`)
	path := "pending/" + id
	a.metadata.matches = []*metadatav1.ReleaseMatch{{Release: &metadatav1.ReleaseSummary{Id: adminLovelessGroup, Title: "Loveless"}, Confidence: 0.7}}
	whole := a.do(200, "GET", path, nil)
	lookups := a.metadata.lookups
	without := a.do(200, "GET", path+"?without_candidates=true", nil)
	equal(t, "lookups without candidates", a.metadata.lookups, lookups)
	if without.Len("candidates") != 0 || without.Get("candidates_unavailable") != false {
		t.Errorf("without candidates = %s", without.Raw)
	}
	equal(t, "item", without.Get("item"), whole.Get("item"))
	equal(t, "attempts", without.Get("attempts"), whole.Get("attempts"))
	if own := a.do(200, "GET", path+"/candidates", nil); own.Len("candidates") != 1 || own.Text("candidates.0.title") != "Loveless" {
		t.Errorf("candidates = %s", own.Raw)
	}
	equal(t, "candidates", a.do(200, "GET", path+"/candidates", nil).Get("candidates"), whole.Get("candidates"))

	for code, want := range map[codes.Code]int{codes.Unavailable: 503, codes.DeadlineExceeded: 503, codes.Internal: 500} {
		a.metadata.fail(code, "the upstream message")
		if got := a.do(want, "GET", path+"/candidates", nil); strings.Contains(got.Raw, "upstream") {
			t.Errorf("error = %s", got.Raw)
		}
		a.do(200, "GET", path+"?without_candidates=true", nil)
	}
	a.do(200, "POST", path+"/dismiss", nil)
	equal(t, "candidates of a dismissed item", a.do(200, "GET", path+"/candidates", nil).Get("candidates"), []any{})
	a.do(404, "GET", "pending/"+adminMissing+"/candidates", nil)
	a.do(400, "GET", "pending/nope/candidates", nil)
}

func TestAdminPendingFilters(t *testing.T) {
	a := startAdmin(t, nil)
	for i, item := range []db.InsertPendingItemParams{
		{Topic: "releases", Payload: []byte(`{"name": "x", "source": "Never Matched"}`)},
		{Topic: "releases", Payload: []byte(`{"name": "y", "source": "Never Matched"}`)},
		{Topic: "releases", Payload: []byte(`{"source": ""}`)},
		{Topic: "releases", Payload: []byte(`{"source": ["list"]}`)},
		{Topic: "releases", Payload: []byte(`{"source": null}`)},
		{Topic: "releases", Payload: []byte(`"text"`)},
		{Topic: "releases"},
		{Topic: "legacy-albums", Payload: []byte(`{"source": "Old site"}`)},
	} {
		item.Kind, item.Status, item.MessageKey = "unmatched_release", "escalated", strconv.Itoa(i)
		a.addPending(item)
	}
	sources, _ := a.do(200, "GET", "pending/filters", nil).Get("sources").([]any)
	equal(t, "sources", sources, []string{"Bandcamp", "Never Matched", "Stereogum"})
	for _, source := range sources {
		if len(items(a.do(200, "GET", with("pending", "sources", source.(string)), nil), "items")) == 0 {
			t.Errorf("no pending items from %s", source)
		}
	}
}
