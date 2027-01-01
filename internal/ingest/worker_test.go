package ingest

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	metadatav1 "github.com/SSinghNet/music-contracts/gen/go/music/metadata/v1"
	"github.com/twmb/franz-go/pkg/kfake"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"

	"github.com/SSinghNet/music-central/internal/database/databasetest"
)

type kafka struct {
	*kfake.Cluster
	t      *testing.T
	client *kgo.Client
}

func startKafka(t *testing.T) *kafka { return startKafkaWith(t, topics...) }

func startKafkaWith(t *testing.T, seeded ...string) *kafka {
	t.Helper()
	cluster, err := kfake.NewCluster(kfake.NumBrokers(1), kfake.SeedTopics(2, seeded...))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cluster.Close)
	client, err := kgo.NewClient(kgo.SeedBrokers(cluster.ListenAddrs()...))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	return &kafka{Cluster: cluster, t: t, client: client}
}

func (k *kafka) publish(topic, key string, value []byte) {
	k.t.Helper()
	if err := k.client.ProduceSync(k.t.Context(), &kgo.Record{Topic: topic, Key: []byte(key), Value: value}).FirstErr(); err != nil {
		k.t.Fatal(err)
	}
}

func (k *kafka) committed() int64 {
	k.t.Helper()
	req := kmsg.NewPtrOffsetFetchRequest()
	req.Group = consumerGroup
	group := kmsg.NewOffsetFetchRequestGroup()
	group.Group = consumerGroup
	req.Groups = append(req.Groups, group)
	resp, err := req.RequestWith(k.t.Context(), k.client)
	if err != nil {
		k.t.Fatal(err)
	}
	var total int64
	for _, group := range resp.Groups {
		for _, topic := range group.Topics {
			for _, partition := range topic.Partitions {
				total += max(partition.Offset, 0)
			}
		}
	}
	return total
}

func (k *kafka) run(worker *Worker) (stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		if err := worker.Run(ctx, k.ListenAddrs()); err != nil {
			k.t.Error(err)
		}
	}()
	stop = sync.OnceFunc(func() {
		cancel()
		select {
		case <-stopped:
		case <-time.After(5 * time.Second):
			k.t.Error("the worker did not stop")
		}
	})
	k.t.Cleanup(stop)
	return stop
}

func eventually(t *testing.T, what string, done func() bool) {
	t.Helper()
	eventuallyWithin(t, 20*time.Second, what, done)
}

func eventuallyWithin(t *testing.T, limit time.Duration, what string, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(limit)
	for !done() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestWorkerConsumesBothTopicsAndGetsPastMalformedMessages(t *testing.T) {
	h, k := start(t), startKafka(t)
	k.publish(TopicReleases, "event-1", []byte("{oops"))
	k.publish(TopicReleases, "event-1", scraped(nil))
	k.publish(TopicLegacyAlbums, "412", legacy(nil))
	k.run(h.Worker)
	eventually(t, "the offsets", func() bool { return k.committed() == 3 })
	eventually(t, "the artist", func() bool {
		h.metadata.mu.Lock()
		defer h.metadata.mu.Unlock()
		return len(h.metadata.artists) == 1
	})
	h.counts(map[string]int{"new_music": 1, "legacy_albums": 1, "reviews": 1, "pending_items": 1})
}

func TestWorkerRetriesItemsLeftByAnEarlierOne(t *testing.T) {
	h, k := start(t), startKafka(t)
	h.metadata.answer(nil, unavailable)
	h.consume(TopicReleases, "event-1", scraped(nil))
	h.metadata.answer(albumMatch, nil)
	k.run(NewWorker(h.pool, h.metadata, h.completer, fast))
	eventually(t, "the retry", func() bool { return databasetest.Count(t, h.pool, "new_music") == 1 })
}

func TestCrashBetweenDatabaseCommitAndOffsetCommit(t *testing.T) {
	h, k := start(t), startKafka(t)
	var refused atomic.Int32
	var refuse atomic.Bool
	refuse.Store(true)
	k.ControlKey(int16(kmsg.OffsetCommit), func(req kmsg.Request) (kmsg.Response, error, bool) {
		k.KeepControl()
		if !refuse.Load() {
			return nil, nil, false
		}
		refused.Add(1)
		return nil, errors.New("connection lost"), true
	})
	k.publish(TopicReleases, "event-1", scraped(nil))
	k.publish(TopicLegacyAlbums, "412", legacy(nil))
	stop := k.run(h.Worker)
	eventually(t, "both transactions", func() bool {
		return refused.Load() > 0 && databasetest.Count(t, h.pool, "new_music") == 1 && databasetest.Count(t, h.pool, "legacy_albums") == 1
	})
	stop()
	if got := k.committed(); got != 0 {
		t.Fatalf("committed = %d", got)
	}
	before := databasetest.Snapshot(t, h.pool, importTables...)

	refuse.Store(false)
	k.run(NewWorker(h.pool, h.metadata, h.completer, fast))
	eventually(t, "the redelivery", func() bool { return k.committed() == 2 })
	after := databasetest.Snapshot(t, h.pool, importTables...)
	for table := range before {
		if table != "artists" && before[table] != after[table] {
			t.Errorf("%s changed from %s to %s", table, before[table], after[table])
		}
	}
}

func TestAFailedOffsetCommitIsTriedAgain(t *testing.T) {
	h, k := start(t), startKafka(t)
	var refused atomic.Int32
	var refuse atomic.Bool
	refuse.Store(true)
	k.ControlKey(int16(kmsg.OffsetCommit), func(req kmsg.Request) (kmsg.Response, error, bool) {
		k.KeepControl()
		if !refuse.Load() {
			return nil, nil, false
		}
		refused.Add(1)
		return nil, errors.New("connection lost"), true
	})
	k.publish(TopicReleases, "event-1", scraped(nil))
	k.publish(TopicLegacyAlbums, "412", legacy(nil))
	k.run(h.Worker)
	eventually(t, "both transactions", func() bool {
		return refused.Load() > 1 && databasetest.Count(t, h.pool, "new_music") == 1 && databasetest.Count(t, h.pool, "legacy_albums") == 1
	})
	refuse.Store(false)
	eventually(t, "the offsets", func() bool { return k.committed() == 2 })
	h.counts(map[string]int{"new_music": 1, "legacy_albums": 1, "pending_items": 0})
}

func TestRefusedOffsetCommitsDoNotHoldUpOtherWork(t *testing.T) {
	h, k := start(t), startKafka(t)
	h.timing.Idle = 2 * time.Second
	h.parkDuringOutage(1)
	k.ControlKey(int16(kmsg.OffsetCommit), func(kmsg.Request) (kmsg.Response, error, bool) {
		k.KeepControl()
		return nil, errors.New("connection lost"), true
	})
	k.publish(TopicReleases, "event-1", scraped(nil))
	k.publish(TopicLegacyAlbums, "412", legacy(nil))
	k.publish(TopicScrapeJobs, "job-1", scrapeJobMessage(nil))
	k.run(h.Worker)
	eventuallyWithin(t, time.Minute, "every message", func() bool {
		return databasetest.Count(t, h.pool, "pending_items") == 3 && databasetest.Count(t, h.pool, "scrape_jobs") == 1
	})
	lookups := h.metadata.matchCount()
	eventually(t, "other work", func() bool { return h.metadata.matchCount() > lookups+40 })
}

func TestShutdownAbandonsTheCurrentMessage(t *testing.T) {
	h, k := start(t), startKafka(t)
	started := make(chan struct{})
	var once sync.Once
	h.metadata.match = func(ctx context.Context, _ *metadatav1.MatchReleaseRequest) (*metadatav1.ReleaseMatch, error) {
		once.Do(func() { close(started) })
		<-ctx.Done()
		return nil, ctx.Err()
	}
	k.publish(TopicReleases, "event-1", scraped(nil))
	stop := k.run(h.Worker)
	<-started
	stop()
	h.counts(map[string]int{"pending_items": 0, "new_music": 0})
	if got := k.committed(); got != 0 {
		t.Fatalf("committed = %d", got)
	}
	h.metadata.answer(albumMatch, nil)
	k.run(NewWorker(h.pool, h.metadata, h.completer, fast))
	eventually(t, "the redelivery", func() bool { return databasetest.Count(t, h.pool, "new_music") == 1 })
}

func TestTwoInstancesShareTheTopics(t *testing.T) {
	h, k := start(t), startKafka(t)
	const messages = 20
	for i := range messages {
		id := fmt.Sprintf("event-%d", i)
		k.publish(TopicReleases, id, scraped(map[string]any{"id": id}))
	}
	k.run(h.Worker)
	k.run(NewWorker(h.pool, h.metadata, h.completer, fast))
	eventually(t, "every message", func() bool { return k.committed() == messages })
	h.counts(map[string]int{"releases": 1, "new_music": messages, "pending_items": 0})
}

func TestDatabaseFailureDoesNotSkipAMessage(t *testing.T) {
	h := start(t)
	h.pool.Close()
	if err := h.Consume(t.Context(), TopicReleases, []byte("event-1"), scraped(nil)); err == nil {
		t.Error("a message that could not be stored was reported as done")
	}
	if err := h.Consume(t.Context(), TopicReleases, []byte("event-1"), []byte("{oops")); err == nil {
		t.Error("a malformed message that could not be stored was reported as done")
	}
}

func TestLagCountsWaitingMessages(t *testing.T) {
	h, k := start(t), startKafka(t)
	lag, err := NewLag(k.ListenAddrs())
	if err != nil {
		t.Fatal(err)
	}
	defer lag.Close()
	check := func(releases, legacyAlbums, scrapeJobs int64) {
		t.Helper()
		got, err := lag.Lag(t.Context())
		if err != nil || len(got) != 3 || got[2].GetTopic() != TopicScrapeJobs || got[2].GetMessages() != scrapeJobs || got[0].GetTopic() != TopicReleases || got[0].GetMessages() != releases ||
			got[1].GetTopic() != TopicLegacyAlbums || got[1].GetMessages() != legacyAlbums {
			t.Fatalf("lag = %v, %v, want %d, %d and %d", got, err, releases, legacyAlbums, scrapeJobs)
		}
	}
	k.publish(TopicReleases, "event-1", scraped(nil))
	k.publish(TopicReleases, "event-2", scraped(map[string]any{"id": "event-2"}))
	k.publish(TopicLegacyAlbums, "412", legacy(nil))
	k.publish(TopicScrapeJobs, "job-1", scrapeJobMessage(nil))
	check(2, 1, 1)
	stop := k.run(h.Worker)
	eventually(t, "all messages are committed", func() bool { return k.committed() == 4 })
	stop()
	check(0, 0, 0)
	k.publish(TopicReleases, "event-3", scraped(map[string]any{"id": "event-3"}))
	check(1, 0, 0)
}
