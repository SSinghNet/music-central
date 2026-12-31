package ingest

import (
	"context"
	"testing"
	"time"

	metadatav1 "github.com/SSinghNet/music-contracts/gen/go/music/metadata/v1"
	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/SSinghNet/music-central/internal/database/databasetest"
	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/queue"
	"github.com/SSinghNet/music-central/internal/store"
)

var absent = status.Error(codes.NotFound, "not found")

type lookup struct {
	queue   queue.Name
	work    func(*harness) func(context.Context) (bool, error)
	prepare func(*harness)
	fail    func(*harness, error)
}

var lookups = []lookup{
	{
		queue.ArtistDetails, func(h *harness) func(context.Context) (bool, error) { return h.DescribeOneArtist },
		func(*harness) {}, func(h *harness, err error) { h.metadata.artistErr = err },
	},
	{
		queue.ReleaseLabels, func(h *harness) func(context.Context) (bool, error) { return h.LabelOneRelease },
		func(h *harness) { h.metadata.answer(trackMatch, nil) }, func(h *harness, err error) { h.metadata.fetchErr = err },
	},
	{
		queue.LabelDetails, func(h *harness) func(context.Context) (bool, error) { return h.DescribeOneRecordLabel },
		func(h *harness) {
			h.metadata.labels = []*metadatav1.Label{{Id: labelID, Name: "Warp"}}
			h.metadata.label = &metadatav1.LabelDetails{Id: labelID, Name: "Warp"}
		}, func(h *harness, err error) { h.metadata.labelErr = err },
	},
	{
		queue.ReleaseDetails, func(h *harness) func(context.Context) (bool, error) { return h.CompleteOneRelease },
		func(h *harness) { h.metadata.gaps = []metadatav1.Source{metadatav1.Source_SOURCE_WIKIPEDIA} },
		func(h *harness, err error) { h.metadata.gaps, h.metadata.fetchErr = nil, err },
	},
}

func (l lookup) start(t *testing.T) *harness {
	t.Helper()
	h := start(t)
	h.timing.ArtistRetry = 0
	l.prepare(h)
	message := scraped(nil)
	if l.queue == queue.ReleaseLabels {
		message = scraped(map[string]any{"release_type": "track"})
	}
	h.consume(TopicReleases, "event-1", message)
	databasetest.MakeReleaseDetailsDue(h.t, h.pool)
	return h
}

func (h *harness) expectWork(work func(context.Context) (bool, error), wantWork, wantError bool) {
	h.t.Helper()
	if worked, err := work(h.t.Context()); worked != wantWork || (err != nil) != wantError {
		h.t.Fatalf("worked = %v, %v, want %v and error %v", worked, err, wantWork, wantError)
	}
}

func (h *harness) retryFailures(name queue.Name) int64 {
	h.t.Helper()
	var retried int64
	h.inTransaction(func(q *db.Queries) (err error) {
		retried, err = queue.Retry(h.t.Context(), q, name, nil, true)
		return err
	})
	return retried
}

func TestLookupsStopOnlyAfterAPermanentAnswer(t *testing.T) {
	for _, lookup := range lookups {
		t.Run(string(lookup.queue), func(t *testing.T) {
			h := lookup.start(t)
			work := lookup.work(h)
			for _, temporary := range []error{unavailable, status.Error(codes.Internal, "rejected")} {
				lookup.fail(h, temporary)
				h.expectWork(work, true, true)
				h.counts(map[string]int{"queue_failures": 0})
			}

			lookup.fail(h, absent)
			h.expectWork(work, true, true)
			h.expectWork(work, false, false)
			if got := databasetest.QueueFailures(t, h.pool); len(got) != 1 || got[string(lookup.queue)] != "not found" {
				t.Errorf("failures = %v", got)
			}

			if retried := h.retryFailures(lookup.queue); retried != 1 {
				t.Errorf("retried = %d", retried)
			}
			h.counts(map[string]int{"queue_failures": 0})
			lookup.fail(h, nil)
			h.expectWork(work, true, false)
			h.expectWork(work, false, false)
			h.counts(map[string]int{"queue_failures": 0})
		})
	}
}

func TestLookupsLeftByACrashAreDoneAgain(t *testing.T) {
	for _, lookup := range lookups {
		t.Run(string(lookup.queue), func(t *testing.T) {
			h := lookup.start(t)
			crashed, crash := context.WithCancel(t.Context())
			h.metadata.fetching = crash
			lookup.fail(h, nil)
			if lookup.queue == queue.ArtistDetails {
				crash()
				if _, err := h.queries.ClaimArtistWithoutDetails(t.Context(), 0); err != nil {
					t.Fatal(err)
				}
			} else if worked, err := lookup.work(h)(crashed); !worked || err == nil {
				t.Fatalf("crash = %v, %v", worked, err)
			}
			h.metadata.fetching = nil
			h.counts(map[string]int{"queue_failures": 0})
			h.expectWork(lookup.work(h), true, false)
			h.expectWork(lookup.work(h), false, false)
		})
	}
}

func TestALookupThatLostItsClaimLeavesNoFailure(t *testing.T) {
	h := lookups[1].start(t)
	id := h.releaseID()
	h.metadata.fetching = func() {
		h.inTransaction(func(q *db.Queries) error {
			return store.EditRecordLabels(t.Context(), q, id, []store.RecordLabelChoice{{Name: "By Hand"}})
		})
	}
	h.metadata.fetchErr = absent
	h.expectWork(h.LabelOneRelease, true, true)
	h.counts(map[string]int{"queue_failures": 0})
	h.wantLabels("By Hand")
}

func TestAnAdminsChangeClearsTheFailure(t *testing.T) {
	h := lookups[1].start(t)
	h.metadata.fetchErr = absent
	h.expectWork(h.LabelOneRelease, true, true)
	h.counts(map[string]int{"queue_failures": 1})
	id := h.releaseID()
	h.inTransaction(func(q *db.Queries) error {
		return store.EditRecordLabels(t.Context(), q, id, []store.RecordLabelChoice{{Name: "By Hand"}})
	})
	h.counts(map[string]int{"queue_failures": 0})
}

func TestADeletedReleaseTakesItsFailureAlong(t *testing.T) {
	h := lookups[3].start(t)
	h.metadata.fetchErr = absent
	h.expectWork(h.CompleteOneRelease, true, true)
	h.counts(map[string]int{"queue_failures": 1})
	databasetest.DeleteReleases(t, h.pool)
	h.counts(map[string]int{"queue_failures": 0})
}

func startIncomplete(t *testing.T) *harness {
	t.Helper()
	h := start(t)
	h.timing.ArtistRetry = 0
	h.metadata.gaps = []metadatav1.Source{metadatav1.Source_SOURCE_WIKIPEDIA, metadatav1.Source_SOURCE_LISTENBRAINZ}
	h.consume(TopicReleases, "event-1", scraped(nil))
	databasetest.MakeReleaseDetailsDue(h.t, h.pool)
	return h
}

func TestAnIncompleteAlbumIsFilledInWhenItsSourcesAreBack(t *testing.T) {
	h := startIncomplete(t)
	h.expectWork(h.CompleteOneRelease, true, false)
	if release := h.release(); release.DescriptionText != "" || release.ListenCount != 0 {
		t.Errorf("release = %+v", release)
	}
	h.metadata.gaps = []metadatav1.Source{metadatav1.Source_SOURCE_WIKIPEDIA}
	h.expectWork(h.CompleteOneRelease, true, false)
	if release := h.release(); release.DescriptionText != "" || release.ListenCount != 50 || release.ListenerCount != 5 {
		t.Errorf("release = %+v", release)
	}
	h.metadata.gaps = nil
	h.expectWork(h.CompleteOneRelease, true, false)
	if release := h.release(); release.DescriptionText != "An album." || release.DescriptionLicense == "" {
		t.Errorf("release = %+v", release)
	}
	h.expectWork(h.CompleteOneRelease, false, false)
	if got := h.metadata.priorities["release"]; len(got) != 1 || got[0] != "background" {
		t.Errorf("priority = %v", got)
	}
}

func TestAnIncompleteAlbumWaitsAnHourForItsFirstTry(t *testing.T) {
	h := start(t)
	h.metadata.gaps = []metadatav1.Source{metadatav1.Source_SOURCE_WIKIPEDIA}
	before := time.Now()
	h.consume(TopicReleases, "event-1", scraped(nil))
	h.expectWork(h.CompleteOneRelease, false, false)
	for _, row := range h.queues() {
		if row.Queue != string(queue.ReleaseDetails) {
			continue
		}
		if wait := row.NextRetryAt.Sub(before); row.Retrying != 1 || wait < 59*time.Minute || wait > 61*time.Minute {
			t.Errorf("%d albums wait, the first for %s", row.Retrying, wait)
		}
		return
	}
	t.Error("no queue of release details")
}

func (h *harness) queues() []db.BackgroundQueuesRow {
	h.t.Helper()
	rows, err := h.queries.BackgroundQueues(h.t.Context())
	if err != nil {
		h.t.Fatal(err)
	}
	return rows
}

func TestCompletingAnAlbumLeavesEverythingElseAlone(t *testing.T) {
	h := startIncomplete(t)
	id, byHand := h.releaseID(), "By hand"
	h.metadata.gaps = nil
	h.metadata.fetching = func() {
		h.inTransaction(func(q *db.Queries) error {
			if err := q.UpdateReleaseFields(t.Context(), db.UpdateReleaseFieldsParams{ID: id, Title: &byHand, DescriptionText: &byHand}); err != nil {
				return err
			}
			return store.FieldsNoLongerMissing(t.Context(), q, id, []string{"description"})
		})
	}
	h.expectWork(h.CompleteOneRelease, true, false)
	h.metadata.fetching = nil
	if release := h.release(); release.Title != byHand || release.DescriptionText != byHand || release.ListenCount != 50 {
		t.Errorf("release = %+v", release)
	}
	h.expectWork(h.CompleteOneRelease, false, false)
}

func TestACompleteAlbumIsNotQueued(t *testing.T) {
	h := start(t)
	h.consume(TopicReleases, "event-1", scraped(nil))
	h.expectWork(h.CompleteOneRelease, false, false)
}

func startWithTwoLabels(t *testing.T) (h *harness, from, to uuid.UUID) {
	t.Helper()
	h = startWithLabels(t, &metadatav1.Label{Id: labelID, Name: "Creation"}, &metadatav1.Label{Id: otherLabelID, Name: "Sire"})
	h.metadata.labelErr = absent
	return h, h.labelled("Creation"), h.labelled("Sire")
}

func TestALabelMergedDuringItsLookupLeavesNoFailure(t *testing.T) {
	h, creation, sire := startWithTwoLabels(t)
	h.metadata.fetching = func() {
		from, to := creation, sire
		if h.metadata.labelIDs[0] == otherLabelID {
			from, to = sire, creation
		}
		h.inTransaction(func(q *db.Queries) error { return store.MergeRecordLabels(t.Context(), q, from, to) })
	}
	h.expectWork(h.DescribeOneRecordLabel, true, true)
	h.counts(map[string]int{"queue_failures": 0})
}

func TestMergingALabelClearsOnlyItsOwnFailure(t *testing.T) {
	h, creation, sire := startWithTwoLabels(t)
	h.expectWork(h.DescribeOneRecordLabel, true, true)
	h.expectWork(h.DescribeOneRecordLabel, true, true)
	h.counts(map[string]int{"queue_failures": 2})
	h.inTransaction(func(q *db.Queries) error { return store.MergeRecordLabels(t.Context(), q, creation, sire) })
	left, err := h.queries.ListQueueFailures(t.Context(), db.ListQueueFailuresParams{Queue: string(queue.LabelDetails), RowLimit: 10})
	if err != nil || len(left) != 1 || left[0].ItemID != sire {
		t.Errorf("left = %+v, %v, want only %s", left, err, sire)
	}
	h.counts(map[string]int{"queue_failures": 1})
}

func TestAnAlbumThatStaysIncompleteIsTriedLessOften(t *testing.T) {
	h := startIncomplete(t)
	for range 5 {
		h.expectWork(h.CompleteOneRelease, true, false)
	}
	h.expectWork(h.CompleteOneRelease, false, false)
}

func TestARetryOfAnAlbumStartsWithFrequentTriesAgain(t *testing.T) {
	h := startIncomplete(t)
	for range 4 {
		h.expectWork(h.CompleteOneRelease, true, false)
	}
	h.metadata.fetchErr = absent
	h.expectWork(h.CompleteOneRelease, true, true)
	h.metadata.fetchErr = nil
	if retried := h.retryFailures(queue.ReleaseDetails); retried != 1 {
		t.Errorf("retried = %d", retried)
	}
	for range 5 {
		h.expectWork(h.CompleteOneRelease, true, false)
	}
}

func TestAnAnswerWithAnotherEditionIsPermanent(t *testing.T) {
	h := start(t)
	h.timing.ArtistRetry = 0
	h.metadata.gaps = []metadatav1.Source{metadatav1.Source_SOURCE_WIKIPEDIA}
	h.metadata.answer(&metadatav1.ReleaseMatch{Release: albumMatch.Release, EditionId: editionID, EditionNote: "Deluxe Edition"}, nil)
	h.consume(TopicReleases, "event-1", scraped(nil))
	databasetest.MakeReleaseDetailsDue(h.t, h.pool)
	h.metadata.edition = labelID
	h.expectWork(h.CompleteOneRelease, true, true)
	if got := databasetest.QueueFailures(t, h.pool)[string(queue.ReleaseDetails)]; got == "" {
		t.Error("the mismatch is not a failure")
	}
	h.expectWork(h.CompleteOneRelease, false, false)
}
