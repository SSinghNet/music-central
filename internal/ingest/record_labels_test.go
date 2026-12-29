package ingest

import (
	"slices"
	"testing"

	centralv1 "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	metadatav1 "github.com/SSinghNet/music-contracts/gen/go/music/metadata/v1"
	"github.com/google/uuid"
	"google.golang.org/genproto/googleapis/type/date"
	"google.golang.org/protobuf/proto"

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

func (h *harness) inTransaction(work func(*db.Queries) error) {
	h.t.Helper()
	if err := database.InTransaction(h.t.Context(), h.pool, work); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) labelled(name string) uuid.UUID {
	h.t.Helper()
	id, err := h.queries.RecordLabelNamed(h.t.Context(), name)
	if err != nil {
		h.t.Fatal(name, err)
	}
	return id
}

func (h *harness) lookUpLabels(labels ...*metadatav1.Label) {
	h.t.Helper()
	id := h.releaseID()
	h.inTransaction(func(q *db.Queries) error { return store.SaveRecordLabels(h.t.Context(), q, id, labels) })
}

func (h *harness) describeLabel(wantWork bool) {
	h.t.Helper()
	if worked, err := h.DescribeOneRecordLabel(h.t.Context()); err != nil || worked != wantWork {
		h.t.Fatalf("describe = %v, %v, want %v", worked, err, wantWork)
	}
}

func (h *harness) details(id uuid.UUID) *centralv1.RecordLabelDetails {
	h.t.Helper()
	details, err := store.RecordLabelDetails(h.t.Context(), h.queries, id)
	if err != nil {
		h.t.Fatal(err)
	}
	return details
}

func startWithLabels(t *testing.T, labels ...*metadatav1.Label) *harness {
	t.Helper()
	h := start(t)
	h.metadata.labels = labels
	h.consume(TopicReleases, "event-1", scraped(nil))
	return h
}

func TestLookupKeepsTheNameAnAdminGaveARecordLabel(t *testing.T) {
	warp := &metadatav1.Label{Id: labelID, Name: "Warp Records"}
	h := startWithLabels(t, warp)
	id := h.labelled("Warp Records")
	if _, err := h.queries.RenameRecordLabel(t.Context(), db.RenameRecordLabelParams{ID: id, Name: "Warp"}); err != nil {
		t.Fatal(err)
	}
	h.lookUpLabels(warp)
	h.wantLabels("Warp")
	if h.labelled("warp records") != id {
		t.Error("the name from MusicBrainz no longer finds the label")
	}
	if _, err := h.queries.ResetRecordLabelName(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	h.wantLabels("Warp Records")
	h.lookUpLabels(&metadatav1.Label{Id: labelID, Name: "Warp Recordings"})
	h.wantLabels("Warp Recordings")
}

func TestLookupFindsTheRecordLabelAnotherWasMergedInto(t *testing.T) {
	first, second := &metadatav1.Label{Id: labelID, Name: "Atlantic Records"}, &metadatav1.Label{Id: otherLabelID, Name: "Atlantic"}
	h := startWithLabels(t, first, second)
	from, to := h.labelled("Atlantic Records"), h.labelled("Atlantic")
	h.inTransaction(func(q *db.Queries) error { return store.MergeRecordLabels(t.Context(), q, from, to) })
	h.wantLabels("Atlantic")
	h.lookUpLabels(first)
	h.wantLabels("Atlantic")
	h.lookUpLabels(first, second)
	h.wantLabels("Atlantic")
}

func TestRecordLabelAddedByHandTakesOverTheMusicBrainzID(t *testing.T) {
	fromMusicBrainz := &metadatav1.Label{Id: labelID, Name: "Warp Records"}
	h := startWithLabels(t, fromMusicBrainz)
	id := h.releaseID()
	from := h.labelled("Warp Records")
	h.inTransaction(func(q *db.Queries) error {
		return store.EditRecordLabels(t.Context(), q, id, []store.RecordLabelChoice{{ID: from}, {Name: "Warp"}})
	})
	to := h.labelled("Warp")
	h.inTransaction(func(q *db.Queries) error { return store.MergeRecordLabels(t.Context(), q, from, to) })
	h.lookUpLabels(fromMusicBrainz)
	h.wantLabels("Warp")
	h.metadata.label = &metadatav1.LabelDetails{Country: "GB"}
	h.describeLabel(true)
	if got := h.details(to); got.GetCountry() != "GB" || got.GetMusicbrainzId() != labelID {
		t.Errorf("details = %v", got)
	}
}

func TestRecordLabelDetailsAreLookedUpInTheBackground(t *testing.T) {
	const ownerID = "60000000-0000-0000-0000-000000000003"
	h := startWithLabels(t, &metadatav1.Label{Id: labelID, Name: "Creation"})
	h.metadata.labelErr = unavailable
	if _, err := h.DescribeOneRecordLabel(t.Context()); err == nil {
		t.Error("the failure was not reported")
	}
	h.metadata.labelErr = nil
	h.describeLabel(false)
	h.lookUpLabels(&metadatav1.Label{Id: otherLabelID, Name: "Sire"}, &metadatav1.Label{Id: labelID, Name: "Creation"})
	h.metadata.label = &metadatav1.LabelDetails{
		Name: "Sire", Country: "US", BeginDate: &date.Date{Year: 1966}, EndDate: &date.Date{Year: 1994, Month: 5}, Ended: true,
		Links:   []*metadatav1.Link{{Type: "official site", Url: "https://example.com"}, {Type: "bad", Url: "javascript:alert(1)"}},
		Parents: []*metadatav1.LabelRef{{Id: ownerID, Name: "Warner"}, {Id: labelID, Name: "Creation as Known There"}, {Id: ownerID, Name: "Warner"}},
	}
	h.describeLabel(true)
	h.describeLabel(false)
	creation := h.labelled("Creation")
	want := &centralv1.RecordLabelDetails{
		MusicbrainzId: otherLabelID, Country: "US", BeginDate: &date.Date{Year: 1966}, EndDate: &date.Date{Year: 1994, Month: 5}, Ended: true,
		Links:   []*centralv1.Link{{Type: "official site", Url: "https://example.com"}},
		Parents: []*centralv1.ReleaseRecordLabel{{Name: "Warner"}, {Id: creation.String(), Name: "Creation"}},
	}
	sire := h.labelled("Sire")
	if got := h.details(sire); !proto.Equal(got, want) {
		t.Errorf("details = %v, want %v", got, want)
	}
	if got := h.metadata.priorities["label"]; !slices.Equal(got, []string{"background"}) {
		t.Errorf("priority = %v", got)
	}
	h.inTransaction(func(q *db.Queries) error { return store.MergeRecordLabels(t.Context(), q, creation, sire) })
	if got := h.details(sire).GetParents(); len(got) != 1 || got[0].GetName() != "Warner" {
		t.Errorf("a label is its own parent: %v", got)
	}
}

func TestRecordLabelDescriptionIsTriedAgainWhenWikipediaIsDown(t *testing.T) {
	h := startWithLabels(t, &metadatav1.Label{Id: labelID, Name: "Sub Pop"})
	id := h.labelled("Sub Pop")
	h.metadata.label = &metadatav1.LabelDetails{Country: "US", UnavailableSources: []metadatav1.Source{metadatav1.Source_SOURCE_WIKIPEDIA}}
	h.describeLabel(true)
	if got := h.details(id); got.GetCountry() != "US" || got.GetDescription() != nil {
		t.Errorf("details without Wikipedia = %v", got)
	}
	h.describeLabel(false)
	h.makeLabelDetailsDue(id)
	description := &metadatav1.SourcedText{Text: "A label.", SourceUrl: "https://example.com/sub-pop", License: "CC BY-SA 4.0"}
	h.metadata.label = &metadatav1.LabelDetails{Country: "US", Description: description}
	h.describeLabel(true)
	want := &centralv1.SourcedText{Text: "A label.", SourceUrl: "https://example.com/sub-pop", License: "CC BY-SA 4.0"}
	if got := h.details(id).GetDescription(); !proto.Equal(got, want) {
		t.Errorf("description = %v, want %v", got, want)
	}
	h.makeLabelDetailsDue(id)
	h.metadata.label = &metadatav1.LabelDetails{UnavailableSources: []metadatav1.Source{metadatav1.Source_SOURCE_WIKIPEDIA}}
	h.describeLabel(true)
	if got := h.details(id).GetDescription(); !proto.Equal(got, want) {
		t.Errorf("description after a failed lookup = %v", got)
	}
	h.makeLabelDetailsDue(id)
	h.metadata.label = &metadatav1.LabelDetails{}
	h.describeLabel(true)
	h.describeLabel(false)
	if got := h.details(id).GetDescription(); got != nil {
		t.Errorf("description after it was removed = %v", got)
	}
}

func (h *harness) makeLabelDetailsDue(id uuid.UUID) {
	h.t.Helper()
	musicBrainzID := uuid.MustParse(labelID)
	if err := h.queries.GiveRecordLabelMusicBrainzID(h.t.Context(), db.GiveRecordLabelMusicBrainzIDParams{ID: id, MusicbrainzID: &musicBrainzID, MusicbrainzName: "Sub Pop"}); err != nil {
		h.t.Fatal(err)
	}
}

func TestDetailsOfARecordLabelMergedMeanwhileAreDropped(t *testing.T) {
	h := startWithLabels(t, &metadatav1.Label{Id: labelID, Name: "Warp Records"})
	id, from := h.releaseID(), h.labelled("Warp Records")
	h.inTransaction(func(q *db.Queries) error {
		return store.EditRecordLabels(t.Context(), q, id, []store.RecordLabelChoice{{ID: from}, {Name: "Warp"}})
	})
	to := h.labelled("Warp")
	h.metadata.label = &metadatav1.LabelDetails{Country: "GB", Links: []*metadatav1.Link{{Type: "official site", Url: "https://example.com"}}}
	h.metadata.fetching = func() {
		h.metadata.fetching = nil
		h.inTransaction(func(q *db.Queries) error { return store.MergeRecordLabels(t.Context(), q, from, to) })
	}
	h.describeLabel(true)
	if got := h.details(from); got.GetCountry() != "" || len(got.GetLinks()) != 0 {
		t.Errorf("details = %v", got)
	}
	h.describeLabel(true)
	if got := h.details(to); got.GetCountry() != "GB" {
		t.Errorf("details = %v", got)
	}
}
