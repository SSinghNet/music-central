package images_test

import (
	"context"
	"sync"
	"testing"
	"time"
)

func TestACoverThatPanicsDoesNotStopTheWorker(t *testing.T) {
	h := start(t)
	id := h.album("")
	h.metadata.asking = func() {
		if len(h.metadata.requests) == 1 {
			panic("broken")
		}
	}
	ctx, stop := context.WithTimeout(t.Context(), 20*time.Second)
	defer stop()
	var running sync.WaitGroup
	running.Go(func() { h.Run(ctx) })
	for ctx.Err() == nil && h.shownCover(id) == "" {
		time.Sleep(20 * time.Millisecond)
	}
	stop()
	running.Wait()
	if h.shownCover(id) == "" {
		t.Error("the cover was not copied after the panic")
	}
}
