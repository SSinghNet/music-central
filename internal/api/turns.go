package api

import (
	"context"
	"math"
	"sync"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const Unlimited = math.MaxInt

var (
	errTooManyWaiting      = status.Error(codes.ResourceExhausted, "too many requests at once, try again in a moment")
	errTooManyWaitingInAll = status.Error(codes.Unavailable, "the server is busy, try again in a moment")
)

type Turns[K comparable] struct {
	atOnce, mostWaiting, mostWaitingInAll int

	mu           sync.Mutex
	taken        map[K]*turn
	waitingInAll int
}

type turn struct {
	slots Slots
	users int
}

func NewTurns[K comparable](atOnce, mostWaiting, mostWaitingInAll int) *Turns[K] {
	return &Turns[K]{atOnce: atOnce, mostWaiting: mostWaiting, mostWaitingInAll: mostWaitingInAll, taken: map[K]*turn{}}
}

func (t *Turns[K]) Take(ctx context.Context, key K) (release func(), err error) {
	current, err := t.join(key)
	if err != nil {
		return nil, err
	}
	free, err := current.slots.Take(ctx)
	if err != nil {
		t.leave(key, current)
		return nil, err
	}
	return func() {
		free()
		t.leave(key, current)
	}, nil
}

func (t *Turns[K]) join(key K) (*turn, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	current := t.taken[key]
	if current == nil {
		current = &turn{slots: NewSlots(t.atOnce)}
		t.taken[key] = current
	}
	if current.users >= t.atOnce {
		switch {
		case current.users-t.atOnce >= t.mostWaiting:
			return nil, errTooManyWaiting
		case t.waitingInAll >= t.mostWaitingInAll:
			return nil, errTooManyWaitingInAll
		}
		t.waitingInAll++
	}
	current.users++
	return current, nil
}

func (t *Turns[K]) leave(key K, left *turn) {
	t.mu.Lock()
	defer t.mu.Unlock()
	left.users--
	if left.users >= t.atOnce {
		t.waitingInAll--
	}
	if left.users == 0 {
		delete(t.taken, key)
	}
}
