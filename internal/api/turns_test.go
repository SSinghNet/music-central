package api

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
)

func TestEachKeyHasItsOwnTurns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		turns := NewTurns[string](2, 2, 3)
		take := func(ctx context.Context, key string) (taken chan func(), failed chan error) {
			taken, failed = make(chan func(), 1), make(chan error, 1)
			go func() {
				if release, err := turns.Take(ctx, key); err != nil {
					failed <- err
				} else {
					taken <- release
				}
			}()
			synctest.Wait()
			return taken, failed
		}
		running := make([]func(), 0, 4)
		for _, key := range []string{"a", "a", "b", "b"} {
			taken, _ := take(t.Context(), key)
			if len(taken) != 1 {
				t.Fatalf("%s had to wait", key)
			}
			running = append(running, <-taken)
		}
		ctx, leave := context.WithCancel(t.Context())
		_, left := take(ctx, "a")
		next, _ := take(t.Context(), "a")
		if len(next) != 0 {
			t.Error("a third request did not wait")
		}
		if _, refused := take(t.Context(), "a"); !errors.Is(<-refused, errTooManyWaiting) {
			t.Error("a third waiting request was not refused")
		}
		last, _ := take(t.Context(), "b")
		if _, refused := take(t.Context(), "b"); !errors.Is(<-refused, errTooManyWaitingInAll) {
			t.Error("the limit for all keys together was passed")
		}
		leave()
		if !errors.Is(<-left, context.Canceled) {
			t.Error("a canceled request still waited")
		}
		replacement, _ := take(t.Context(), "a")
		for _, release := range running {
			release()
		}
		for _, taken := range []chan func(){next, last, replacement} {
			(<-taken)()
		}
		if len(turns.taken) != 0 || turns.waitingInAll != 0 {
			t.Errorf("%d turns and %d waiting were kept", len(turns.taken), turns.waitingInAll)
		}
	})
}
