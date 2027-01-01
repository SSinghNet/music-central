package ingest

import (
	"context"
	"errors"
	"log"
	"os"
	"sync"
	"time"

	metadatav1 "github.com/SSinghNet/music-contracts/gen/go/music/metadata/v1"
	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/SSinghNet/music-central/internal/api"
	"github.com/SSinghNet/music-central/internal/database"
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
	LateRetry   time.Duration
	Idle        time.Duration
}

var DefaultTiming = Timing{
	Call:        30 * time.Second,
	Retry:       5 * time.Minute,
	Lease:       3 * time.Minute,
	ArtistRetry: time.Hour,
	LateRetry:   24 * time.Hour,
	Idle:        5 * time.Second,
}

type Worker struct {
	pool      *database.Pool
	queries   *db.Queries
	metadata  metadatav1.MetadataServiceClient
	resolver  *resolve.Resolver
	completer Completer
	timing    Timing
	decode    func(topic, key string, payload []byte) (*message, error)
}

func NewWorker(pool *database.Pool, metadata metadatav1.MetadataServiceClient, completer Completer, timing Timing) *Worker {
	return &Worker{pool: pool, queries: db.New(pool), metadata: metadata, resolver: resolve.New(metadata), completer: completer, timing: timing, decode: decode}
}

func (w *Worker) Run(ctx context.Context, brokers []string) error {
	var clients []*kgo.Client
	defer func() { leave(clients) }()
	for _, topic := range topics {
		client, err := newConsumer(brokers, topic)
		if err != nil {
			return err
		}
		clients = append(clients, client)
	}

	busy := false
	turn, lastTurn := 0, time.Now()
	for ctx.Err() == nil {
		wait := w.timing.Idle / time.Duration(len(clients))
		if busy {
			wait = time.Millisecond
		}
		busy = false
		for i, client := range clients {
			commitAgain := i == turn && time.Since(lastTurn) >= w.timing.Idle
			busy = w.consumeOne(ctx, client, wait, commitAgain) || busy
			if commitAgain {
				turn, lastTurn = (turn+1)%len(clients), time.Now()
			}
		}
		busy = w.step(ctx, "retry", w.RetryOne) || busy
		busy = w.step(ctx, "artist details", w.DescribeOneArtist) || busy
		busy = w.step(ctx, "record labels", w.LabelOneRelease) || busy
		busy = w.step(ctx, "record label details", w.DescribeOneRecordLabel) || busy
		busy = w.step(ctx, "release details", w.CompleteOneRelease) || busy
	}
	return nil
}

func newConsumer(brokers []string, topic string) (*kgo.Client, error) {
	return kgo.NewClient(
		kgo.SeedBrokers(brokers...),
		kgo.ConsumerGroup(consumerGroup),
		kgo.ConsumeTopics(topic),
		kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()),
		kgo.DisableAutoCommit(),
		kgo.BlockRebalanceOnPoll(),
		kgo.RebalanceTimeout(rebalanceTimeout),
		kgo.WithLogger(kgo.BasicLogger(os.Stderr, kgo.LogLevelWarn, nil)),
	)
}

func (w *Worker) consumeOne(ctx context.Context, client *kgo.Client, wait time.Duration, commitAgain bool) bool {
	if ctx.Err() != nil {
		return false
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
		if commitAgain {
			commit(ctx, client)
		}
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
		log.Printf("ingest: %s/%d at %d, trying again: %v%s", record.Topic, record.Partition, record.Offset, err, api.Stack(err))
		pause(ctx, w.timing.Idle)
	}
	commit(ctx, client)
	return true
}

func commit(ctx context.Context, client *kgo.Client) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), commitTimeout)
	defer cancel()
	if err := client.CommitUncommittedOffsets(ctx); err != nil {
		log.Printf("ingest: commit %v: %v", client.GetConsumeTopics(), err)
	}
}

func (w *Worker) step(ctx context.Context, name string, work func(context.Context) (bool, error)) bool {
	if ctx.Err() != nil {
		return false
	}
	worked, err := recoverStep(ctx, work)
	if err != nil && ctx.Err() == nil {
		log.Printf("ingest: %s: %v%s", name, err, api.Stack(err))
	}
	return worked && err == nil
}

func recoverStep(ctx context.Context, work func(context.Context) (bool, error)) (worked bool, err error) {
	defer api.RecoverTo(&err)
	return work(ctx)
}

func leave(clients []*kgo.Client) {
	ctx, cancel := context.WithTimeout(context.Background(), leaveTimeout)
	defer cancel()
	var leaving sync.WaitGroup
	for _, client := range clients {
		leaving.Go(func() {
			client.AllowRebalance()
			if err := client.LeaveGroupContext(ctx); err != nil {
				log.Printf("ingest: leave group: %v", err)
			}
			client.Close()
		})
	}
	leaving.Wait()
}

func pause(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}
