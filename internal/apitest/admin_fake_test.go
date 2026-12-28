package apitest

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	centralv1 "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	metadatav1 "github.com/SSinghNet/music-contracts/gen/go/music/metadata/v1"
	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/SSinghNet/music-central/internal/admin"
	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/server"
)

const (
	adminLovelessGroup = "cb76227e-3ac0-3002-9a10-615a5b73cc59"
	adminOKGroup       = "b1392450-e666-3926-a536-22c65f834433"
	adminNewGroup      = "10000000-0000-4000-8000-000000000001"
	adminNewEdition    = "20000000-0000-4000-8000-000000000001"
	adminNewRecording  = "30000000-0000-4000-8000-000000000001"
	adminNewArtist     = "40000000-0000-4000-8000-000000000001"
	adminMissing       = "50000000-0000-4000-8000-000000000001"
)

type adminMetadata struct {
	metadatav1.MetadataServiceClient
	mu         sync.Mutex
	releases   map[string]*metadatav1.Release
	recordings map[string]*metadatav1.Recording
	editions   map[string][]*metadatav1.EditionSummary
	matches    []*metadatav1.ReleaseMatch
	match      *metadatav1.ReleaseMatch
	found      *metadatav1.SearchResponse
	err        error
	lookups    int
	background int
	matched    *metadatav1.MatchReleaseRequest
	searched   *metadatav1.SearchRequest
}

func adminReleaseKey(group, edition string) string { return group + "/" + edition }

func newAdminMetadata(t testing.TB) *adminMetadata {
	t.Helper()
	fake := &adminMetadata{releases: map[string]*metadatav1.Release{}, recordings: map[string]*metadatav1.Recording{}}
	raw, err := os.ReadFile("../seed/releases.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Albums []struct {
			EditionID string          `json:"edition_id"`
			Release   json.RawMessage `json:"release"`
		} `json:"albums"`
		Tracks []struct {
			Recording json.RawMessage `json:"recording"`
		} `json:"tracks"`
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	for _, album := range fixture.Albums {
		release := &metadatav1.Release{}
		if err := protojson.Unmarshal(album.Release, release); err != nil {
			t.Fatal(err)
		}
		fake.releases[adminReleaseKey(release.GetId(), album.EditionID)] = release
	}
	for _, track := range fixture.Tracks {
		recording := &metadatav1.Recording{}
		if err := protojson.Unmarshal(track.Recording, recording); err != nil {
			t.Fatal(err)
		}
		fake.recordings[recording.GetId()] = recording
	}
	credits := []*metadatav1.ArtistCredit{{ArtistId: adminNewArtist, Name: "New Artist"}}
	album := &metadatav1.Release{
		Id: adminNewGroup, Title: "New Album", ArtistCredits: credits, PrimaryType: metadatav1.ReleaseType_RELEASE_TYPE_ALBUM,
		Genres: []*metadatav1.Genre{{Name: "new genre"}},
	}
	fake.releases[adminReleaseKey(adminNewGroup, "")] = album
	edition := proto.CloneOf(album)
	edition.Edition = &metadatav1.Edition{Id: adminNewEdition, Title: "New Album (Deluxe)"}
	fake.releases[adminReleaseKey(adminNewGroup, adminNewEdition)] = edition
	fake.recordings[adminNewRecording] = &metadatav1.Recording{
		Id: adminNewRecording, Title: "New Song", ArtistCredits: credits, Releases: []*metadatav1.ReleaseSummary{{Id: adminNewGroup}},
	}
	return fake
}

func (m *adminMetadata) lookup(ctx context.Context) error {
	m.lookups++
	if sent, _ := metadata.FromOutgoingContext(ctx); len(sent.Get("music-priority")) > 0 {
		m.background++
	}
	return m.err
}

func (m *adminMetadata) GetRelease(ctx context.Context, req *metadatav1.GetReleaseRequest, _ ...grpc.CallOption) (*metadatav1.GetReleaseResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.lookup(ctx); err != nil {
		return nil, err
	}
	release, ok := m.releases[adminReleaseKey(req.GetId(), req.GetEditionId())]
	if !ok {
		return nil, status.Error(codes.NotFound, "not found")
	}
	return &metadatav1.GetReleaseResponse{Release: proto.CloneOf(release)}, nil
}

func (m *adminMetadata) GetTrack(ctx context.Context, req *metadatav1.GetTrackRequest, _ ...grpc.CallOption) (*metadatav1.GetTrackResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.lookup(ctx); err != nil {
		return nil, err
	}
	recording, ok := m.recordings[req.GetId()]
	if !ok {
		return nil, status.Error(codes.NotFound, "not found")
	}
	return &metadatav1.GetTrackResponse{Recording: proto.CloneOf(recording)}, nil
}

func (m *adminMetadata) ListEditions(ctx context.Context, req *metadatav1.ListEditionsRequest, _ ...grpc.CallOption) (*metadatav1.ListEditionsResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.lookup(ctx); err != nil {
		return nil, err
	}
	editions, ok := m.editions[req.GetReleaseId()]
	if !ok {
		return nil, status.Error(codes.NotFound, "not found")
	}
	return &metadatav1.ListEditionsResponse{Editions: editions}, nil
}

func (m *adminMetadata) MatchRelease(ctx context.Context, req *metadatav1.MatchReleaseRequest, _ ...grpc.CallOption) (*metadatav1.MatchReleaseResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.matched = req
	if err := m.lookup(ctx); err != nil {
		return nil, err
	}
	return &metadatav1.MatchReleaseResponse{Match: m.match, Candidates: m.matches}, nil
}

func (m *adminMetadata) Search(ctx context.Context, req *metadatav1.SearchRequest, _ ...grpc.CallOption) (*metadatav1.SearchResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.searched = req
	if err := m.lookup(ctx); err != nil {
		return nil, err
	}
	return m.found, nil
}

func (m *adminMetadata) fail(code codes.Code, message string) { m.err = status.Error(code, message) }

type adminCompletion struct {
	item, release uuid.UUID
	score         *int32
}

type adminCompleter struct {
	mu        sync.Mutex
	err       error
	completed []adminCompletion
}

func (c *adminCompleter) Complete(ctx context.Context, q *db.Queries, item, release uuid.UUID, score *int32) error {
	if err := q.InsertNewMusic(ctx, db.InsertNewMusicParams{
		ID: uuid.Must(uuid.NewV7()), EventID: item.String(), ReleaseID: release, Source: "Completed", Link: "https://example.com", PublishDate: time.Now(),
	}); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err != nil {
		return c.err
	}
	c.completed = append(c.completed, adminCompletion{item, release, score})
	return nil
}

type adminLag struct {
	topics []*centralv1.TopicLag
	err    error
}

func (l adminLag) Lag(context.Context) ([]*centralv1.TopicLag, error) { return l.topics, l.err }

type adminAPI struct {
	*API
	metadata  *adminMetadata
	completer *adminCompleter
	token     string
}

func startAdmin(t testing.TB, lag admin.LagReader) *adminAPI {
	t.Helper()
	a := &adminAPI{metadata: newAdminMetadata(t), completer: &adminCompleter{}}
	a.API = StartWith(t, server.Dependencies{Metadata: a.metadata, Completer: a.completer, Lag: lag})
	a.token = a.Login("admin")
	return a
}

func (a *adminAPI) do(want int, method, path string, body any) Response {
	a.t.Helper()
	return a.Expect(want, method, "/v1/admin/"+path, a.token, body)
}

func (a *adminAPI) release(id string) Response {
	a.t.Helper()
	return a.Expect(200, "GET", "/v1/releases/"+id, "", nil)
}

func (a *adminAPI) race(method string, paths []string, body func(int) any) []Response {
	a.t.Helper()
	responses := make([]Response, len(paths))
	var group sync.WaitGroup
	for i, path := range paths {
		group.Go(func() { responses[i] = a.Call(method, "/v1/admin/"+path, a.token, body(i)) })
	}
	group.Wait()
	return responses
}

func (a *adminAPI) addPending(item db.InsertPendingItemParams) string {
	a.t.Helper()
	item.ID = uuid.Must(uuid.NewV7())
	if err := db.New(a.Pool).InsertPendingItem(a.t.Context(), item); err != nil {
		a.t.Fatal(err)
	}
	return item.ID.String()
}

func adminTags(release Response) map[string]string {
	tags := map[string]string{}
	items, _ := release.Get("release.tags").([]any)
	for _, item := range items {
		tag := item.(map[string]any)
		tags[tag["name"].(string)] = tag["source"].(string)
	}
	return tags
}

func adminGroup(id string) map[string]any {
	return map[string]any{"musicbrainz": map[string]any{"release_group_id": id}}
}

func adminCountStatus(responses []Response, status int) int {
	count := 0
	for _, response := range responses {
		if response.Status == status {
			count++
		}
	}
	return count
}

var errAdminBroken = errors.New("broken")
