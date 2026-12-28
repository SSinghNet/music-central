package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"
)

func TestSlowClientsAreCutOff(t *testing.T) {
	limits := NewHTTP(":0", http.NotFoundHandler())
	if min(limits.ReadHeaderTimeout, limits.ReadTimeout, limits.WriteTimeout, limits.IdleTimeout) <= 0 {
		t.Errorf("a connection can be held forever: %+v", limits)
	}
	if limits.WriteTimeout <= limits.ReadTimeout+longestCall {
		t.Errorf("a slow request can be cut off before its answer: %s", limits.WriteTimeout)
	}
}

func TestOneExportRunsAtATime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		finish, running := make(chan struct{}), 0
		handler := limitExports(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/v1/me/export" {
				running++
				<-finish
				running--
			}
		}), time.Minute)
		request := func(path string) *httptest.ResponseRecorder {
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, httptest.NewRequestWithContext(t.Context(), "GET", path, nil))
			return recorder
		}
		statuses := make(chan int, 2)
		go func() { statuses <- request("/v1/me/export?kind=1").Code }()
		synctest.Wait()
		go func() { statuses <- request("/v1/me/export?kind=2").Code }()
		synctest.Wait()
		if running != 1 {
			t.Errorf("%d exports run at once", running)
		}
		if code := request("/v1/me").Code; code != 200 {
			t.Errorf("another call got %d", code)
		}
		if code := <-statuses; code != 429 {
			t.Errorf("the waiting export got %d", code)
		}
		finish <- struct{}{}
		if code := <-statuses; code != 200 {
			t.Errorf("the running export got %d", code)
		}
		go func() { finish <- struct{}{} }()
		if code := request("/v1/me/export").Code; code != 200 {
			t.Errorf("the next export got %d", code)
		}
	})
}
