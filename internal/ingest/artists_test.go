package ingest

import (
	"slices"
	"testing"

	centralv1 "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	metadatav1 "github.com/SSinghNet/music-contracts/gen/go/music/metadata/v1"
	"github.com/google/uuid"

	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/store"
)

func (h *harness) describe(wantWork bool) {
	h.t.Helper()
	if worked, err := h.DescribeOneArtist(h.t.Context()); err != nil || worked != wantWork {
		h.t.Fatalf("describe = %v, %v, want %v", worked, err, wantWork)
	}
}

func TestArtistDetailsAreFetchedOnceForCreditedArtists(t *testing.T) {
	h := start(t)
	h.describe(false)
	h.consume(TopicReleases, "event-1", scraped(nil))
	h.counts(map[string]int{"artists": 2})
	h.describe(true)
	h.describe(false)
	h.consume(TopicReleases, "event-2", scraped(map[string]any{"id": "event-2"}))
	h.describe(false)
	if !slices.Equal(h.metadata.artists, []string{artistID}) {
		t.Errorf("fetched %v", h.metadata.artists)
	}

	credits, err := h.queries.ReleaseCredits(t.Context(), []uuid.UUID{h.releaseID()})
	if err != nil {
		t.Fatal(err)
	}
	artist, err := store.View{}.Artist(t.Context(), h.queries, credits[0].ArtistID)
	if err != nil {
		t.Fatal(err)
	}
	if artist.GetName() != "Canonical Name" || artist.GetSortName() != "Name, Canonical" || artist.GetType() != centralv1.ArtistType_ARTIST_TYPE_GROUP || artist.GetCountry() != "GB" || artist.GetBeginDate().GetYear() != 1985 ||
		artist.GetBio().GetText() != "A band." || artist.GetBio().GetLicense() == "" || len(artist.GetLinks()) != 1 || credits[0].Name != "Credited Name" {
		t.Errorf("artist = %v, credit = %+v", artist, credits[0])
	}
}

func TestArtistFailureWaitsBeforeTheNextTry(t *testing.T) {
	h := start(t)
	h.consume(TopicReleases, "event-1", scraped(nil))
	h.counts(map[string]int{"new_music": 1})
	h.metadata.artistErr = unavailable
	if _, err := h.DescribeOneArtist(t.Context()); err == nil {
		t.Error("the failure was not reported")
	}
	h.describe(false)
}

func TestArtistIsFetchedUntilComplete(t *testing.T) {
	h := start(t)
	h.timing.ArtistRetry = 0
	h.consume(TopicReleases, "event-1", scraped(nil))
	h.metadata.artistErr = unavailable
	if _, err := h.DescribeOneArtist(t.Context()); err == nil {
		t.Error("the failure was not reported")
	}
	h.metadata.artistErr = nil
	h.metadata.artistGaps = []metadatav1.Source{metadatav1.Source_SOURCE_WIKIPEDIA}
	h.describe(true)
	h.metadata.artistGaps = nil
	h.describe(true)
	h.describe(false)
}

func TestArtistPhotoSurvivesAGap(t *testing.T) {
	h := start(t)
	h.timing.ArtistRetry = 0
	h.consume(TopicReleases, "event-1", scraped(nil))
	source := func() string {
		credits, err := h.queries.ReleaseCredits(t.Context(), []uuid.UUID{h.releaseID()})
		if err != nil {
			t.Fatal(err)
		}
		image, err := h.queries.LockArtistImage(t.Context(), credits[0].ArtistID)
		if err != nil {
			t.Fatal(err)
		}
		return image.ImageSourceUrl
	}
	gap := []metadatav1.Source{metadatav1.Source_SOURCE_WIKIPEDIA}
	h.metadata.artistURL, h.metadata.artistGaps = "https://example.com/photo", gap
	h.describe(true)
	h.metadata.artistURL = ""
	h.describe(true)
	if got := source(); got != "https://example.com/photo" {
		t.Errorf("after a gap = %q", got)
	}
	h.metadata.artistGaps = nil
	h.describe(true)
	if got := source(); got != "" {
		t.Errorf("after the photo was removed = %q", got)
	}
}

func TestArtistBioSurvivesAGap(t *testing.T) {
	h := start(t)
	h.timing.ArtistRetry = 0
	h.consume(TopicReleases, "event-1", scraped(nil))
	credits, err := h.queries.ReleaseCredits(t.Context(), []uuid.UUID{h.releaseID()})
	if err != nil {
		t.Fatal(err)
	}
	save := func(artist *metadatav1.Artist) string {
		if err := saveArtistDetails(t.Context(), h.queries, credits[0].ArtistID, "Artist", artist); err != nil {
			t.Fatal(err)
		}
		saved, err := h.queries.GetArtist(t.Context(), credits[0].ArtistID)
		if err != nil {
			t.Fatal(err)
		}
		return saved.BioText + "|" + saved.BioLicense
	}
	save(&metadatav1.Artist{Bio: &metadatav1.SourcedText{Text: "A band.", License: "CC"}})
	if got := save(&metadatav1.Artist{UnavailableSources: []metadatav1.Source{metadatav1.Source_SOURCE_WIKIPEDIA}}); got != "A band.|CC" {
		t.Errorf("after a gap = %q", got)
	}
	if got := save(&metadatav1.Artist{}); got != "|" {
		t.Errorf("after the bio was removed = %q", got)
	}
}

func TestLookedUpArtistsKeepOnlyWebLinks(t *testing.T) {
	h := start(t)
	h.consume(TopicReleases, "event-1", scraped(nil))
	credits, err := h.queries.ReleaseCredits(t.Context(), []uuid.UUID{h.releaseID()})
	if err != nil {
		t.Fatal(err)
	}
	id, script := credits[0].ArtistID, "javascript:alert(1)"
	if err := saveArtistDetails(t.Context(), h.queries, id, "Artist", &metadatav1.Artist{
		Bio:         &metadatav1.SourcedText{Text: "A band.", SourceUrl: script},
		ImageUrl:    "https://example.com/photo",
		ImageCredit: &metadatav1.ImageCredit{Author: "Ann", License: "CC BY 4.0", LicenseUrl: script, SourceUrl: "https://example.com/page"},
		Links:       []*metadatav1.Link{{Type: "bad", Url: script}, {Type: "official homepage", Url: "https://example.com/home"}},
	}); err != nil {
		t.Fatal(err)
	}
	saved, err := h.queries.GetArtist(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if saved.BioText != "A band." || saved.BioSourceUrl != "" || saved.ImageAuthor != "Ann" || saved.ImageLicenseUrl != "" || saved.ImagePageUrl != "https://example.com/page" {
		t.Errorf("saved = %+v", saved)
	}
	artist, err := store.View{}.Artist(t.Context(), h.queries, id)
	if err != nil {
		t.Fatal(err)
	}
	if links := artist.GetLinks(); len(links) != 1 || links[0].GetUrl() != "https://example.com/home" {
		t.Errorf("links = %v", links)
	}
}

func TestHandEditsSurviveArtistLookups(t *testing.T) {
	h := start(t)
	h.timing.ArtistRetry = 0
	h.consume(TopicReleases, "event-1", scraped(nil))
	credits, err := h.queries.ReleaseCredits(t.Context(), []uuid.UUID{h.releaseID()})
	if err != nil {
		t.Fatal(err)
	}
	id := credits[0].ArtistID
	h.metadata.artistURL = "https://example.com/photo"
	name, bio, empty := "By Hand", "My words.", ""
	if _, err := h.queries.UpdateArtist(t.Context(), db.UpdateArtistParams{ID: id, Name: &name, EditedFields: []string{"name"}}); err != nil {
		t.Fatal(err)
	}
	h.metadata.artistGaps = []metadatav1.Source{metadatav1.Source_SOURCE_WIKIPEDIA}
	h.describe(true)
	saved, err := h.queries.GetArtist(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Name != name || saved.SortName != "Name, Canonical" || saved.Country != "GB" {
		t.Errorf("after editing the name = %+v", saved)
	}

	if _, err := h.queries.UpdateArtist(t.Context(), db.UpdateArtistParams{
		ID: id, SortName: &empty, BioText: &bio, BioSourceUrl: &empty, BioLicense: &empty, EditedFields: []string{"sort_name", "bio"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := h.queries.SetArtistImageByHand(t.Context(), db.SetArtistImageByHandParams{ID: id}); err != nil {
		t.Fatal(err)
	}
	h.metadata.artistGaps = nil
	h.describe(true)
	h.describe(false)
	if saved, err = h.queries.GetArtist(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	image, err := h.queries.LockArtistImage(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Name != name || saved.SortName != "" || saved.BioText != bio || saved.BioLicense != "" || saved.Country != "GB" || image.ImageSourceUrl != "" {
		t.Errorf("after editing everything = %+v, photo = %+v", saved, image)
	}
}

func TestAGuestIsDescribedOnceCreditedOnARelease(t *testing.T) {
	h := start(t)
	h.consume(TopicReleases, "event-1", scraped(nil))
	h.describe(true)
	h.describe(false)
	guests, err := h.queries.ArtistIDsByMusicBrainzID(t.Context(), []uuid.UUID{uuid.MustParse(guestID)})
	if err != nil || len(guests) != 1 {
		t.Fatalf("guests = %v, %v", guests, err)
	}
	if err := h.queries.InsertReleaseCredit(t.Context(), db.InsertReleaseCreditParams{ReleaseID: h.releaseID(), Position: 2, ArtistID: guests[0].ID, Name: "Guest"}); err != nil {
		t.Fatal(err)
	}
	h.describe(true)
	if !slices.Equal(h.metadata.artists, []string{artistID, guestID}) {
		t.Errorf("fetched %v", h.metadata.artists)
	}
}

func TestResetFieldsAreLookedUpAgain(t *testing.T) {
	h := start(t)
	h.consume(TopicReleases, "event-1", scraped(nil))
	h.describe(true)
	credits, err := h.queries.ReleaseCredits(t.Context(), []uuid.UUID{h.releaseID()})
	if err != nil {
		t.Fatal(err)
	}
	id := credits[0].ArtistID
	before, err := h.queries.GetArtist(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	name, sortName := "By Hand", "Hand, By"
	if _, err := h.queries.UpdateArtist(t.Context(), db.UpdateArtistParams{ID: id, Name: &name, SortName: &sortName, EditedFields: []string{"name", "sort_name"}}); err != nil {
		t.Fatal(err)
	}
	h.describe(false)
	if err := h.queries.ResetArtistFields(t.Context(), db.ResetArtistFieldsParams{ID: id, Fields: []string{"sort_name"}}); err != nil {
		t.Fatal(err)
	}
	h.describe(true)
	after, err := h.queries.GetArtist(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if after.Name != name || after.SortName != before.SortName {
		t.Errorf("after the reset the artist is %q, %q", after.Name, after.SortName)
	}
}
