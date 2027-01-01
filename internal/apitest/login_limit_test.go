package apitest

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SSinghNet/music-central/internal/account"
	"github.com/SSinghNet/music-central/internal/database/databasetest"
	"github.com/SSinghNet/music-central/internal/server"
)

const (
	allowedAttempts        = 100
	allowedAddressAttempts = 20
)

func (a *API) from(address string) *API {
	copied := *a
	copied.address = address
	return &copied
}

func (a *API) fromMany(attempt int) *API {
	return a.from(fmt.Sprintf("198.51.100.%d", attempt/allowedAddressAttempts+1))
}

func startBehindProxy(t *testing.T) *API {
	t.Helper()
	return StartWith(t, server.Dependencies{TrustedProxies: 1})
}

func (a *API) tryLogin(username, password string) Response {
	a.t.Helper()
	return a.Call("POST", "/v1/auth/login", "", object{"username": username, "password": password})
}

func (a *API) failLogins(username string, times int) {
	a.t.Helper()
	for i := range times {
		equal(a.t, "failed login", a.fromMany(i).tryLogin(username, "wrong password").Status, 401)
	}
}

func TestLoginIsBlockedAfterTooManyFailures(t *testing.T) {
	t.Parallel()
	api := startBehindProxy(t)
	session := api.Login("avery")
	for i := range allowedAttempts {
		equal(t, "failed login", api.fromMany(i).tryLogin([]string{"avery", "AVERY", " Avery "}[i%3], "wrong password").Status, 401)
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
	api := startBehindProxy(t)
	for _, username := range []string{"avery", "robin", "nobody"} {
		databasetest.ExpireLoginAddressAttempts(t, api.Pool)
		api.failLogins(username, allowedAttempts)
		if resp := api.tryLogin(username, "wrong password"); resp.Status != 429 {
			t.Errorf("%s got %d", username, resp.Status)
		}
	}
	databasetest.ExpireLoginAddressAttempts(t, api.Pool)
	for _, impossible := range []string{"x", strings.Repeat("a", 1000), "no spaces"} {
		api.failLogins(impossible, 1)
	}
	equal(t, "names counted", databasetest.Count(t, api.Pool, "login_attempts"), 3)
}

func TestSuccessfulLoginClearsFailures(t *testing.T) {
	t.Parallel()
	api := startBehindProxy(t)
	for range 2 {
		databasetest.ExpireLoginAddressAttempts(t, api.Pool)
		api.failLogins("avery", allowedAttempts-1)
		api.Login("avery")
	}
}

func TestNewPasswordLiftsTheBlock(t *testing.T) {
	t.Parallel()
	api := startBehindProxy(t)
	session, admin := api.Login("avery"), api.Login("admin")
	for i, change := range []func(string) Response{
		func(next string) Response {
			return api.Call("PATCH", "/v1/admin/users/"+api.User("avery"), admin, object{"password": next})
		},
		func(next string) Response {
			return api.Call("POST", "/v1/me/password", session, object{"current_password": "another password 0", "new_password": next})
		},
	} {
		databasetest.ExpireLoginAddressAttempts(t, api.Pool)
		api.failLogins("avery", allowedAttempts)
		next := fmt.Sprintf("another password %d", i)
		equal(t, "password change", change(next).Status, 200)
		equal(t, "login", api.tryLogin("avery", next).Status, 200)
	}
}

func TestParallelGuessesCannotPassTheLimit(t *testing.T) {
	t.Parallel()
	api := startBehindProxy(t)
	statuses := make([]int, allowedAttempts+50)
	var guesses sync.WaitGroup
	for i := range statuses {
		guesses.Go(func() { statuses[i] = api.fromMany(i).tryLogin("avery", "wrong password").Status })
	}
	guesses.Wait()
	counts := map[int]int{}
	for _, status := range statuses {
		counts[status]++
	}
	equal(t, "statuses", counts, map[int]int{401: allowedAttempts, 429: 50})
}

func TestAdminLiftsTheBlock(t *testing.T) {
	t.Parallel()
	api := startBehindProxy(t)
	admin := api.Login("admin")
	session, refresh := api.Session("avery")
	path := "/v1/admin/users/" + api.User("avery")
	blockedUntil := func() any { return api.Expect(200, "GET", path, admin, nil).Get("user.login_blocked_until") }
	api.failLogins("avery", allowedAttempts-1)
	equal(t, "blocked too early", blockedUntil(), nil)
	equal(t, "last failure", api.from("192.0.2.1").tryLogin("avery", "wrong password").Status, 401)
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

func TestResettingAPasswordOnTheServer(t *testing.T) {
	t.Parallel()
	api := startBehindProxy(t)
	_, refresh := api.Session("admin")
	api.failLogins("admin", allowedAttempts)
	const next = "a password from the server"
	for username, password := range map[string]string{"admin": "too short", "nobody": next} {
		if _, err := account.ResetPassword(t.Context(), api.Pool, username, password); err == nil {
			t.Errorf("%s got the password %q", username, password)
		}
	}
	equal(t, "login while blocked", api.tryLogin("admin", Password).Status, 429)
	if _, err := account.ResetPassword(t.Context(), api.Pool, " Admin ", next); err != nil {
		t.Fatal(err)
	}
	equal(t, "old password", api.tryLogin("admin", Password).Status, 401)
	equal(t, "new password", api.tryLogin("admin", next).Status, 200)
	equal(t, "older session", api.Refresh(refresh).Status, 401)
}

func TestOneAddressCannotBlockAUsername(t *testing.T) {
	t.Parallel()
	api := startBehindProxy(t)
	attacker, owner := api.from("203.0.113.7"), api.from("192.0.2.1")
	for range allowedAddressAttempts {
		equal(t, "failed login", attacker.tryLogin("avery", "wrong password").Status, 401)
	}
	for range allowedAttempts {
		attacker.expectLimited(attacker.tryLogin("avery", "wrong password"), 15*time.Minute)
	}
	equal(t, "owner", owner.tryLogin("avery", Password).Status, 200)
	equal(t, "right password from the blocked address", attacker.tryLogin("avery", Password).Status, 429)
	databasetest.ExpireLoginAddressAttempts(t, api.Pool)
	equal(t, "after the wait", attacker.tryLogin("avery", Password).Status, 200)
}

func TestOnePasswordAcrossManyUsernamesIsLimited(t *testing.T) {
	t.Parallel()
	api := startBehindProxy(t).from("203.0.113.7")
	for i := range allowedAddressAttempts {
		equal(t, "failed login", api.tryLogin(fmt.Sprintf("person%d", i), "wrong password").Status, 401)
	}
	api.expectLimited(api.tryLogin("another", "wrong password"), 15*time.Minute)
	equal(t, "names counted", databasetest.Count(t, api.Pool, "login_attempts"), allowedAddressAttempts)
}

func TestForgedAddressesDoNotPassTheLimit(t *testing.T) {
	t.Parallel()
	api := startBehindProxy(t)
	for i := range allowedAddressAttempts {
		forged := api.from(fmt.Sprintf("198.51.100.%d, 203.0.113.7", i))
		equal(t, "failed login", forged.tryLogin("avery", "wrong password").Status, 401)
	}
	equal(t, "another forged address", api.from("192.0.2.1, 203.0.113.7").tryLogin("avery", Password).Status, 429)
}

func TestSuccessfulLoginsAreNotCountedForTheAddress(t *testing.T) {
	t.Parallel()
	api := startBehindProxy(t).from("203.0.113.7")
	for range allowedAddressAttempts - 1 {
		equal(t, "failed login", api.tryLogin("blake", "wrong password").Status, 401)
	}
	for range 3 {
		api.Login("avery")
	}
	equal(t, "last failure", api.tryLogin("blake", "wrong password").Status, 401)
	equal(t, "login after the last failure", api.tryLogin("avery", Password).Status, 429)
}

func TestParallelGuessesFromOneAddressCannotPassTheLimit(t *testing.T) {
	t.Parallel()
	api := startBehindProxy(t).from("203.0.113.7")
	statuses := make([]int, 2*allowedAddressAttempts)
	var guesses sync.WaitGroup
	for i := range statuses {
		guesses.Go(func() { statuses[i] = api.tryLogin(fmt.Sprintf("person%d", i), "wrong password").Status })
	}
	guesses.Wait()
	counts := map[int]int{}
	for _, status := range statuses {
		counts[status]++
	}
	equal(t, "statuses", counts, map[int]int{401: allowedAddressAttempts, 429: allowedAddressAttempts})
}
