package seed

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	metadatav1 "github.com/SSinghNet/music-contracts/gen/go/music/metadata/v1"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/encoding/protojson"

	"github.com/SSinghNet/music-central/internal/account"
	"github.com/SSinghNet/music-central/internal/database"
	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/store"
)

//go:embed releases.json
var releasesJSON []byte

type fixture struct {
	Albums []struct {
		Key         string          `json:"key"`
		EditionID   string          `json:"edition_id"`
		EditionNote string          `json:"edition_note"`
		Release     json.RawMessage `json:"release"`
	} `json:"albums"`
	Tracks []struct {
		Key            string          `json:"key"`
		ReleaseGroupID string          `json:"release_group_id"`
		Recording      json.RawMessage `json:"recording"`
	} `json:"tracks"`
}

type Data struct {
	Releases map[string]uuid.UUID
	Users    map[string]uuid.UUID
	Lists    map[string]uuid.UUID
}

var ErrNotEmpty = errors.New("the database already has releases, so test data was not added")

var users = []account.NewUser{
	{Username: "admin", DisplayName: "Admin", Admin: true},
	{Username: "avery", DisplayName: "Avery", Bio: "Mostly Radiohead."},
	{Username: "blake", DisplayName: "Blake 🎧", Bio: "Electronic music, and Björk."},
	{Username: "casey", DisplayName: "Casey"},
	{Username: "drew", DisplayName: "Drew"},
	{Username: "robin", DisplayName: "Robin"},
}

const DisabledUser = "robin"

var tags = []struct {
	name     string
	source   string
	releases []string
}{
	{"alternative rock", "musicbrainz", []string{"ok-computer", "ok-computer-collectors-edition", "in-rainbows", "in-rainbows-disk-2", "weezer-blue", "weezer-blue-deluxe-edition", "weezer-green"}},
	{"art pop", "musicbrainz", []string{"homogenic", "vespertine", "blonde"}},
	{"dubstep", "musicbrainz", []string{"burial", "rival-dealer", "archangel"}},
	{"electronic", "musicbrainz", []string{"homogenic", "vespertine", "kid-a", "burial", "brat"}},
	{"hip hop", "musicbrainz", []string{"igor", "madvillainy", "to-pimp-a-butterfly", "watch-the-throne", "not-like-us"}},
	{"jazz", "musicbrainz", []string{"kind-of-blue", "to-pimp-a-butterfly"}},
	{"shoegaze", "musicbrainz", []string{"loveless"}},
	{"singer-songwriter", "musicbrainz", []string{"blue", "pink-moon"}},
	{"all-time favourites", "manual", []string{"ok-computer", "loveless", "madvillainy"}},
	{"100% headphones", "manual", []string{"burial", "vespertine"}},
}

var reviews = []struct {
	user    string
	release string
	score   int32
	text    string
}{
	{"avery", "ok-computer", 98, "# Still astonishing\n\n**Airbag** into *Paranoid Android* is the best opening I know."},
	{"avery", "homogenic", 94, "Strings and beats."},
	{"avery", "paranoid-android", 94, ""},
	{"avery", "ok-computer-collectors-edition", 90, "The second disc is worth it."},
	{"avery", "in-rainbows", 97, ""},
	{"avery", "in-rainbows-disk-2", 80, ""},
	{"avery", "kid-a", 96, "Everything in its right place."},
	{"avery", "kid-a-mnesia", 88, ""},
	{"avery", "weezer-blue", 91, ""},
	{"avery", "weezer-green", 60, ""},
	{"avery", "loveless", 100, "Perfect."},
	{"avery", "watch-the-throne", 0, "Not for me."},
	{"blake", "ok-computer", 85, "Good, but `Fitter Happier` is a skip."},
	{"blake", "homogenic", 100, "Björk's best. ❄️"},
	{"blake", "vespertine", 97, ""},
	{"blake", "burial", 95, ""},
	{"blake", "rival-dealer", 93, ""},
	{"blake", "archangel", 99, ""},
	{"casey", "not-like-us", 92, ""},
	{"casey", "to-pimp-a-butterfly", 99, ""},
	{"casey", "ok-computer", 70, ""},
}

var lists = []struct {
	key         string
	user        string
	name        string
	description string
	releases    []string
}{
	{"radiohead", "avery", "Radiohead, ranked", "Every one I own.", []string{"in-rainbows", "ok-computer", "kid-a", "in-rainbows-disk-2"}},
	{"empty", "avery", "To hear", "", nil},
	{"night", "blake", "Night bus", "For late journeys.", []string{"burial", "rival-dealer", "vespertine", "dummy"}},
}

var newMusic = []struct {
	release string
	source  string
	date    string
	special string
}{
	{"brat", "Pitchfork", "2026-12-01T08:00:00Z", "Best New Album"},
	{"brat", "Stereogum", "2026-12-02T09:30:00Z", ""},
	{"not-like-us", "Pitchfork", "2026-12-03T10:00:00Z", "Best New Track"},
	{"ok-computer-collectors-edition", "Pitchfork", "2026-12-10T10:00:00Z", "Best New Reissue"},
	{"rival-dealer", "Bandcamp", "2026-12-15T23:59:59Z", ""},
	{"igor", "The Needle Drop", "2026-12-16T00:00:00Z", ""},
	{"blonde", "NPR", "2026-12-20T12:00:00Z", ""},
}

func Load(ctx context.Context, pool *pgxpool.Pool, password string) (*Data, error) {
	data := &Data{Releases: map[string]uuid.UUID{}, Users: map[string]uuid.UUID{}, Lists: map[string]uuid.UUID{}}
	return data, database.InTransaction(ctx, pool, func(q *db.Queries) error {
		exists, err := q.AnyReleaseExists(ctx)
		if err != nil {
			return err
		}
		if exists {
			return ErrNotEmpty
		}
		for _, load := range []func() error{
			func() error { return data.loadReleases(ctx, q) },
			func() error { return data.loadUsers(ctx, q, password) },
			func() error { return data.loadCatalogExtras(ctx, q) },
			func() error { return data.loadUserContent(ctx, q) },
			func() error { return data.loadPending(ctx, q) },
		} {
			if err := load(); err != nil {
				return err
			}
		}
		return nil
	})
}

func (d *Data) loadReleases(ctx context.Context, q *db.Queries) error {
	var source fixture
	if err := json.Unmarshal(releasesJSON, &source); err != nil {
		return err
	}
	for _, album := range source.Albums {
		release := &metadatav1.Release{}
		if err := protojson.Unmarshal(album.Release, release); err != nil {
			return fmt.Errorf("%s: %w", album.Key, err)
		}
		id, err := store.SaveAlbum(ctx, q, release, store.Edition{ID: album.EditionID, Note: album.EditionNote})
		if err != nil {
			return fmt.Errorf("%s: %w", album.Key, err)
		}
		d.Releases[album.Key] = id
	}
	for _, track := range source.Tracks {
		recording := &metadatav1.Recording{}
		if err := protojson.Unmarshal(track.Recording, recording); err != nil {
			return fmt.Errorf("%s: %w", track.Key, err)
		}
		id, err := store.SaveTrack(ctx, q, recording, track.ReleaseGroupID)
		if err != nil {
			return fmt.Errorf("%s: %w", track.Key, err)
		}
		d.Releases[track.Key] = id
	}
	return nil
}

func (d *Data) loadUsers(ctx context.Context, q *db.Queries, password string) error {
	for _, user := range users {
		user.Password = password
		id, err := account.CreateUser(ctx, q, user)
		if err != nil {
			return fmt.Errorf("%s: %w", user.Username, err)
		}
		d.Users[user.Username] = id
	}
	disabled := true
	_, err := q.UpdateUser(ctx, db.UpdateUserParams{ID: d.Users[DisabledUser], Disabled: &disabled})
	return err
}

func (d *Data) loadCatalogExtras(ctx context.Context, q *db.Queries) error {
	for _, tag := range tags {
		for _, key := range tag.releases {
			release, err := d.release(key)
			if err != nil {
				return err
			}
			if err := store.AddTag(ctx, q, release, tag.name, tag.source); err != nil {
				return err
			}
		}
	}
	for i, mention := range newMusic {
		release, err := d.release(mention.release)
		if err != nil {
			return err
		}
		published, err := time.Parse(time.RFC3339, mention.date)
		if err != nil {
			return err
		}
		if err := q.InsertNewMusic(ctx, db.InsertNewMusicParams{
			ID: uuid.Must(uuid.NewV7()), EventID: fmt.Sprintf("seed-%d", i+1), ReleaseID: release, Source: mention.source,
			Link: fmt.Sprintf("https://example.com/new-music/%d", i+1), PublishDate: published, SpecialLabel: mention.special,
		}); err != nil {
			return err
		}
	}
	return nil
}

func (d *Data) loadUserContent(ctx context.Context, q *db.Queries) error {
	for _, review := range reviews {
		release, err := d.release(review.release)
		if err != nil {
			return err
		}
		if _, err := q.PutReview(ctx, db.PutReviewParams{
			ID: uuid.Must(uuid.NewV7()), UserID: d.Users[review.user], ReleaseID: release, Score: review.score, TextMarkdown: review.text,
		}); err != nil {
			return err
		}
	}
	for _, list := range lists {
		id := uuid.Must(uuid.NewV7())
		d.Lists[list.key] = id
		if err := q.InsertList(ctx, db.InsertListParams{ID: id, UserID: d.Users[list.user], Name: list.name, Description: list.description}); err != nil {
			return err
		}
		for i, key := range list.releases {
			release, err := d.release(key)
			if err != nil {
				return err
			}
			if err := q.InsertListItem(ctx, db.InsertListItemParams{ID: uuid.Must(uuid.NewV7()), ListID: id, ReleaseID: release, Position: int32(i + 1)}); err != nil {
				return err
			}
		}
	}
	return nil
}

func (d *Data) loadPending(ctx context.Context, q *db.Queries) error {
	now := time.Now().UTC().Truncate(time.Second)
	retry := now.Add(5 * time.Minute)
	missingCover := d.Releases["rival-dealer"]
	for _, item := range []db.InsertPendingItemParams{
		{Kind: "unmatched_release", Status: "retrying", Topic: "releases", MessageKey: "seed-unmatched-1", RetryCount: 1, NextRetryAt: &retry,
			Payload: []byte(`{"name": "Unreleased Demo", "artists": ["Nobody Yet"], "release_type": "album", "source": "Bandcamp", "id": "seed-unmatched-1", "link": "https://example.com/unmatched/1", "publish_date": "2026-12-21T00:00:00Z"}`)},
		{Kind: "unmatched_release", Status: "escalated", Topic: "releases", MessageKey: "seed-unmatched-2", RetryCount: 3,
			Payload: []byte(`{"name": "Untitled 7\"", "artists": ["Nobody Yet"], "release_type": "track", "source": "Stereogum", "id": "seed-unmatched-2", "link": "https://example.com/unmatched/2", "publish_date": "2026-12-22T00:00:00Z"}`)},
		{Kind: "review_without_score", Status: "escalated", Topic: "legacy-albums", MessageKey: "412",
			Payload: []byte(`{"legacy_id": 412, "name": "Dummy", "artists": ["Portishead"], "release_date": "1994-08-22", "score": null, "review": "Need to finish this.", "tags": ["trip hop"], "created_at": "2024-01-02T03:04:05Z", "updated_at": "2024-02-03T04:05:06Z"}`)},
		{Kind: "missing_cover", Status: "escalated", ReleaseID: &missingCover, RetryCount: 3},
	} {
		item.ID = uuid.Must(uuid.NewV7())
		if err := q.InsertPendingItem(ctx, item); err != nil {
			return err
		}
		for attempt := range item.RetryCount {
			if err := q.InsertPendingAttempt(ctx, db.InsertPendingAttemptParams{
				PendingItemID: item.ID, AttemptedAt: now.Add(-5 * time.Minute * time.Duration(attempt+1)), Error: "no match",
			}); err != nil {
				return err
			}
		}
	}
	return nil
}

func (d *Data) release(key string) (uuid.UUID, error) {
	id, ok := d.Releases[key]
	if !ok {
		return uuid.Nil, fmt.Errorf("no release fixture named %q", key)
	}
	return id, nil
}
