package ingest

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	metadatav1 "github.com/SSinghNet/music-contracts/gen/go/music/metadata/v1"
	"github.com/jackc/pgx/v5/pgconn"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/SSinghNet/music-central/internal/database"
	"github.com/SSinghNet/music-central/internal/database/databasetest"
)

func (h *harness) expectPending(status string, retries int32, attempts int) databasetest.PendingItem {
	h.t.Helper()
	item := h.pendingItem()
	if item.Status != status || item.RetryCount != retries || len(item.Attempts) != attempts {
		h.t.Fatalf("pending item = %+v, want %s with %d retries and %d attempts", item, status, retries, attempts)
	}
	return item
}

func TestOutageDoesNotUseUpRetries(t *testing.T) {
	for _, code := range []codes.Code{codes.Unavailable, codes.DeadlineExceeded} {
		t.Run(code.String(), func(t *testing.T) {
			h := start(t)
			h.metadata.answer(nil, status.Error(code, "down"))
			h.consume(TopicReleases, "event-1", scraped(nil))
			for range 5 {
				h.retry()
			}
			h.expectPending("retrying", 0, 1)

			h.metadata.answer(nil, status.Error(code, "still down"))
			h.retry()
			h.retry()
			h.expectPending("retrying", 0, 2)

			h.metadata.answer(nil, nil)
			h.retry()
			h.expectPending("retrying", 1, 3)
			h.metadata.answer(nil, status.Error(code, "down"))
			h.retry()
			h.retry()
			h.expectPending("retrying", 1, 4)
			h.metadata.answer(nil, nil)
			h.retry()
			h.retry()
			h.expectPending("escalated", 3, 6)
		})
	}
}

func TestAMessageOverTheSizeLimitUsesUpRetries(t *testing.T) {
	h := start(t)
	h.metadata.answer(nil, status.Error(codes.ResourceExhausted, "received message larger than max"))
	h.consume(TopicReleases, "event-1", scraped(nil))
	for range 3 {
		h.retry()
	}
	h.expectPending("escalated", 3, 4)
}

func TestOutageAfterTheMatchDoesNotUseUpRetries(t *testing.T) {
	h := start(t)
	h.metadata.fetchErr = unavailable
	h.consume(TopicReleases, "event-1", scraped(nil))
	for range 5 {
		h.retry()
	}
	h.expectPending("retrying", 0, 1)
	h.metadata.fetchErr = nil
	h.retry()
	h.expectPending("resolved", 0, 1)
}

func TestDatabaseOutageDoesNotUseUpRetries(t *testing.T) {
	for _, code := range []string{"08006", "57P01", "57P02", "57P03", "53300", "53100", "40001", "40P01"} {
		t.Run(code, func(t *testing.T) {
			h := start(t)
			repair := databasetest.FailReleases(t, h.pool, code)
			h.consume(TopicReleases, "event-1", scraped(nil))
			for range 5 {
				h.retry()
			}
			h.expectPending("retrying", 0, 1)
			repair()
			h.retry()
			h.expectPending("resolved", 0, 1)
		})
	}
}

func TestALostDatabaseConnectionDoesNotUseUpRetries(t *testing.T) {
	h := start(t)
	h.metadata.answer(nil, unavailable)
	h.consume(TopicReleases, "event-1", scraped(nil))
	h.metadata.answer(albumMatch, nil)
	pool, repair := openThroughProxy(t, h.pool, "-- name: InsertAlbum ")
	h.Worker = NewWorker(pool, h.metadata, h.completer, fast)
	for range 4 {
		h.retry()
	}
	if item := h.expectPending("retrying", 0, 2); item.Attempts[1] != "unexpected EOF" {
		t.Errorf("attempts = %q", item.Attempts)
	}
	repair()
	h.retry()
	h.expectPending("resolved", 0, 2)
}

func openThroughProxy(t *testing.T, direct *database.Pool, breaksAt string) (pool *database.Pool, repair func()) {
	t.Helper()
	address, err := url.Parse(direct.Config().ConnString())
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	target := address.Host
	var repaired atomic.Bool
	go func() {
		for {
			client, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer client.Close()
				server, err := net.Dial("tcp", target)
				if err != nil {
					return
				}
				defer server.Close()
				go io.Copy(client, server)
				buffer := make([]byte, 1<<16)
				for {
					read, err := client.Read(buffer)
					if err != nil || !repaired.Load() && bytes.Contains(buffer[:read], []byte(breaksAt)) {
						return
					}
					if _, err := server.Write(buffer[:read]); err != nil {
						return
					}
				}
			}()
		}
	}()
	address.Host = listener.Addr().String()
	pool, err = database.Open(t.Context(), address.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool, func() { repaired.Store(true) }
}

func TestConnectionErrorsOfOtherSourcesUseUpRetries(t *testing.T) {
	for name, cause := range map[string]error{"EOF": io.ErrUnexpectedEOF, "network": &net.OpError{Op: "read", Err: errors.New("connection reset")}} {
		t.Run(name, func(t *testing.T) {
			h := start(t)
			h.metadata.answer(nil, cause)
			h.consume(TopicReleases, "event-1", scraped(nil))
			for range 3 {
				h.retry()
			}
			h.expectPending("escalated", 3, 4)
		})
	}
}

func TestOtherDatabaseErrorsUseUpRetries(t *testing.T) {
	for _, code := range []string{"57014", "23514", "42P01"} {
		t.Run(code, func(t *testing.T) {
			h := start(t)
			databasetest.FailReleases(t, h.pool, code)
			h.consume(TopicReleases, "event-1", scraped(nil))
			for range 3 {
				h.retry()
			}
			h.expectPending("escalated", 3, 4)
		})
	}
}

func TestAnUnreachableDatabaseIsAnOutage(t *testing.T) {
	_, err := pgconn.Connect(t.Context(), "postgres://127.0.0.1:1/music?sslmode=disable&connect_timeout=1")
	if err == nil || !isDatabaseOutage(fromDatabase(fmt.Errorf("save: %w", err))) {
		t.Errorf("not an outage: %v", err)
	}
}

func TestItemIsDueAgainAfterTheNormalDelayInAnOutage(t *testing.T) {
	h := start(t)
	h.metadata.answer(nil, unavailable)
	h.consume(TopicReleases, "event-1", scraped(nil))
	h.timing.Retry = time.Hour
	before := time.Now()
	h.retry()
	if worked, err := h.RetryOne(t.Context()); worked || err != nil {
		t.Errorf("retried early: %v, %v", worked, err)
	}
	row, err := h.queries.AdminGetPendingItem(t.Context(), h.pendingItem().ID)
	if err != nil {
		t.Fatal(err)
	}
	if wait := row.NextRetryAt.Sub(before); wait < 59*time.Minute || wait > 61*time.Minute {
		t.Errorf("due again after %s", wait)
	}
}

func TestEscalatedItemRetriedByHandGetsFreshTriesAndSurvivesAnOutage(t *testing.T) {
	h := start(t)
	h.metadata.answer(nil, nil)
	h.consume(TopicReleases, "event-1", scraped(nil))
	for range 3 {
		h.retry()
	}
	item := h.expectPending("escalated", 3, 4)
	if err := h.queries.AdminRetryPendingItem(t.Context(), item.ID); err != nil {
		t.Fatal(err)
	}
	h.metadata.answer(nil, unavailable)
	for range 5 {
		h.retry()
	}
	h.expectPending("retrying", 0, 5)
	h.metadata.answer(nil, nil)
	h.retry()
	h.retry()
	h.expectPending("retrying", 2, 7)
	h.metadata.answer(albumMatch, nil)
	h.retry()
	h.expectPending("resolved", 2, 7)
	h.counts(map[string]int{"new_music": 1})
}

func (h *harness) parkDuringOutage(items int) {
	h.t.Helper()
	h.metadata.answer(nil, unavailable)
	for i := range items {
		id := fmt.Sprintf("parked-%d", i)
		h.consume(TopicReleases, id, scraped(map[string]any{"id": id}))
	}
}

func TestEverythingImportsWhenTheSourceRecovers(t *testing.T) {
	h, k := start(t), startKafka(t)
	const items = 40
	h.parkDuringOutage(items)
	lookups := h.metadata.matchCount()
	k.run(h.Worker)
	eventuallyWithin(t, 2*time.Minute, "each item to be retried several times", func() bool { return h.metadata.matchCount() > lookups+6*items })
	h.counts(map[string]int{"new_music": 0, "pending_attempts": items})
	h.metadata.answer(albumMatch, nil)
	eventuallyWithin(t, 2*time.Minute, "every item", func() bool { return databasetest.Count(t, h.pool, "new_music") == items })
	for _, item := range databasetest.PendingItems(t, h.pool) {
		if item.Status != "resolved" || item.RetryCount != 0 {
			t.Errorf("pending item = %+v", item)
		}
	}
}

func TestDueItemsInAnOutageHoldUpNothingElse(t *testing.T) {
	h, k := start(t), startKafka(t)
	h.consume(TopicReleases, "credited", scraped(map[string]any{"id": "credited"}))
	const items = 200
	h.parkDuringOutage(items)
	var retries, retriesBeforeNew atomic.Int32
	h.metadata.mu.Lock()
	h.metadata.match = func(ctx context.Context, req *metadatav1.MatchReleaseRequest) (*metadatav1.ReleaseMatch, error) {
		if req.GetTitle() == "Newcomer" {
			retriesBeforeNew.CompareAndSwap(0, retries.Load())
			return nil, unavailable
		}
		retries.Add(1)
		select {
		case <-ctx.Done():
		case <-time.After(30 * time.Millisecond):
		}
		return nil, unavailable
	}
	h.metadata.mu.Unlock()
	k.publish(TopicScrapeJobs, "warm-up", scrapeJobMessage(map[string]any{"job_id": "warm-up"}))
	stop := k.run(h.Worker)
	eventually(t, "the consumers", func() bool { return k.committed() == 1 && retries.Load() > 5 })
	eventually(t, "the artist", func() bool {
		h.metadata.mu.Lock()
		defer h.metadata.mu.Unlock()
		return len(h.metadata.artists) == 1
	})
	published := retries.Load()
	k.publish(TopicReleases, "new", scraped(map[string]any{"id": "new", "name": "Newcomer"}))
	eventually(t, "the new message", func() bool { return retriesBeforeNew.Load() > 0 })
	if waited := retriesBeforeNew.Load() - published; waited > items/2 {
		t.Errorf("the new message waited for %d retries", waited)
	}
	stop()
}

func TestALongOutageDoesNotFillTheAttempts(t *testing.T) {
	h := start(t)
	h.metadata.answer(nil, unavailable)
	h.consume(TopicReleases, "event-1", scraped(nil))
	for i := range keptAttempts + 5 {
		h.metadata.answer(nil, status.Error(codes.Unavailable, fmt.Sprintf("down %d", i)))
		h.retry()
	}
	item := h.expectPending("retrying", 0, keptAttempts)
	if last := item.Attempts[keptAttempts-1]; last != fmt.Sprintf("down %d", keptAttempts+4) {
		t.Errorf("newest attempt = %q", last)
	}
}
