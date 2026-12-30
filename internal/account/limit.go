package account

import (
	"context"
	"time"

	"github.com/google/uuid"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/SSinghNet/music-central/internal/database/db"
)

const (
	mostLoginAttempts        = 100
	mostLoginAddressAttempts = 20
	loginWindow              = 15 * time.Minute
	tooManyLogins            = "too many failed logins, try again later"
)

type userLimit struct {
	action  string
	most    int32
	window  time.Duration
	message string
}

var (
	passwordChanges = userLimit{"password_change", 10, 15 * time.Minute, "too many attempts to change the password, try again later"}
	uploads         = userLimit{"upload", 20, time.Hour, "too many uploads, try again later"}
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
	return limited(tooManyLogins, counted.SecondsLeft)
}

func (s *Service) countLoginAddressAttempt(ctx context.Context, address string) error {
	if address == "" {
		return nil
	}
	if err := s.queries.DeleteExpiredLoginAddressAttempts(ctx); err != nil {
		return err
	}
	counted, err := s.queries.CountLoginAddressAttempt(ctx, db.CountLoginAddressAttemptParams{Address: address, WindowSeconds: loginWindow.Seconds()})
	if err != nil {
		return err
	}
	if counted.Attempts <= mostLoginAddressAttempts {
		return nil
	}
	return limited(tooManyLogins, counted.SecondsLeft)
}

func (s *Service) countUserAttempt(ctx context.Context, userID uuid.UUID, limit userLimit) error {
	counted, err := s.queries.CountUserAttempt(ctx, db.CountUserAttemptParams{UserID: userID, Action: limit.action, WindowSeconds: limit.window.Seconds()})
	if err != nil {
		return err
	}
	if counted.Attempts <= limit.most {
		return nil
	}
	return limited(limit.message, counted.SecondsLeft)
}

func limited(message string, secondsLeft float64) error {
	left := time.Duration(secondsLeft*float64(time.Second)).Truncate(time.Second) + time.Second
	refusal := status.New(codes.ResourceExhausted, message)
	detailed, err := refusal.WithDetails(&errdetails.RetryInfo{RetryDelay: durationpb.New(left)})
	if err != nil {
		return refusal.Err()
	}
	return detailed.Err()
}
