package apitest

import (
	"sync"
	"testing"
	"time"

	"github.com/SSinghNet/music-central/internal/database/databasetest"
)

const (
	allowedPasswordChanges = 10
	allowedUploads         = 20
)

func (a *API) changePassword(token, current, next string) Response {
	a.t.Helper()
	return a.Call("POST", "/v1/me/password", token, object{"current_password": current, "new_password": next})
}

func (a *API) startUpload(token string) Response {
	a.t.Helper()
	return a.Call("POST", "/v1/uploads", token, object{"content_type": "image/png", "size_bytes": 10})
}

func (a *API) expectLimited(got Response, window time.Duration) {
	a.t.Helper()
	delay, err := time.ParseDuration(got.Text("details.0.retry_delay"))
	if got.Status != 429 || err != nil || delay <= window-time.Minute || delay > window+time.Second {
		a.t.Fatalf("limited call = %d %s", got.Status, got.Raw)
	}
}

func TestPasswordGuessesInASessionAreLimited(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	session, other := api.Login("avery"), api.Login("blake")
	for range allowedPasswordChanges {
		equal(t, "refused new password", api.changePassword(session, Password, "short").Status, 400)
	}
	for range allowedPasswordChanges {
		equal(t, "wrong password", api.changePassword(session, "wrong password", "a new password").Status, 400)
	}
	api.expectLimited(api.changePassword(session, Password, "a new password"), 15*time.Minute)
	api.Login("avery")
	equal(t, "another user", api.changePassword(other, Password, "a new password").Status, 200)
	databasetest.ExpireUserAttempts(t, api.Pool)
	equal(t, "after the wait", api.changePassword(session, Password, "a new password").Status, 200)
	equal(t, "rows left", databasetest.Count(t, api.Pool, "user_attempts"), 0)
}

func TestAResetPasswordClearsFailedChanges(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	session := api.Login("avery")
	for range allowedPasswordChanges {
		api.changePassword(session, "wrong password", "a new password")
	}
	api.Expect(200, "PATCH", "/v1/admin/users/"+api.User("avery"), api.Login("admin"), object{"password": "a reset password"})
	session = api.tryLogin("avery", "a reset password").Text("tokens.access_token")
	equal(t, "change after the reset", api.changePassword(session, "a reset password", "a new password").Status, 200)
}

func TestParallelPasswordGuessesCannotPassTheLimit(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	session := api.Login("avery")
	statuses := make([]int, 2*allowedPasswordChanges)
	var guesses sync.WaitGroup
	for i := range statuses {
		guesses.Go(func() { statuses[i] = api.changePassword(session, "wrong password", "a new password").Status })
	}
	guesses.Wait()
	counts := map[int]int{}
	for _, status := range statuses {
		counts[status]++
	}
	equal(t, "statuses", counts, map[int]int{400: allowedPasswordChanges, 429: allowedPasswordChanges})
}

func TestUploadsAreLimitedForEachUserButNotForAdmins(t *testing.T) {
	api := startWithImages(t)
	session, other, admin := api.Login("avery"), api.Login("blake"), api.Login("admin")
	api.Expect(400, "POST", "/v1/uploads", session, object{"content_type": "image/png", "size_bytes": 0})
	for range allowedUploads {
		equal(t, "upload", api.startUpload(session).Status, 200)
	}
	api.expectLimited(api.startUpload(session), time.Hour)
	equal(t, "addresses given out", databasetest.Count(t, api.Pool, "unused_images"), allowedUploads)
	equal(t, "password change", api.changePassword(session, "wrong password", "a new password").Status, 400)
	equal(t, "another user", api.startUpload(other).Status, 200)
	for range allowedUploads + 1 {
		equal(t, "admin", api.startUpload(admin).Status, 200)
	}
	databasetest.ExpireUserAttempts(t, api.Pool)
	equal(t, "after the wait", api.startUpload(session).Status, 200)
}
