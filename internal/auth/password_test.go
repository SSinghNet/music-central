package auth

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestHashingGivesUpWithItsRequest(t *testing.T) {
	for range concurrentHashes {
		hashing <- struct{}{}
	}
	defer func() {
		for range concurrentHashes {
			<-hashing
		}
	}()
	for name, hash := range map[string]func(context.Context) error{
		"new password": func(ctx context.Context) error { _, err := HashPassword(ctx, "a password"); return err },
		"known user":   func(ctx context.Context) error { _, err := VerifyPassword(ctx, absentUser, "a password"); return err },
		"absent user":  func(ctx context.Context) error { return SpendTimeAsIfVerifying(ctx, "a password") },
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
			defer cancel()
			if err := hash(ctx); !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("err = %v", err)
			}
		})
	}
}

func TestOnlyTheRightPasswordIsAccepted(t *testing.T) {
	hash, err := HashPassword(t.Context(), "a password")
	if err != nil {
		t.Fatal(err)
	}
	for password, want := range map[string]bool{"a password": true, "A password": false, "": false} {
		if got, err := VerifyPassword(t.Context(), hash, password); err != nil || got != want {
			t.Errorf("%q = %v, %v", password, got, err)
		}
	}
}
