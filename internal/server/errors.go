package server

import (
	"context"
	"crypto/rand"
	"errors"
	"log"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/SSinghNet/music-central/internal/api"
)

const (
	longestCall     = 30 * time.Second
	errorIDLength   = 8
	pgDataException = "22"
)

func translateErrors(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
	started := time.Now()
	ctx, cancel := context.WithTimeout(ctx, longestCall)
	defer cancel()
	resp, err := recoverCall(ctx, req, next)
	if err == nil {
		return resp, nil
	}
	if err = publicError(info.FullMethod, started, err); status.Code(err) != codes.Internal && time.Since(started) >= longestCall {
		log.Printf("%s: stopped after %s", info.FullMethod, longestCall)
	}
	return nil, err
}

func recoverCall(ctx context.Context, req any, next grpc.UnaryHandler) (resp any, err error) {
	defer api.RecoverTo(&err)
	return next(ctx, req)
}

func recoverStream(srv any, stream grpc.ServerStream, info *grpc.StreamServerInfo, next grpc.StreamHandler) error {
	started := time.Now()
	err := func() (err error) {
		defer api.RecoverTo(&err)
		return next(srv, stream)
	}()
	if errors.Is(err, api.ErrPanic) {
		return publicError(info.FullMethod, started, err)
	}
	return err
}

func publicError(method string, started time.Time, err error) error {
	if _, ok := status.FromError(err); ok {
		return err
	}
	switch {
	case errors.Is(err, context.Canceled):
		return status.Error(codes.Canceled, "canceled")
	case errors.Is(err, context.DeadlineExceeded):
		return status.Error(codes.DeadlineExceeded, "deadline exceeded")
	default:
		id := rand.Text()[:errorIDLength]
		log.Printf("%s: %s after %s: %s%s", method, id, time.Since(started).Round(time.Millisecond), withoutValues(err), api.Stack(err))
		return status.Error(codes.Internal, "internal error "+id)
	}
}

func withoutValues(err error) string {
	var failure *pgconn.PgError
	if errors.As(err, &failure) && strings.HasPrefix(failure.Code, pgDataException) {
		return "Postgres refused a value (SQLSTATE " + failure.Code + ")"
	}
	return err.Error()
}
