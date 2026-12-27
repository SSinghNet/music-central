package account

import (
	"context"
	"time"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/SSinghNet/music-central/internal/database/db"
)

const (
	mostLoginAttempts = 10
	loginWindow       = 15 * time.Minute
)

func (s *Service) countLoginAttempt(ctx context.Context, username string) error {
	if err := s.queries.DeleteExpiredLoginAttempts(ctx); err != nil {
		return err
	}
	counted, err := s.queries.CountLoginAttempt(ctx, db.CountLoginAttemptParams{Username: username, WindowSeconds: loginWindow.Seconds()})
	if err != nil {
		return err
	}
	if counted.Attempts <= mostLoginAttempts {
		return nil
	}
	left := time.Duration(counted.SecondsLeft*float64(time.Second)).Truncate(time.Second) + time.Second
	limited := status.New(codes.ResourceExhausted, "too many failed logins, try again later")
	detailed, err := limited.WithDetails(&errdetails.RetryInfo{RetryDelay: durationpb.New(left)})
	if err != nil {
		return limited.Err()
	}
	return detailed.Err()
}
