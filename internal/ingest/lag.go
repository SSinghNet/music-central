package ingest

import (
	"context"
	"errors"

	centralv1 "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"
)

type Lag struct {
	admin *kadm.Client
}

func NewLag(brokers []string) (*Lag, error) {
	client, err := kgo.NewClient(kgo.SeedBrokers(brokers...))
	if err != nil {
		return nil, err
	}
	return &Lag{admin: kadm.NewClient(client)}, nil
}

func (l *Lag) Close() { l.admin.Close() }

func (l *Lag) Lag(ctx context.Context) ([]*centralv1.TopicLag, error) {
	topics := []string{TopicReleases, TopicLegacyAlbums}
	committed, err := l.admin.FetchOffsets(ctx, consumerGroup)
	if err != nil && !errors.Is(err, kerr.GroupIDNotFound) {
		return nil, err
	}
	starts, err := l.admin.ListStartOffsets(ctx, topics...)
	if err != nil {
		return nil, err
	}
	ends, err := l.admin.ListEndOffsets(ctx, topics...)
	if err != nil {
		return nil, err
	}
	var lags []*centralv1.TopicLag
	for _, topic := range topics {
		lag := &centralv1.TopicLag{Topic: topic}
		for partition, end := range ends[topic] {
			if errors.Is(end.Err, kerr.UnknownTopicOrPartition) {
				continue
			}
			if end.Err != nil {
				return nil, end.Err
			}
			start, _ := starts.Lookup(topic, partition)
			if start.Err != nil {
				return nil, start.Err
			}
			next := start.Offset
			if commit, ok := committed.Lookup(topic, partition); ok {
				if commit.Err != nil {
					return nil, commit.Err
				}
				next = max(next, commit.At)
			}
			lag.Messages += max(0, end.Offset-next)
		}
		lags = append(lags, lag)
	}
	return lags, nil
}
