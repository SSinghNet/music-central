package apitest

import (
	"context"
	"testing"

	metadatav1 "github.com/SSinghNet/music-contracts/gen/go/music/metadata/v1"
	"github.com/google/uuid"

	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/store"
)

func TestArtistsAreSortedBySortNameOrName(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	album := api.AddAlbums(newAlbum{title: "Abbey Road", artist: "The Beatles"}, newAlbum{title: "Waterloo", artist: "ABBA"}, newAlbum{title: "Ágúst", artist: "Ábel"})[0]
	beatles := uuid.MustParse(api.Expect(200, "GET", "/v1/releases/"+album, "", nil).Text("release.artist_credits.0.artist_id"))
	names := func() []string { return texts(api.Items("/v1/artists?page_size=100", "artists", ""), "name") }
	before := names()
	equal(t, "first artists", before[:2], []string{"ABBA", "Ábel"})
	api.Change(func(ctx context.Context, q *db.Queries) error {
		return q.SetArtistDetails(ctx, db.SetArtistDetailsParams{ID: beatles, Name: "The Beatles", SortName: "Beatles, The"})
	})
	after := names()
	equal(t, "number of artists", len(after), len(before))
	equal(t, "first artists by sort name", after[:3], []string{"ABBA", "Ábel", "The Beatles"})
}

func TestOnlyArtistsCreditedOnAReleaseAreListed(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	credit := func(name string) []*metadatav1.ArtistCredit {
		return []*metadatav1.ArtistCredit{{ArtistId: uuid.NewString(), Name: name}}
	}
	api.Change(func(ctx context.Context, q *db.Queries) error {
		_, err := store.SaveAlbum(ctx, q, &metadatav1.Release{
			Id: uuid.NewString(), Title: "Compilation", PrimaryType: metadatav1.ReleaseType_RELEASE_TYPE_ALBUM, ArtistCredits: credit("Main Act"),
			Edition: &metadatav1.Edition{Media: []*metadatav1.Medium{{Position: 1, Tracks: []*metadatav1.Track{{Position: 1, Title: "Song", ArtistCredits: credit("Guest Act")}}}}},
		}, store.Edition{})
		return err
	})
	listed := map[string]bool{}
	for _, name := range texts(api.Items("/v1/artists?page_size=100", "artists", ""), "name") {
		listed[name] = true
	}
	equal(t, "main act is listed", listed["Main Act"], true)
	equal(t, "guest act is listed", listed["Guest Act"], false)
	equal(t, "guest act is found by search", len(api.Items("/v1/search?q=guest%20act&types=SEARCH_TYPE_ARTIST", "artists", "")), 1)
}
