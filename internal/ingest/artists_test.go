package ingest

import (
	"slices"
	"testing"

	metadatav1 "github.com/SSinghNet/music-contracts/gen/go/music/metadata/v1"
	"github.com/google/uuid"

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
	if artist.GetName() != "Canonical Name" || artist.GetSortName() != "Name, Canonical" || artist.GetCountry() != "GB" || artist.GetBeginDate().GetYear() != 1985 ||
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
