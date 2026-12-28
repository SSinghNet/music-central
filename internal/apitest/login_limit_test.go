package apitest

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SSinghNet/music-central/internal/database/databasetest"
)

const allowedAttempts = 10

func (a *API) tryLogin(username, password string) Response {
	a.t.Helper()
	return a.Call("POST", "/v1/auth/login", "", object{"username": username, "password": password})
}

func (a *API) failLogins(username string, times int) {
	a.t.Helper()
	for range times {
		equal(a.t, "failed login", a.tryLogin(username, "wrong password").Status, 401)
	}
}

func TestLoginIsBlockedAfterTooManyFailures(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	session := api.Login("avery")
	for i := range allowedAttempts {
		equal(t, "failed login", api.tryLogin([]string{"avery", "AVERY", " Avery "}[i%3], "wrong password").Status, 401)
	}
	blocked := api.tryLogin("avery", Password)
	delay, err := time.ParseDuration(blocked.Text("details.0.retry_delay"))
	if blocked.Status != 429 || err != nil || delay <= 14*time.Minute || delay > 15*time.Minute+time.Second {
		t.Fatalf("blocked login = %d %s", blocked.Status, blocked.Raw)
	}
	api.Expect(200, "GET", "/v1/me", session, nil)
	api.Login("blake")
	databasetest.ExpireLoginAttempts(t, api.Pool)
	api.Login("avery")
	equal(t, "rows left", databasetest.Count(t, api.Pool, "login_attempts"), 0)
}

func TestBlockDoesNotRevealWhoHasAnAccount(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	for _, username := range []string{"avery", "robin", "nobody"} {
		api.failLogins(username, allowedAttempts)
		if resp := api.tryLogin(username, "wrong password"); resp.Status != 429 {
			t.Errorf("%s got %d", username, resp.Status)
		}
	}
	for _, impossible := range []string{"x", strings.Repeat("a", 1000), "no spaces"} {
		api.failLogins(impossible, 1)
	}
	equal(t, "names counted", databasetest.Count(t, api.Pool, "login_attempts"), 3)
}

func TestSuccessfulLoginClearsFailures(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	for range 2 {
		api.failLogins("avery", allowedAttempts-1)
		api.Login("avery")
	}
}

func TestNewPasswordLiftsTheBlock(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	session, admin := api.Login("avery"), api.Login("admin")
	for i, change := range []func(string) Response{
		func(next string) Response {
			return api.Call("PATCH", "/v1/admin/users/"+api.User("avery"), admin, object{"password": next})
		},
		func(next string) Response {
			return api.Call("POST", "/v1/me/password", session, object{"current_password": "another password 0", "new_password": next})
		},
	} {
		api.failLogins("avery", allowedAttempts)
		next := fmt.Sprintf("another password %d", i)
		equal(t, "password change", change(next).Status, 200)
		equal(t, "login", api.tryLogin("avery", next).Status, 200)
	}
}

func TestParallelGuessesCannotPassTheLimit(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	statuses := make([]int, 3*allowedAttempts)
	var guesses sync.WaitGroup
	for i := range statuses {
		guesses.Go(func() { statuses[i] = api.tryLogin("avery", "wrong password").Status })
	}
	guesses.Wait()
	counts := map[int]int{}
	for _, status := range statuses {
		counts[status]++
	}
	equal(t, "statuses", counts, map[int]int{401: allowedAttempts, 429: 2 * allowedAttempts})
}

func TestAdminLiftsTheBlock(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	admin := api.Login("admin")
	session, refresh := api.Session("avery")
	path := "/v1/admin/users/" + api.User("avery")
	blockedUntil := func() any { return api.Expect(200, "GET", path, admin, nil).Get("user.login_blocked_until") }
	api.failLogins("avery", allowedAttempts-1)
	equal(t, "blocked too early", blockedUntil(), nil)
	api.failLogins("avery", 1)
	if until, _ := blockedUntil().(string); time.Until(api.Time(until)) < 14*time.Minute {
		t.Errorf("blocked until %q", until)
	}
	equal(t, "in the list", api.Items("/v1/admin/users?q=avery", "users", admin)[0].Get("login_blocked_until"), blockedUntil())
	equal(t, "login", api.tryLogin("avery", Password).Status, 429)
	for range 2 {
		api.Expect(200, "DELETE", path+"/login-block", admin, nil)
	}
	equal(t, "blocked after lifting", blockedUntil(), nil)
	equal(t, "login after lifting", api.tryLogin("avery", Password).Status, 200)
	api.Expect(200, "GET", "/v1/me", session, nil)
	equal(t, "older session", api.Refresh(refresh).Status, 200)
}
