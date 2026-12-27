package priority

import (
	"context"

	"google.golang.org/grpc/metadata"
)

const (
	Key             = "music-priority"
	BackgroundValue = "background"
)

func Background(ctx context.Context) context.Context {
	return metadata.AppendToOutgoingContext(ctx, Key, BackgroundValue)
}
