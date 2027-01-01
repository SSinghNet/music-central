package ingest

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	metadatav1 "github.com/SSinghNet/music-contracts/gen/go/music/metadata/v1"
	"github.com/google/uuid"
	"google.golang.org/genproto/googleapis/type/date"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/SSinghNet/music-central/internal/account"
	"github.com/SSinghNet/music-central/internal/database"
	"github.com/SSinghNet/music-central/internal/database/databasetest"
	"github.com/SSinghNet/music-central/internal/database/db"
)

const (
	groupID     = "10000000-0000-0000-0000-000000000001"
	editionID   = "20000000-0000-0000-0000-000000000001"
	recordingID = "30000000-0000-0000-0000-000000000001"
	artistID    = "40000000-0000-0000-0000-000000000001"
	guestID     = "40000000-0000-0000-0000-000000000002"
)

var (
	fast        = Timing{Call: 5 * time.Second, Lease: time.Minute, ArtistRetry: time.Hour, LateRetry: 24 * time.Hour, Idle: 20 * time.Millisecond}
	albumMatch  = &metadatav1.ReleaseMatch{Release: &metadatav1.ReleaseSummary{Id: groupID}}
	trackMatch  = &metadatav1.ReleaseMatch{Release: &metadatav1.ReleaseSummary{Id: groupID}, RecordingId: recordingID}
	unavailable = status.Error(codes.Unavailable, "metadata source is unavailable")
)

type fakeMetadata struct {
	metadatav1.MetadataServiceClient
	mu         sync.Mutex
	match      func(ctx context.Context, req *metadatav1.MatchReleaseRequest) (*metadatav1.ReleaseMatch, error)
	artistErr  error
	artistGaps []metadatav1.Source
	artistURL  string
	fetchErr   error
	labels     []*metadatav1.Label
	gaps       []metadatav1.Source
	edition    string
	fetching   func()
	label      *metadatav1.LabelDetails
	labelErr   error
	matches    []*metadatav1.MatchReleaseRequest
	releases   []*metadatav1.GetReleaseRequest
	tracks     int
	artists    []string
	labelIDs   []string
	priorities map[string][]string
}

func (f *fakeMetadata) notePriority(ctx context.Context, call string) {
	sent, _ := metadata.FromOutgoingContext(ctx)
	if f.priorities == nil {
		f.priorities = map[string][]string{}
	}
	f.priorities[call] = sent.Get("music-priority")
}

func (f *fakeMetadata) answer(match *metadatav1.ReleaseMatch, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.match = func(context.Context, *metadatav1.MatchReleaseRequest) (*metadatav1.ReleaseMatch, error) {
		return match, err
	}
}

func (f *fakeMetadata) matchCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.matches)
}

func (f *fakeMetadata) fetchCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.releases) + f.tracks
}

func (f *fakeMetadata) MatchRelease(ctx context.Context, req *metadatav1.MatchReleaseRequest, _ ...grpc.CallOption) (*metadatav1.MatchReleaseResponse, error) {
	if _, ok := ctx.Deadline(); !ok {
		return nil, errors.New("no deadline")
	}
	f.mu.Lock()
	f.matches = append(f.matches, req)
	f.notePriority(ctx, "match")
	match := f.match
	f.mu.Unlock()
	found, err := match(ctx, req)
	if err != nil {
		return nil, err
	}
	return &metadatav1.MatchReleaseResponse{Match: found}, nil
}

func (f *fakeMetadata) GetRelease(ctx context.Context, req *metadatav1.GetReleaseRequest, _ ...grpc.CallOption) (*metadatav1.GetReleaseResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.releases = append(f.releases, req)
	f.notePriority(ctx, "release")
	if f.fetching != nil {
		f.fetching()
	}
	if f.fetchErr != nil {
		return nil, f.fetchErr
	}
	edition := &metadatav1.Edition{Id: uuid.NewString(), Title: "Album", Labels: f.labels, Media: []*metadatav1.Medium{{Position: 1, Tracks: []*metadatav1.Track{
		{Position: 1, Title: "Song", RecordingId: recordingID, ArtistCredits: []*metadatav1.ArtistCredit{{ArtistId: guestID, Name: "Guest"}}},
	}}}}
	if req.GetEditionId() != "" {
		edition.Id, edition.Title = req.GetEditionId(), "Album (Deluxe)"
	}
	edition.Id = cmp.Or(f.edition, edition.Id)
	release := &metadatav1.Release{
		Id: req.GetId(), Title: "Album", PrimaryType: metadatav1.ReleaseType_RELEASE_TYPE_ALBUM, Edition: edition,
		ArtistCredits: []*metadatav1.ArtistCredit{{ArtistId: artistID, Name: "Credited Name"}}, Genres: []*metadatav1.Genre{{Name: "rock"}},
		UnavailableSources: f.gaps,
	}
	if !slices.Contains(f.gaps, metadatav1.Source_SOURCE_WIKIPEDIA) {
		release.Description = &metadatav1.SourcedText{Text: "An album.", SourceUrl: "https://example.com/album", License: "CC BY-SA 4.0"}
	}
	if !slices.Contains(f.gaps, metadatav1.Source_SOURCE_LISTENBRAINZ) {
		release.ListeningStats = &metadatav1.ListeningStats{ListenCount: 50, ListenerCount: 5}
	}
	return &metadatav1.GetReleaseResponse{Release: release}, nil
}

func (f *fakeMetadata) GetLabel(ctx context.Context, req *metadatav1.GetLabelRequest, _ ...grpc.CallOption) (*metadatav1.GetLabelResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.labelIDs = append(f.labelIDs, req.GetId())
	f.notePriority(ctx, "label")
	if f.fetching != nil {
		f.fetching()
	}
	return &metadatav1.GetLabelResponse{Label: f.label}, f.labelErr
}

func (f *fakeMetadata) GetTrack(ctx context.Context, req *metadatav1.GetTrackRequest, _ ...grpc.CallOption) (*metadatav1.GetTrackResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tracks++
	f.notePriority(ctx, "track")
	return &metadatav1.GetTrackResponse{Recording: &metadatav1.Recording{
		Id: req.GetId(), Title: "Song", ArtistCredits: []*metadatav1.ArtistCredit{{ArtistId: artistID, Name: "Credited Name"}},
	}}, nil
}

func (f *fakeMetadata) GetArtist(ctx context.Context, req *metadatav1.GetArtistRequest, _ ...grpc.CallOption) (*metadatav1.GetArtistResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.artists = append(f.artists, req.GetId())
	f.notePriority(ctx, "artist")
	if f.artistErr != nil {
		return nil, f.artistErr
	}
	var bio *metadatav1.SourcedText
	if len(f.artistGaps) == 0 {
		bio = &metadatav1.SourcedText{Text: "A band.", SourceUrl: "https://example.com/bio", License: "CC BY-SA 4.0"}
	}
	return &metadatav1.GetArtistResponse{Artist: &metadatav1.Artist{
		Id: req.GetId(), Name: "Canonical Name", SortName: "Name, Canonical", Type: metadatav1.ArtistType_ARTIST_TYPE_GROUP, Country: "GB", BeginDate: &date.Date{Year: 1985},
		Links: []*metadatav1.Link{{Type: "official homepage", Url: "https://example.com"}}, UnavailableSources: f.artistGaps, ImageUrl: f.artistURL,
		Bio: bio,
	}}, nil
}

type harness struct {
	*Worker
	t        *testing.T
	pool     *database.Pool
	metadata *fakeMetadata
	reviewer uuid.UUID
}

func start(t *testing.T) *harness {
	t.Parallel()
	t.Helper()
	pool := databasetest.Open(t, "")
	if err := database.Migrate(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	reviewer, err := account.CreateUser(t.Context(), db.New(pool), account.NewUser{Username: "owner", DisplayName: "Owner", Password: "correct horse battery"})
	if err != nil {
		t.Fatal(err)
	}
	fake := &fakeMetadata{}
	fake.answer(albumMatch, nil)
	return &harness{Worker: NewWorker(pool, fake, Completer{LegacyReviewer: "Owner"}, fast), t: t, pool: pool, metadata: fake, reviewer: reviewer}
}

func (h *harness) consume(topic, key string, value []byte) {
	h.t.Helper()
	if err := h.Consume(h.t.Context(), topic, []byte(key), value); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) retry() {
	h.t.Helper()
	if worked, err := h.RetryOne(h.t.Context()); err != nil || !worked {
		h.t.Fatalf("retry = %v, %v", worked, err)
	}
}

func (h *harness) complete(item, release uuid.UUID, score *int32) error {
	return database.InTransaction(h.t.Context(), h.pool, func(q *db.Queries) error {
		return h.completer.Complete(h.t.Context(), q, item, release, score)
	})
}

func (h *harness) pendingItem() databasetest.PendingItem {
	h.t.Helper()
	items := databasetest.PendingItems(h.t, h.pool)
	if len(items) != 1 {
		h.t.Fatalf("pending items = %+v, want one", items)
	}
	return items[0]
}

func (h *harness) counts(want map[string]int) {
	h.t.Helper()
	for table, count := range want {
		if got := databasetest.Count(h.t, h.pool, table); got != count {
			h.t.Errorf("%s has %d rows, want %d", table, got, count)
		}
	}
}

func (h *harness) releaseID() uuid.UUID {
	h.t.Helper()
	ids, err := h.queries.ListReleaseIDs(h.t.Context(), db.ListReleaseIDsParams{Types: []string{}, RowLimit: 10})
	if err != nil || len(ids) != 1 {
		h.t.Fatalf("releases = %v, %v, want one", ids, err)
	}
	return ids[0].ID
}

func (h *harness) release() db.GetReleaseRow {
	h.t.Helper()
	release, err := h.queries.GetRelease(h.t.Context(), h.releaseID())
	if err != nil {
		h.t.Fatal(err)
	}
	return release
}

func (h *harness) reviews() []db.Review {
	h.t.Helper()
	rows, err := h.queries.ListUserReviews(h.t.Context(), db.ListUserReviewsParams{UserID: h.reviewer, RowLimit: 100})
	if err != nil {
		h.t.Fatal(err)
	}
	var reviews []db.Review
	for _, row := range rows {
		found, err := h.queries.ReviewsByID(h.t.Context(), []uuid.UUID{row.ID})
		if err != nil {
			h.t.Fatal(err)
		}
		reviews = append(reviews, found...)
	}
	return reviews
}

func (h *harness) tags(release uuid.UUID) map[string]string {
	h.t.Helper()
	rows, err := h.queries.ReleaseTags(h.t.Context(), []uuid.UUID{release})
	if err != nil {
		h.t.Fatal(err)
	}
	sources := map[string]string{}
	for _, row := range rows {
		sources[row.Name] = row.Source
	}
	return sources
}

func scraped(changes map[string]any) []byte {
	return encode(map[string]any{
		"id": "event-1", "job_id": uuid.NewString(), "scraped_at": time.Now(), "name": "Album", "artists": []string{"Artist"},
		"publish_date": "2026-12-01T23:00:00-05:00", "link": "https://example.com/1", "source": "Pitchfork", "release_type": "album", "special": "Best New Album",
	}, changes)
}

func legacy(changes map[string]any) []byte {
	return encode(map[string]any{
		"legacy_id": 412, "name": "Album", "artists": []string{"Artist"}, "release_date": "2023-05-12", "score": 87, "review": "Review text",
		"tags": []string{"art rock", "Rock"}, "created_at": "2024-01-02T03:04:05Z", "updated_at": "2024-02-03T04:05:06Z",
	}, changes)
}

func encode(fields, changes map[string]any) []byte {
	for name, value := range changes {
		fields[name] = value
	}
	encoded, err := json.Marshal(fields)
	if err != nil {
		panic(err)
	}
	return encoded
}

func score(value int32) *int32 { return &value }
