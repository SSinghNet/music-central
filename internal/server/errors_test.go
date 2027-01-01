package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"regexp"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const calledMethod = "/music.central.v1.CatalogService/ListReleases"

func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var output bytes.Buffer
	log.SetOutput(&output)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return &output
}

func answer(ctx context.Context, work func(context.Context) error) error {
	_, err := translateErrors(ctx, nil, &grpc.UnaryServerInfo{FullMethod: calledMethod}, func(ctx context.Context, _ any) (any, error) { return nil, work(ctx) })
	return err
}

func TestInternalErrorsAreLoggedWithTheIDTheCallerGets(t *testing.T) {
	output := captureLog(t)
	var missing map[string]bool
	seen := map[string]bool{}
	for name, test := range map[string]struct {
		work              func(context.Context) error
		logged, notLogged string
	}{
		"an error": {func(context.Context) error { return errors.New("the disk is full") }, "the disk is full", "goroutine"},
		"a value Postgres refused": {func(context.Context) error {
			return fmt.Errorf("save: %w", &pgconn.PgError{Severity: "ERROR", Code: "22P02", Message: `invalid input syntax for type uuid: "a secret"`})
		}, "SQLSTATE 22P02", "a secret"},
		"a panic":                    {func(context.Context) error { missing["a"] = true; return nil }, "panic: assignment to entry in nil map", "a secret"},
		"a panic with its own value": {func(context.Context) error { panic("a secret") }, "panic: a value of type string", "a secret"},
	} {
		output.Reset()
		err := answer(t.Context(), test.work)
		found := regexp.MustCompile(`^internal error ([A-Z2-7]{8})$`).FindStringSubmatch(status.Convert(err).Message())
		if status.Code(err) != codes.Internal || found == nil || seen[found[1]] {
			t.Errorf("%s: answer = %v", name, err)
			continue
		}
		seen[found[1]] = true
		got := output.String()
		if !strings.Contains(got, " "+calledMethod+": "+found[1]+" after 0s: ") || !strings.Contains(got, test.logged) || strings.Contains(got, test.notLogged) {
			t.Errorf("%s: log = %q", name, got)
		}
		if strings.HasPrefix(name, "a panic") && !strings.Contains(got, "errors_test.go") {
			t.Errorf("%s: no stack in %q", name, got)
		}
	}
}

func TestOnlyCallsThatUsedTheWholeTimeAreLoggedAsStopped(t *testing.T) {
	output := captureLog(t)
	wait := func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }
	for name, test := range map[string]struct {
		limit time.Duration
		work  func(context.Context) error
		code  codes.Code
		log   string
	}{
		"our limit":             {time.Hour, wait, codes.DeadlineExceeded, "stopped after 30s"},
		"our limit, translated": {time.Hour, func(ctx context.Context) error { <-ctx.Done(); return status.Error(codes.Unavailable, "down") }, codes.Unavailable, "stopped after 30s"},
		"the caller's limit":    {time.Second, wait, codes.DeadlineExceeded, ""},
		"a refusal":             {time.Hour, func(context.Context) error { return status.Error(codes.NotFound, "release not found") }, codes.NotFound, ""},
	} {
		synctest.Test(t, func(t *testing.T) {
			output.Reset()
			ctx, cancel := context.WithTimeout(t.Context(), test.limit)
			defer cancel()
			if err := answer(ctx, test.work); status.Code(err) != test.code {
				t.Errorf("%s: answer = %v, want %v", name, err, test.code)
			}
			if got := output.String(); (got == "") != (test.log == "") || !strings.Contains(got, test.log) {
				t.Errorf("%s: log = %q, want %q", name, got, test.log)
			}
		})
	}
}

func TestAPanicInAStreamIsAnInternalError(t *testing.T) {
	output := captureLog(t)
	err := recoverStream(nil, nil, &grpc.StreamServerInfo{FullMethod: "/test.Things/Watch"}, func(any, grpc.ServerStream) error { panic("broken") })
	if status.Code(err) != codes.Internal || !strings.Contains(output.String(), "/test.Things/Watch: ") {
		t.Errorf("answer = %v, log = %q", err, output)
	}
}
