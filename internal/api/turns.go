package api

import (
	"context"
	"sync"
)

type Turns[K comparable] struct {
	mu    sync.Mutex
	taken map[K]*turn
}

type turn struct {
	slot  Slots
	users int
}

func (t *Turns[K]) Take(ctx context.Context, key K) (release func(), err error) {
	current := t.join(key)
	free, err := current.slot.Take(ctx)
	if err != nil {
		t.leave(key, current)
		return nil, err
	}
	return func() {
		free()
		t.leave(key, current)
	}, nil
}

func (t *Turns[K]) join(key K) *turn {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.taken == nil {
		t.taken = map[K]*turn{}
	}
	if t.taken[key] == nil {
		t.taken[key] = &turn{slot: NewSlots(1)}
	}
	t.taken[key].users++
	return t.taken[key]
}

func (t *Turns[K]) leave(key K, left *turn) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if left.users--; left.users == 0 {
		delete(t.taken, key)
	}
}
