package main

import (
	"bytes"
	"log"
	"os"
	"strings"
	"testing"

	"github.com/SSinghNet/music-central/internal/account"
	"github.com/SSinghNet/music-central/internal/auth"
	"github.com/SSinghNet/music-central/internal/database"
	"github.com/SSinghNet/music-central/internal/database/databasetest"
	"github.com/SSinghNet/music-central/internal/database/db"
)

func openDatabase(t *testing.T) *database.Pool {
	t.Helper()
	pool := databasetest.Open(t, "")
	t.Setenv("DATABASE_URL", pool.Config().ConnString())
	return pool
}

func TestResetPasswordReadsOnlyStandardInput(t *testing.T) {
	pool := openDatabase(t)
	if err := database.Migrate(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	if _, err := account.EnsureAdmin(t.Context(), pool, "admin", "the first password"); err != nil {
		t.Fatal(err)
	}
	password := func() string {
		id, err := db.New(pool).UserIDByUsername(t.Context(), "admin")
		if err != nil {
			t.Fatal(err)
		}
		hash, err := db.New(pool).PasswordHash(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		for _, candidate := range []string{"the first password", "piped password", " typed password "} {
			if ok, err := auth.VerifyPassword(t.Context(), hash, candidate); err == nil && ok {
				return candidate
			}
		}
		return ""
	}
	for _, test := range []struct {
		args           []string
		input, problem string
		passwordAfter  string
	}{
		{nil, "piped password", "usage", "the first password"},
		{[]string{"admin", "password as argument"}, "piped password", "usage", "the first password"},
		{[]string{"admin"}, "", "password must have at least 10 characters", "the first password"},
		{[]string{"admin"}, "caf\xe9 password", "password must be valid UTF-8", "the first password"},
		{[]string{"nobody"}, "piped password", "user not found", "the first password"},
		{[]string{"admin"}, "piped password", "", "piped password"},
		{[]string{"admin"}, " typed password \r\n", "", " typed password "},
	} {
		err := resetPassword(t.Context(), test.args, strings.NewReader(test.input))
		if (err == nil) != (test.problem == "") || err != nil && !strings.HasPrefix(err.Error(), test.problem) {
			t.Errorf("%q with %q: %v, want %q", test.args, test.input, err, test.problem)
		}
		if got := password(); got != test.passwordAfter {
			t.Errorf("%q with %q: password = %q, want %q", test.args, test.input, got, test.passwordAfter)
		}
	}
}

func TestResetPasswordTellsWhichKindOfAccountItWas(t *testing.T) {
	pool := databasetest.Open(t, "")
	t.Setenv("DATABASE_URL", pool.Config().ConnString())
	if err := database.Migrate(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	if _, err := account.EnsureAdmin(t.Context(), pool, "admin", "the first password"); err != nil {
		t.Fatal(err)
	}
	disabled := true
	for _, username := range []string{"casey", "robin"} {
		id, err := account.CreateUser(t.Context(), db.New(pool), account.NewUser{Username: username, Password: "the first password"})
		if err != nil {
			t.Fatal(err)
		}
		if username == "robin" {
			if err := account.UpdateUser(t.Context(), pool, id, account.UserChange{Disabled: &disabled}); err != nil {
				t.Fatal(err)
			}
		}
	}
	var output bytes.Buffer
	log.SetOutput(&output)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	for username, want := range map[string]string{"admin": "admin=true disabled=false", "casey": "admin=false disabled=false", "robin": "admin=false disabled=true"} {
		output.Reset()
		if err := resetPassword(t.Context(), []string{username}, strings.NewReader("piped password")); err != nil {
			t.Fatal(err)
		}
		if got := output.String(); !strings.Contains(got, "reset the password of "+username+", "+want) || strings.Contains(got, "piped") {
			t.Errorf("log = %q, want %q", got, want)
		}
	}
}

func TestIgnoredAdminVariablesAreLogged(t *testing.T) {
	openDatabase(t)
	t.Setenv("JWT_SECRET", "a-secret-that-only-this-server-knows")
	t.Setenv("ADMIN_USERNAME", "admin")
	t.Setenv("ADMIN_PASSWORD", "the first password")
	t.Setenv("GRPC_PORT", "not a port")
	var output bytes.Buffer
	log.SetOutput(&output)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	for _, want := range []string{"created admin account admin", "ADMIN_USERNAME and ADMIN_PASSWORD are ignored"} {
		output.Reset()
		if err := run(); err == nil {
			t.Fatal("the server started without a port")
		}
		if !strings.Contains(output.String(), want) || strings.Contains(output.String(), "the first password") {
			t.Errorf("log = %q, want %q", output.String(), want)
		}
	}
}
