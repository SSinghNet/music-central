package api

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestEachKeyHasOneTurnAtATime(t *testing.T) {
	var turns Turns[string]
	release, err := turns.Take(t.Context(), "a")
	if err != nil {
		t.Fatal(err)
	}
	other, err := turns.Take(t.Context(), "b")
	if err != nil {
		t.Fatal(err)
	}
	other()
	ctx, stop := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer stop()
	if _, err := turns.Take(ctx, "a"); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("second turn = %v", err)
	}
	release()
	again, err := turns.Take(t.Context(), "a")
	if err != nil {
		t.Fatal(err)
	}
	again()
	if len(turns.taken) != 0 {
		t.Errorf("%d turns were kept", len(turns.taken))
	}
}
