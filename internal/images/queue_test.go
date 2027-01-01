package images

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

const settle = 200 * time.Millisecond

type readObjects struct {
	mu   sync.Mutex
	keys []string
}

func (r *readObjects) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.keys = append(r.keys, strings.TrimPrefix(req.URL.Path, "/music/"))
	w.Write([]byte("not an image"))
}

func (r *readObjects) owners() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	owners := make([]string, len(r.keys))
	for i, key := range r.keys {
		owners[i] = path.Base(path.Dir(key))
	}
	return owners
}

func libraryWithObjects(t *testing.T) (*Library, *readObjects) {
	t.Helper()
	objects := &readObjects{}
	server := httptest.NewServer(objects)
	t.Cleanup(server.Close)
	storage, err := NewStorage(Config{Bucket: "music", Endpoint: server.URL, AccessKeyID: "a", SecretKey: "b", PublicURL: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	return NewLibrary(nil, storage, nil), objects
}

func TestAWaitingUploadIsNotReadYet(t *testing.T) {
	library, objects := libraryWithObjects(t)
	converting <- struct{}{}
	defer func() { <-converting }()
	ctx, stop := context.WithTimeout(t.Context(), settle)
	defer stop()
	var temporary *TemporaryError
	if _, err := library.SaveUpload(ctx, Picture, uuid.New(), uuid.New()); !errors.As(err, &temporary) || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v", err)
	}
	if read := objects.owners(); len(read) != 0 {
		t.Errorf("%d uploads were read while another image was converted", len(read))
	}
}

func TestAUserWithManyUploadsDoesNotHoldUpOthers(t *testing.T) {
	library, objects := libraryWithObjects(t)
	converting <- struct{}{}
	busy, other := uuid.New(), uuid.New()
	var uploads sync.WaitGroup
	save := func(user uuid.UUID) {
		uploads.Go(func() {
			var rejected *RejectedError
			if _, err := library.SaveUpload(t.Context(), Picture, user, uuid.New()); !errors.As(err, &rejected) {
				t.Errorf("err = %v", err)
			}
		})
	}
	for range 5 {
		save(busy)
	}
	time.Sleep(settle)
	save(other)
	time.Sleep(settle)
	<-converting
	uploads.Wait()
	if read := objects.owners(); len(read) != 6 || (read[0] != other.String() && read[1] != other.String()) {
		t.Errorf("order = %v, and the other user is %v", read, other)
	}
}
