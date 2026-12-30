package apitest

import (
	"testing"
	"time"

	"github.com/SSinghNet/music-central/internal/database/databasetest"
)

func (a *API) backgroundQueues() map[string]Response {
	a.t.Helper()
	queues := map[string]Response{}
	for _, queue := range a.Items("/v1/admin/ingest", "queues", a.Login("admin")) {
		queues[queue.Text("kind")] = queue
	}
	return queues
}

func TestBackgroundQueuesShowWhatIsDoneAndWaiting(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	releases := databasetest.Count(t, api.Pool, "releases")
	expect := func(state string, kind string, done, waiting, retrying int) Response {
		t.Helper()
		queue := api.backgroundQueues()["BACKGROUND_QUEUE_KIND_"+kind]
		equal(t, state+" "+kind, []any{queue.Get("done"), queue.Get("waiting"), queue.Get("retrying")}, []any{done, waiting, retrying})
		return queue
	}

	equal(t, "queues", len(api.backgroundQueues()), 6)
	databasetest.SetLabelLookups(t, api.Pool, "NULL")
	equal(t, "next try when all is done", expect("finished", "RELEASE_LABELS", releases, 0, 0).Get("next_retry_at"), nil)

	databasetest.SetLabelLookups(t, api.Pool, "now()")
	expect("queued", "RELEASE_LABELS", 0, releases, 0)

	databasetest.SetLabelLookups(t, api.Pool, "now() + interval '1 hour'")
	next := api.Time(expect("failed", "RELEASE_LABELS", 0, 0, releases).Text("next_retry_at"))
	if left := time.Until(next); left < 59*time.Minute || left > time.Hour {
		t.Errorf("next try in %s", left)
	}
}

func TestReleasesWithAMissingCoverAreNotWaitingForOne(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		status  string
		due     string
		counted int
	}{
		"given up":                  {"escalated", "NULL", 0},
		"found on a retry":          {"resolved", "NULL", 1},
		"resolved but still queued": {"resolved", "now()", 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			api := Start(t, nil)
			counts := func() (done, waiting float64) {
				queue := api.in(t).backgroundQueues()["BACKGROUND_QUEUE_KIND_COVERS"]
				return queue.Get("done").(float64), queue.Get("waiting").(float64)
			}
			release := api.Data.Releases["blue"]
			databasetest.SetCoverLookup(t, api.Pool, release, "NULL")
			done, waiting := counts()
			databasetest.ParkCover(t, api.Pool, release, test.status, test.due)
			nowDone, nowWaiting := counts()
			equal(t, "done", nowDone, done-1+float64(test.counted))
			equal(t, "waiting", nowWaiting, waiting)
		})
	}
}
