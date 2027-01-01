package apitest

import (
	"maps"
	"slices"
	"strings"
	"testing"

	metadatav1 "github.com/SSinghNet/music-contracts/gen/go/music/metadata/v1"
	"google.golang.org/genproto/googleapis/type/date"
	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/proto"
)

func (a *adminAPI) diff(release string) map[string][2]any {
	a.t.Helper()
	differences := map[string][2]any{}
	items, _ := a.do(200, "GET", "releases/"+release+"/metadata-diff", nil).Get("differences").([]any)
	for _, item := range items {
		difference := item.(map[string]any)
		differences[difference["field"].(string)] = [2]any{difference["stored"], difference["current"]}
	}
	return differences
}

func (a *adminAPI) changeLoveless() *metadatav1.Release {
	release := a.metadata.releases[adminReleaseKey(adminLovelessGroup, "")]
	release.Title = "Loveless!"
	release.ArtistCredits = []*metadatav1.ArtistCredit{{ArtistId: adminNewArtist, Name: "New Artist", JoinPhrase: " & "}}
	release.PrimaryType = metadatav1.ReleaseType_RELEASE_TYPE_EP
	release.SecondaryTypes = []string{"Live"}
	release.FirstReleaseDate = &date.Date{Year: 1992}
	release.Disambiguation = "new"
	release.Genres = []*metadatav1.Genre{{Name: "Dream Pop"}, {Name: "All-Time Favourites"}}
	release.Links = []*metadatav1.Link{{Type: "discogs", Url: "https://example.com/d"}}
	release.Description = &metadatav1.SourcedText{Text: "About", SourceUrl: "https://example.com/w", License: "CC"}
	release.ListeningStats = &metadatav1.ListeningStats{ListenCount: 10, ListenerCount: 4}
	release.Rating = &metadatav1.Rating{Value: 4.5, Votes: 12}
	release.Edition.Media = []*metadatav1.Medium{{Position: 1, Format: "Vinyl", Tracks: []*metadatav1.Track{{Position: 1, Number: "A1", Title: "Only"}}}}
	return release
}

func TestAdminSearchesMetadata(t *testing.T) {
	a := startAdmin(t, nil)
	a.metadata.found = &metadatav1.SearchResponse{
		Releases:      []*metadatav1.ReleaseSummary{{Id: adminNewGroup, Title: "New Album", PrimaryType: metadatav1.ReleaseType_RELEASE_TYPE_EP}},
		Artists:       []*metadatav1.ArtistSummary{{Id: adminNewArtist, Name: "New Artist", Disambiguation: "band"}},
		NextPageToken: "next",
	}
	got := a.do(200, "GET", "metadata/search?q=%20new%20&page_size=5&page_token=abc", nil)
	if got.Text("releases.0.musicbrainz.release_group_id") != adminNewGroup || got.Text("releases.0.type") != "RELEASE_TYPE_EP" ||
		got.Text("artists.0.musicbrainz_id") != adminNewArtist || got.Text("next_page_token") != "next" {
		t.Errorf("found = %s", got.Raw)
	}
	if sent := a.metadata.searched; sent.GetQuery() != "new" || sent.GetPageSize() != 5 || sent.GetPageToken() != "abc" {
		t.Errorf("sent = %v", sent)
	}
	a.do(400, "GET", "metadata/search", nil)
	a.do(400, "GET", "metadata/search?q=x&page_size=-1", nil)
	for code, want := range map[codes.Code]int{codes.InvalidArgument: 400, codes.NotFound: 404, codes.Unavailable: 503, codes.ResourceExhausted: 503, codes.DeadlineExceeded: 503, codes.Internal: 500} {
		a.metadata.fail(code, "the upstream message")
		got := a.do(want, "GET", "metadata/search?q=x", nil)
		if (code == codes.InvalidArgument) != strings.Contains(got.Raw, "the upstream message") {
			t.Errorf("%v = %s", code, got.Raw)
		}
	}
}

func TestAdminSearchesMetadataByType(t *testing.T) {
	a := startAdmin(t, nil)
	a.metadata.found = &metadatav1.SearchResponse{Tracks: []*metadatav1.ReleaseMatch{{
		RecordingId: adminNewRecording,
		Release: &metadatav1.ReleaseSummary{
			Id: adminNewGroup, Title: "New Song", PrimaryType: metadatav1.ReleaseType_RELEASE_TYPE_ALBUM, ArtistCredits: []*metadatav1.ArtistCredit{{ArtistId: adminNewArtist, Name: "New Artist"}},
		},
	}}}
	release := metadatav1.EntityType_ENTITY_TYPE_RELEASE
	for wanted, want := range map[string]*metadatav1.SearchRequest{
		"":            {},
		"UNSPECIFIED": {},
		"ALBUM":       {Types: []metadatav1.EntityType{release}, ReleaseTypes: []metadatav1.ReleaseType{metadatav1.ReleaseType_RELEASE_TYPE_ALBUM}},
		"EP":          {Types: []metadatav1.EntityType{release}, ReleaseTypes: []metadatav1.ReleaseType{metadatav1.ReleaseType_RELEASE_TYPE_EP}},
		"SINGLE":      {Types: []metadatav1.EntityType{release}, ReleaseTypes: []metadatav1.ReleaseType{metadatav1.ReleaseType_RELEASE_TYPE_SINGLE}},
		"TRACK":       {Types: []metadatav1.EntityType{metadatav1.EntityType_ENTITY_TYPE_TRACK}},
		"ARTIST":      {Types: []metadatav1.EntityType{metadatav1.EntityType_ENTITY_TYPE_ARTIST}},
	} {
		path := "metadata/search?q=new&page_size=5"
		if wanted != "" {
			path += "&type=METADATA_SEARCH_TYPE_" + wanted
		}
		a.do(200, "GET", path, nil)
		want.Query, want.PageSize = "new", 5
		if !proto.Equal(a.metadata.searched, want) {
			t.Errorf("%q: sent = %v, want %v", wanted, a.metadata.searched, want)
		}
	}
	a.do(400, "GET", "metadata/search?q=new&type=99", nil)
	a.do(400, "GET", "metadata/search?q=new&type=METADATA_SEARCH_TYPE_LABEL", nil)

	track := a.do(200, "GET", "metadata/search?q=new&type=METADATA_SEARCH_TYPE_TRACK", nil)
	if track.Text("releases.0.type") != "RELEASE_TYPE_TRACK" || track.Text("releases.0.title") != "New Song" || track.Text("releases.0.artist_credits.0.name") != "New Artist" {
		t.Errorf("track = %s", track.Raw)
	}
	added := a.do(200, "POST", "releases", map[string]any{"musicbrainz": track.Get("releases.0.musicbrainz")})
	if added.Text("release.title") != "New Song" || added.Text("release.type") != "RELEASE_TYPE_TRACK" {
		t.Errorf("added = %s", added.Raw)
	}
}

func TestAdminAddsReleases(t *testing.T) {
	a := startAdmin(t, nil)
	album := a.do(200, "POST", "releases", adminGroup(adminNewGroup))
	edition := a.do(200, "POST", "releases", map[string]any{"musicbrainz": map[string]any{"release_group_id": strings.ToUpper(adminNewGroup), "edition_id": adminNewEdition}})
	track := a.do(200, "POST", "releases", map[string]any{"musicbrainz": map[string]any{"recording_id": adminNewRecording}})
	if album.Text("release.title") != "New Album" || edition.Text("release.title") != "New Album (Deluxe)" || track.Text("release.title") != "New Song" ||
		edition.Text("release.other_editions.0.id") != album.Text("release.id") {
		t.Errorf("album = %s\nedition = %s\ntrack = %s", album.Raw, edition.Raw, track.Raw)
	}
	if again := a.do(200, "POST", "releases", adminGroup(adminNewGroup)); again.Text("release.id") != album.Text("release.id") {
		t.Errorf("added twice: %s", again.Raw)
	}
	a.do(400, "POST", "releases", nil)
	a.do(400, "POST", "releases", adminGroup("nope"))
	a.do(404, "POST", "releases", adminGroup(adminMissing))
}

func TestAdminUnchangedReleasesHaveNoDifferences(t *testing.T) {
	a := startAdmin(t, nil)
	for key, id := range a.Data.Releases {
		differences := a.diff(id.String())
		delete(differences, "tags")
		if len(differences) != 0 {
			t.Errorf("%s = %v", key, differences)
		}
	}
}

func TestAdminDiffsAndAppliesEverything(t *testing.T) {
	a := startAdmin(t, nil)
	loveless := a.Release("loveless")
	a.changeLoveless()
	differences := a.diff(loveless)
	want := []string{"artist_credits", "description", "disambiguation", "first_release_date", "links", "listen_count", "listener_count", "media",
		"musicbrainz_rating", "musicbrainz_votes", "release_date", "secondary_types", "tags", "title", "type"}
	if got := slices.Sorted(maps.Keys(differences)); !slices.Equal(got, want) {
		t.Errorf("fields = %v", got)
	}
	if differences["title"] != [2]any{"Loveless", "Loveless!"} || differences["description"][0] != nil || differences["type"][1] != "RELEASE_TYPE_EP" {
		t.Errorf("differences = %v", differences)
	}
	if tags := differences["tags"]; !slices.Equal(tags[0].([]any), []any{"shoegaze"}) || !slices.Equal(tags[1].([]any), []any{"Dream Pop"}) {
		t.Errorf("tags = %v", tags)
	}
	a.do(200, "PATCH", "releases/"+loveless, map[string]any{"title": "By hand"})
	got := a.do(200, "POST", "releases/"+loveless+"/metadata-diff/apply", nil)
	if got.Text("release.title") != "Loveless!" || got.Len("release.media") != 1 || got.Text("release.media.0.tracks.0.number") != "A1" ||
		got.Text("release.artist_credits.0.join_phrase") != " & " || got.Get("release.stats.musicbrainz_rating") != 4.5 {
		t.Errorf("applied = %s", got.Raw)
	}
	if tags := adminTags(got); !maps.Equal(tags, map[string]string{"Dream Pop": "TAG_SOURCE_MUSICBRAINZ", "all-time favourites": "TAG_SOURCE_MANUAL"}) {
		t.Errorf("tags = %v", tags)
	}
	if got.Get("release.stats.review_count") != 1.0 {
		t.Errorf("reviews were lost: %s", got.Raw)
	}
	if left := a.diff(loveless); len(left) != 0 {
		t.Errorf("left = %v", left)
	}
}

func TestAdminAppliesOnlyNamedFields(t *testing.T) {
	a := startAdmin(t, nil)
	loveless := a.Release("loveless")
	a.changeLoveless()
	path := "releases/" + loveless + "/metadata-diff/apply"
	a.do(400, "POST", path, map[string]any{"fields": []string{"title", "cover"}})
	a.do(400, "POST", path, map[string]any{"fields": []string{"duration"}})
	if a.metadata.lookups != 0 {
		t.Errorf("unknown fields caused %d lookups", a.metadata.lookups)
	}
	a.do(200, "POST", path, map[string]any{"fields": []string{"title", "release_date"}})
	left := a.diff(loveless)
	if _, ok := left["title"]; ok || len(left) != 13 {
		t.Errorf("left = %v", left)
	}
}

func TestAdminDiffsTracks(t *testing.T) {
	a := startAdmin(t, nil)
	archangel := a.Release("archangel")
	for _, recording := range a.metadata.recordings {
		recording.Title, recording.Duration, recording.FirstReleaseDate = "Changed", nil, nil
	}
	if got := slices.Sorted(maps.Keys(a.diff(archangel))); !slices.Equal(got, []string{"duration", "first_release_date", "release_date", "title"}) {
		t.Errorf("fields = %v", got)
	}
	a.do(400, "POST", "releases/"+archangel+"/metadata-diff/apply", map[string]any{"fields": []string{"type"}})
	got := a.do(200, "POST", "releases/"+archangel+"/metadata-diff/apply", nil)
	if got.Text("release.type") != "RELEASE_TYPE_TRACK" || got.Get("release.duration") != nil || got.Get("release.release_date") != nil || adminTags(got)["dubstep"] == "" {
		t.Errorf("applied = %s", got.Raw)
	}
}

func TestAdminUnavailableSourcesNeverEraseData(t *testing.T) {
	a := startAdmin(t, nil)
	loveless := a.Release("loveless")
	path := "releases/" + loveless + "/metadata-diff/apply"
	source := a.changeLoveless()
	a.do(200, "POST", path, nil)
	source.Title, source.Description, source.ListeningStats = "Again", nil, nil
	source.UnavailableSources = []metadatav1.Source{metadatav1.Source_SOURCE_LISTENBRAINZ, metadatav1.Source_SOURCE_WIKIPEDIA}
	if got := slices.Collect(maps.Keys(a.diff(loveless))); !slices.Equal(got, []string{"title"}) {
		t.Errorf("fields = %v", got)
	}
	a.do(503, "POST", path, map[string]any{"fields": []string{"title", "description"}})
	got := a.do(200, "POST", path, nil)
	if got.Text("release.title") != "Again" || got.Text("release.description.text") != "About" || got.Text("release.stats.listen_count") != "10" {
		t.Errorf("applied = %s", got.Raw)
	}
}

func TestAdminMetadataFailuresChangeNothing(t *testing.T) {
	a := startAdmin(t, nil)
	loveless := a.Release("loveless")
	before := a.release(loveless).Raw
	source := a.changeLoveless()
	source.Edition.Media[0].Tracks[0].RecordingId = "nope"
	a.do(500, "POST", "releases/"+loveless+"/metadata-diff/apply", nil)
	for code, want := range map[codes.Code]int{codes.NotFound: 404, codes.InvalidArgument: 400, codes.Unavailable: 503, codes.DeadlineExceeded: 503} {
		a.metadata.fail(code, "failed")
		a.do(want, "GET", "releases/"+loveless+"/metadata-diff", nil)
		a.do(want, "POST", "releases/"+loveless+"/metadata-diff/apply", nil)
		a.do(want, "POST", "releases", adminGroup(adminNewGroup))
		a.do(want, "POST", "releases/"+loveless+"/rematch", adminGroup(adminNewGroup))
	}
	a.do(404, "GET", "releases/"+adminMissing+"/metadata-diff", nil)
	a.do(404, "POST", "releases/"+adminMissing+"/metadata-diff/apply", nil)
	if after := a.release(loveless).Raw; !adminSameJSON(t, before, after) {
		t.Errorf("release changed from %s to %s", before, after)
	}
}

func TestAdminListsEditions(t *testing.T) {
	a := startAdmin(t, nil)
	a.metadata.editions = map[string][]*metadatav1.EditionSummary{adminNewGroup: {
		{Id: adminNewEdition, Title: "New Album", Disambiguation: "deluxe", Date: &date.Date{Year: 2009, Month: 3}, Country: "GB", Status: "Official", Format: "2×CD", TrackCount: 24},
		{Id: adminMissing, Title: "Bootleg"},
	}}
	path := "metadata/release-groups/" + adminNewGroup + "/editions"
	got := a.do(200, "GET", path, nil)
	equal(t, "editions", got.Len("editions"), 2)
	for field, want := range map[string]any{
		"id": adminNewEdition, "title": "New Album", "disambiguation": "deluxe", "date.year": 2009, "date.month": 3, "country": "GB", "status": "Official", "format": "2×CD", "track_count": 24,
	} {
		equal(t, field, got.Get("editions.0."+field), want)
	}
	equal(t, "date of an undated edition", got.Get("editions.1.date"), nil)
	equal(t, "background calls", a.metadata.background, 0)
	a.do(404, "GET", "metadata/release-groups/"+adminMissing+"/editions", nil)
	a.do(400, "GET", "metadata/release-groups/nope/editions", nil)
	for code, want := range map[codes.Code]int{codes.Unavailable: 503, codes.DeadlineExceeded: 503, codes.Internal: 500} {
		a.metadata.fail(code, "the upstream message")
		if got := a.do(want, "GET", path, nil); strings.Contains(got.Raw, "upstream") {
			t.Errorf("error = %s", got.Raw)
		}
	}
}
