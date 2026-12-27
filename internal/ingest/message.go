package ingest

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	metadatav1 "github.com/SSinghNet/music-contracts/gen/go/music/metadata/v1"
	"google.golang.org/genproto/googleapis/type/date"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/SSinghNet/music-central/internal/api"
)

const (
	TopicReleases     = "releases"
	TopicLegacyAlbums = "legacy-albums"
	TopicScrapeJobs   = "scrape-jobs"

	longestKey = 512
)

var topics = []string{TopicReleases, TopicLegacyAlbums, TopicScrapeJobs}

type mention struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Artists     []string  `json:"artists"`
	PublishDate time.Time `json:"publish_date"`
	Link        string    `json:"link"`
	Source      string    `json:"source"`
	ReleaseType string    `json:"release_type"`
	Special     string    `json:"special"`
}

type legacyAlbum struct {
	LegacyID    int64     `json:"legacy_id"`
	Name        string    `json:"name"`
	Artists     []string  `json:"artists"`
	ReleaseDate string    `json:"release_date"`
	Score       *int32    `json:"score"`
	Review      string    `json:"review"`
	Tags        []string  `json:"tags"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type message struct {
	topic   string
	key     string
	payload []byte
	match   *metadatav1.MatchReleaseRequest
	mention *mention
	album   *legacyAlbum
}

func (m *message) needsScore() bool {
	return m.album != nil && m.album.Score == nil && strings.TrimSpace(m.album.Review) != ""
}

func decode(topic, key string, payload []byte) (*message, error) {
	m := &message{topic: topic, key: key, payload: payload}
	var err error
	switch topic {
	case TopicReleases:
		err = m.decodeMention()
	case TopicLegacyAlbums:
		err = m.decodeLegacyAlbum()
	default:
		err = fmt.Errorf("unknown topic %q", topic)
	}
	if err == nil && (m.key == "" || len(m.key) > longestKey || strings.ContainsRune(m.key, 0)) {
		err = errors.New("id is missing or not valid")
	}
	return m, err
}

func (m *message) decodeMention() error {
	var in mention
	if err := json.Unmarshal(m.payload, &in); err != nil {
		return err
	}
	kinds := map[string]metadatav1.ReleaseKind{
		"album": metadatav1.ReleaseKind_RELEASE_KIND_ALBUM,
		"track": metadatav1.ReleaseKind_RELEASE_KIND_TRACK,
	}
	kind, known := kinds[in.ReleaseType]
	if !known {
		return fmt.Errorf("unknown release_type %q", in.ReleaseType)
	}
	if !isUsable(in.PublishDate) {
		return errors.New("publish_date is missing or out of range")
	}
	in.ID = cmp.Or(in.ID, m.key)
	m.key, m.mention = in.ID, &in
	m.match = &metadatav1.MatchReleaseRequest{
		Title: in.Name, Artists: in.Artists, Kind: kind, ReferenceDate: api.Date(in.PublishDate.UTC().Format(time.DateOnly)),
	}
	return nil
}

func (m *message) decodeLegacyAlbum() error {
	var in legacyAlbum
	if err := json.Unmarshal(m.payload, &in); err != nil {
		return err
	}
	if in.LegacyID <= 0 {
		return errors.New("legacy_id is missing")
	}
	if !isUsable(in.CreatedAt) || !isUsable(in.UpdatedAt) {
		return errors.New("created_at or updated_at is missing or out of range")
	}
	if in.Score != nil && (*in.Score < 0 || *in.Score > 100) {
		return fmt.Errorf("score %d is not from 0 to 100", *in.Score)
	}
	if in.Score != nil && *in.Score == 0 {
		in.Score = nil
	}
	var released *date.Date
	if in.ReleaseDate != "" {
		if _, err := time.Parse(time.DateOnly, in.ReleaseDate); err != nil {
			return fmt.Errorf("release_date %q is not a date", in.ReleaseDate)
		}
		released = api.Date(in.ReleaseDate)
	}
	m.key, m.album = strconv.FormatInt(in.LegacyID, 10), &in
	m.match = &metadatav1.MatchReleaseRequest{
		Title: in.Name, Artists: in.Artists, Kind: metadatav1.ReleaseKind_RELEASE_KIND_ALBUM, ReferenceDate: released,
	}
	return nil
}

func isUsable(at time.Time) bool {
	return !at.IsZero() && timestamppb.New(at).CheckValid() == nil
}

func storablePayloads(payload []byte) [][]byte {
	var candidates [][]byte
	if bytes.HasPrefix(bytes.TrimSpace(payload), []byte("{")) && json.Valid(payload) {
		candidates = append(candidates, payload)
	}
	wrapped, _ := json.Marshal(map[string][]byte{"raw_base64": payload})
	return append(candidates, wrapped)
}
