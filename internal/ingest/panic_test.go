package ingest

import (
	"context"
	"errors"
	"testing"

	metadatav1 "github.com/SSinghNet/music-contracts/gen/go/music/metadata/v1"

	"github.com/SSinghNet/music-central/internal/api"
	"github.com/SSinghNet/music-central/internal/database/db"
)

func (h *harness) panicOn(title string) {
	h.metadata.mu.Lock()
	defer h.metadata.mu.Unlock()
	h.metadata.match = func(_ context.Context, req *metadatav1.MatchReleaseRequest) (*metadatav1.ReleaseMatch, error) {
		if req.GetTitle() == title {
			panic("broken")
		}
		return albumMatch, nil
	}
}

func TestAnItemThatPanicsIsEscalatedLikeAnyOther(t *testing.T) {
	h := start(t)
	h.panicOn("Album")
	h.consume(TopicReleases, "event-1", scraped(nil))
	h.expectPending("retrying", 0, 1)
	for range 3 {
		h.retry()
	}
	if item := h.expectPending("escalated", 3, 4); item.Attempts[3] != "panic: a value of type string" {
		t.Errorf("attempts = %q", item.Attempts)
	}
}

func TestAMessageThatPanicsDoesNotStopTheWorker(t *testing.T) {
	h, k := start(t), startKafka(t)
	h.panicOn("Poison")
	k.publish(TopicReleases, "poison", scraped(map[string]any{"id": "poison", "name": "Poison"}))
	k.publish(TopicReleases, "event-1", scraped(nil))
	k.run(h.Worker)
	eventually(t, "both offsets", func() bool { return k.committed() == 2 })
	h.counts(map[string]int{"new_music": 1, "pending_items": 1})
}

func TestAPanicWhileSavingRollsBack(t *testing.T) {
	h := start(t)
	err := h.inOwnTransaction(t.Context(), func(q *db.Queries) error {
		if err := q.LockUsers(t.Context()); err != nil {
			return err
		}
		panic("broken")
	})
	if !errors.Is(err, api.ErrPanic) || h.pool.Stat().AcquiredConns() != 0 {
		t.Errorf("error = %v, %d connections in use", err, h.pool.Stat().AcquiredConns())
	}
}

func TestPanicsOutsideOfLookupsAreErrors(t *testing.T) {
	broken := &Worker{}
	if err := broken.Consume(t.Context(), TopicReleases, []byte("event-1"), scraped(nil)); !errors.Is(err, api.ErrPanic) {
		t.Errorf("consume: %v", err)
	}
	if broken.step(t.Context(), "retry", broken.RetryOne) {
		t.Error("a step that panicked counts as work done")
	}
}
