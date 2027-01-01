package server

import (
	"context"
	"strings"

	"google.golang.org/genproto/googleapis/api/annotations"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	"github.com/SSinghNet/music-central/internal/api"
	"github.com/SSinghNet/music-central/internal/auth"
)

const (
	readsAtOnce           = 2
	mostWaitingReads      = 120
	mostWaitingReadsInAll = 1000
)

func limitPublicReads(trustedProxies int) grpc.UnaryServerInterceptor {
	limited, turns := publicReads(), api.NewTurns[string](readsAtOnce, mostWaitingReads, mostWaitingReadsInAll)
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		address := api.ClientAddress(ctx, trustedProxies)
		if !limited[info.FullMethod] || address == "" {
			return next(ctx, req)
		}
		release, err := turns.Take(ctx, address)
		if err != nil {
			return nil, err
		}
		defer release()
		return next(ctx, req)
	}
}

func publicReads() map[string]bool {
	reads := map[string]bool{}
	for name, access := range auth.ContractAccess() {
		method, err := protoregistry.GlobalFiles.FindDescriptorByName(protoreflect.FullName(strings.ReplaceAll(strings.Trim(name, "/"), "/", ".")))
		if err != nil || access != auth.Public {
			continue
		}
		rule, _ := proto.GetExtension(method.Options(), annotations.E_Http).(*annotations.HttpRule)
		reads[name] = rule.GetGet() != ""
	}
	return reads
}
