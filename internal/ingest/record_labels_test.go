package ingest

import (
	"slices"
	"testing"

	metadatav1 "github.com/SSinghNet/music-contracts/gen/go/music/metadata/v1"

	"github.com/SSinghNet/music-central/internal/database"
	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/store"
)

const (
	labelID      = "60000000-0000-0000-0000-000000000001"
	otherLabelID = "60000000-0000-0000-0000-000000000002"
)

func (h *harness) label(wantWork bool) {
	h.t.Helper()
	if worked, err := h.LabelOneRelease(h.t.Context()); err != nil || worked != wantWork {
		h.t.Fatalf("label = %v, %v, want %v", worked, err, wantWork)
	}
}

func (h *harness) wantLabels(want ...string) {
	h.t.Helper()
	rows, err := h.queries.ReleaseRecordLabels(h.t.Context(), h.releaseID())
	if err != nil {
		h.t.Fatal(err)
	}
	var names []string
	for _, row := range rows {
		names = append(names, row.Name)
	}
	if !slices.Equal(names, want) {
		h.t.Errorf("record labels = %q, want %q", names, want)
	}
}

func TestAlbumIsSavedWithEachRealRecordLabelOnce(t *testing.T) {
	h := start(t)
	h.metadata.labels = []*metadatav1.Label{
		{Id: labelID, Name: "Creation Records", CatalogNumber: "CRELP 060"},
		{Id: "157afde4-4bf5-4039-8ad2-5a15acc85176", Name: "[no label]"},
		{Id: otherLabelID, Name: "Sire"}, {Id: labelID, Name: "Creation Records", CatalogNumber: "CRECD 060"}, {CatalogNumber: "ONLY A NUMBER"},
	}
	h.consume(TopicReleases, "event-1", scraped(nil))
	h.wantLabels("Creation Records", "Sire")
	h.label(false)
}

func TestTrackGetsTheRecordLabelsOfItsAlbumInTheBackground(t *testing.T) {
	h := start(t)
	h.metadata.answer(trackMatch, nil)
	h.metadata.labels = []*metadatav1.Label{{Id: labelID, Name: "Hyperdub"}}
	h.consume(TopicReleases, "event-1", scraped(map[string]any{"release_type": "track"}))
	h.wantLabels()
	h.label(true)
	h.wantLabels("Hyperdub")
	h.label(false)
	if got := h.metadata.priorities["release"]; !slices.Equal(got, []string{"background"}) {
		t.Errorf("priority = %v", got)
	}
}

func TestRecordLabelFailureWaitsBeforeTheNextTry(t *testing.T) {
	h := start(t)
	h.metadata.answer(trackMatch, nil)
	h.consume(TopicReleases, "event-1", scraped(map[string]any{"release_type": "track"}))
	h.metadata.fetchErr = unavailable
	if _, err := h.LabelOneRelease(t.Context()); err == nil {
		t.Error("the failure was not reported")
	}
	h.label(false)
}

func TestLookupKeepsRecordLabelsCorrectedMeanwhile(t *testing.T) {
	h := start(t)
	h.metadata.answer(trackMatch, nil)
	h.metadata.labels = []*metadatav1.Label{{Id: labelID, Name: "Looked Up"}}
	h.consume(TopicReleases, "event-1", scraped(map[string]any{"release_type": "track"}))
	id := h.releaseID()
	h.metadata.fetching = func() {
		if err := database.InTransaction(t.Context(), h.pool, func(q *db.Queries) error {
			return store.EditRecordLabels(t.Context(), q, id, []store.RecordLabelChoice{{Name: "By Hand"}})
		}); err != nil {
			t.Error(err)
		}
	}
	h.label(true)
	h.wantLabels("By Hand")
	h.label(false)
}
