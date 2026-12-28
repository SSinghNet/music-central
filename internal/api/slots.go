package api

import "context"

type Slots chan struct{}

func NewSlots(count int) Slots { return make(Slots, count) }

func (s Slots) Take(ctx context.Context) (release func(), err error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	select {
	case s <- struct{}{}:
		return func() { <-s }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
