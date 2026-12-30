package apitest

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	metadatav1 "github.com/SSinghNet/music-contracts/gen/go/music/metadata/v1"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/grpc"
	"google.golang.org/grpc/test/bufconn"

	"github.com/SSinghNet/music-central/internal/auth"
	"github.com/SSinghNet/music-central/internal/database"
	"github.com/SSinghNet/music-central/internal/database/databasetest"
	"github.com/SSinghNet/music-central/internal/ingest"
	"github.com/SSinghNet/music-central/internal/seed"
	"github.com/SSinghNet/music-central/internal/server"
)

const (
	Password = "correct horse battery"
	Secret   = "a-secret-that-is-only-used-by-tests"
)

var (
	template string
	data     *seed.Data
)

func Main(m *testing.M) {
	os.Exit(run(m))
}

func run(m *testing.M) int {
	serverURL := os.Getenv("TEST_DATABASE_URL")
	if serverURL == "" {
		return m.Run()
	}
	ctx := context.Background()
	address, drop, err := databasetest.Create(ctx, serverURL, "")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer drop()
	if err := prepare(ctx, address); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	template = address
	return m.Run()
}

func prepare(ctx context.Context, address string) error {
	pool, err := database.Open(ctx, address)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := database.Migrate(ctx, pool); err != nil {
		return err
	}
	data, err = seed.Load(ctx, pool, Password)
	return err
}

type API struct {
	t    testing.TB
	URL  string
	Pool *pgxpool.Pool
	Data *seed.Data
	Conn *grpc.ClientConn

	cookie      string
	contentType string
	address     string
}

func Start(t testing.TB, metadata metadatav1.MetadataServiceClient) *API {
	t.Helper()
	return StartWith(t, server.Dependencies{Metadata: metadata, Completer: ingest.Completer{LegacyReviewer: "avery"}})
}

func StartUsing(t testing.TB, configure func(*API, *server.Dependencies)) *API {
	t.Helper()
	pool := databasetest.Open(t, template)
	deps := server.Dependencies{Completer: ingest.Completer{LegacyReviewer: "avery"}}
	configure(&API{t: t, Pool: pool}, &deps)
	return serve(t, pool, deps)
}

func StartWith(t testing.TB, deps server.Dependencies) *API {
	t.Helper()
	return serve(t, databasetest.Open(t, template), deps)
}

func serve(t testing.TB, pool *pgxpool.Pool, deps server.Dependencies) *API {
	t.Helper()
	signer, err := auth.NewSigner(Secret)
	if err != nil {
		t.Fatal(err)
	}
	listener := bufconn.Listen(1 << 20)
	deps.Pool, deps.Signer = pool, signer
	grpcSrv, err := server.NewGRPC(deps)
	if err != nil {
		t.Fatal(err)
	}
	go grpcSrv.Serve(listener)
	t.Cleanup(grpcSrv.Stop)
	conn, err := server.Connect("passthrough:///test",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	gateway, err := server.NewGateway(t.Context(), conn)
	if err != nil {
		t.Fatal(err)
	}
	web := httptest.NewServer(gateway)
	t.Cleanup(web.Close)
	return &API{t: t, URL: web.URL, Pool: pool, Data: data, Conn: conn}
}

type Response struct {
	Status int
	Body   map[string]any
	Raw    string
	Header http.Header
}

func (r Response) Get(path string) any {
	var value any = r.Body
	for _, part := range strings.Split(path, ".") {
		switch current := value.(type) {
		case map[string]any:
			value = current[part]
		case []any:
			var index int
			if _, err := fmt.Sscan(part, &index); err != nil || index >= len(current) {
				return nil
			}
			value = current[index]
		default:
			return nil
		}
	}
	return value
}

func (r Response) Text(path string) string {
	text, _ := r.Get(path).(string)
	return text
}

func (r Response) Len(path string) int {
	items, _ := r.Get(path).([]any)
	return len(items)
}

func (a *API) Call(method, path, token string, body any) Response {
	a.t.Helper()
	var reader io.Reader
	switch body := body.(type) {
	case nil:
	case string:
		reader = strings.NewReader(body)
	default:
		encoded, err := json.Marshal(body)
		if err != nil {
			a.t.Fatal(err)
		}
		reader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(a.t.Context(), method, a.URL+path, reader)
	if err != nil {
		a.t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if a.contentType != "" {
		req.Header.Set("Content-Type", a.contentType)
	}
	if a.address != "" {
		req.Header.Set("X-Forwarded-For", a.address)
	}
	if a.cookie != "" {
		req.Header.Set("Cookie", a.cookie)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		a.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		a.t.Fatal(err)
	}
	out := Response{Status: resp.StatusCode, Raw: string(raw), Header: resp.Header}
	json.Unmarshal(raw, &out.Body)
	return out
}

func (a *API) Expect(status int, method, path, token string, body any) Response {
	a.t.Helper()
	resp := a.Call(method, path, token, body)
	if resp.Status != status {
		a.t.Fatalf("%s %s = %d, want %d: %s", method, path, resp.Status, status, resp.Raw)
	}
	return resp
}

func (a *API) Login(username string) string {
	a.t.Helper()
	return a.Expect(200, "POST", "/v1/auth/login", "", map[string]any{"username": username, "password": Password}).Text("tokens.access_token")
}

func (a *API) Release(key string) string {
	a.t.Helper()
	id, ok := a.Data.Releases[key]
	if !ok {
		a.t.Fatalf("no release fixture named %q", key)
	}
	return id.String()
}
