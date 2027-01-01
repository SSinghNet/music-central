package apitest

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/SSinghNet/music-central/internal/database/databasetest"
)

const allowedReads = 2 + 120

func TestReadsOfOneAddressDoNotHoldUpOthers(t *testing.T) {
	t.Parallel()
	api := startBehindProxy(t)
	busy, sameNetwork, other := api.from("2001:db8:1:2::1"), api.from("2001:db8:1:2::2"), api.from("2001:db8:1:3::1")
	unlock := databasetest.LockReleases(t, api.Pool)
	statuses := make(chan int, allowedReads+3)
	for range cap(statuses) {
		go func() { statuses <- busy.Call("GET", "/v1/releases", "", nil).Status }()
	}
	for range cap(statuses) - allowedReads {
		equal(t, "read over the limit", <-statuses, 429)
	}
	refused := sameNetwork.Call("GET", "/v1/new-music/filters", "", nil)
	equal(t, "read from the same network", refused.Status, 429)
	equal(t, "message", refused.Text("message"), "too many requests at once, try again in a moment")
	equal(t, "read from another address", other.Call("GET", "/v1/new-music/filters", "", nil).Status, 200)
	busy.Expect(200, "GET", "/v1/me", busy.Login("avery"), nil)
	unlock()
	for range allowedReads {
		equal(t, "waiting read", <-statuses, 200)
	}
	busy.Expect(200, "GET", "/v1/releases", "", nil)
}

func TestReadsOfAClientThatLeftGiveUpTheirPlaces(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	unlock := databasetest.LockReleases(t, api.Pool)
	defer unlock()
	ctx, leave := context.WithCancel(t.Context())
	defer leave()
	for range allowedReads + 1 {
		go func() {
			req, err := http.NewRequestWithContext(ctx, "GET", api.URL+"/v1/releases", nil)
			if err != nil {
				t.Error(err)
				return
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				return
			}
			resp.Body.Close()
			if resp.StatusCode == 429 {
				leave()
			}
		}()
	}
	<-ctx.Done()
	deadline := time.Now().Add(10 * time.Second)
	for api.Call("GET", "/v1/new-music/filters", "", nil).Status != 200 {
		if time.Now().After(deadline) {
			t.Fatal("the places were not given up")
		}
	}
}

func TestSearchWithManyWords(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	find := func(query string) []string {
		return sorted(api.Keys(texts(api.Items("/v1/search?types=SEARCH_TYPE_RELEASE&q="+url.QueryEscape(query), "releases", ""), "id")))
	}
	for query, same := range map[string]string{
		"kid a kid a KID Á":                   "kid a",
		"radiohead radio head comp computer":  "radiohead computer",
		"a " + strings.Repeat("a ", 90) + "b": "a b",
	} {
		equal(t, query, find(query), find(same))
	}
	equal(t, "different words", find("radiohead vespertine"), []string{})
}
