package images_test

import (
	"context"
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
	ctx, stop := context.WithTimeout(t.Context(), 3*time.Second)
	defer stop()
	h.Run(ctx)
	if h.shownCover(id) == "" {
		t.Error("the cover was not copied after the panic")
	}
}
