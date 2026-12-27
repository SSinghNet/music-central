package ingest

import (
	"context"
	"errors"
	"log"
	"os"
	"time"

	metadatav1 "github.com/SSinghNet/music-contracts/gen/go/music/metadata/v1"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/resolve"
)

const (
	consumerGroup    = "music-central"
	rebalanceTimeout = 2 * time.Minute
	commitTimeout    = 3 * time.Second
	leaveTimeout     = 2 * time.Second
)

type Timing struct {
	Call        time.Duration
	Retry       time.Duration
	Lease       time.Duration
	ArtistRetry time.Duration
	Idle        time.Duration
}

var DefaultTiming = Timing{
	Call:        30 * time.Second,
	Retry:       5 * time.Minute,
	Lease:       3 * time.Minute,
	ArtistRetry: time.Hour,
	Idle:        5 * time.Second,
}

type Worker struct {
	pool      *pgxpool.Pool
	queries   *db.Queries
	metadata  metadatav1.MetadataServiceClient
	resolver  *resolve.Resolver
	completer Completer
	timing    Timing
}

func NewWorker(pool *pgxpool.Pool, metadata metadatav1.MetadataServiceClient, completer Completer, timing Timing) *Worker {
	return &Worker{pool: pool, queries: db.New(pool), metadata: metadata, resolver: resolve.New(metadata), completer: completer, timing: timing}
}

func (w *Worker) Run(ctx context.Context, brokers []string) error {
	client, err := kgo.NewClient(
		kgo.SeedBrokers(brokers...),
		kgo.ConsumerGroup(consumerGroup),
		kgo.ConsumeTopics(TopicReleases, TopicLegacyAlbums),
		kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()),
		kgo.DisableAutoCommit(),
		kgo.BlockRebalanceOnPoll(),
		kgo.RebalanceTimeout(rebalanceTimeout),
		kgo.WithLogger(kgo.BasicLogger(os.Stderr, kgo.LogLevelWarn, nil)),
	)
	if err != nil {
		return err
	}
	defer leave(client)

	busy := false
	for ctx.Err() == nil {
		consumed := w.consumeOne(ctx, client, busy)
		retried := w.step(ctx, "retry", w.RetryOne)
		described := w.step(ctx, "artist details", w.DescribeOneArtist)
		busy = consumed || retried || described
	}
	return nil
}

func (w *Worker) consumeOne(ctx context.Context, client *kgo.Client, busy bool) bool {
	wait := w.timing.Idle
	if busy {
		wait = time.Millisecond
	}
	started := time.Now()
	pollCtx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	fetches := client.PollRecords(pollCtx, 1)
	defer client.AllowRebalance()
	fetches.EachError(func(topic string, partition int32, err error) {
		if pollCtx.Err() == nil || !errors.Is(err, pollCtx.Err()) {
			log.Printf("ingest: poll %s/%d: %v", topic, partition, err)
		}
	})
	records := fetches.Records()
	if len(records) == 0 {
		pause(ctx, wait-time.Since(started))
		return false
	}
	record := records[0]
	for {
		err := w.Consume(ctx, record.Topic, record.Key, record.Value)
		if err == nil {
			break
		}
		if ctx.Err() != nil {
			return false
		}
		log.Printf("ingest: %s/%d at %d, trying again: %v", record.Topic, record.Partition, record.Offset, err)
		pause(ctx, w.timing.Idle)
	}
	commitCtx, cancelCommit := context.WithTimeout(context.WithoutCancel(ctx), commitTimeout)
	defer cancelCommit()
	if err := client.CommitRecords(commitCtx, record); err != nil {
		log.Printf("ingest: commit %s/%d at %d: %v", record.Topic, record.Partition, record.Offset, err)
	}
	return true
}

func (w *Worker) step(ctx context.Context, name string, work func(context.Context) (bool, error)) bool {
	if ctx.Err() != nil {
		return false
	}
	worked, err := work(ctx)
	if err != nil && ctx.Err() == nil {
		log.Printf("ingest: %s: %v", name, err)
	}
	return worked && err == nil
}

func leave(client *kgo.Client) {
	client.AllowRebalance()
	ctx, cancel := context.WithTimeout(context.Background(), leaveTimeout)
	defer cancel()
	if err := client.LeaveGroupContext(ctx); err != nil {
		log.Printf("ingest: leave group: %v", err)
	}
	client.Close()
}

func pause(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}
