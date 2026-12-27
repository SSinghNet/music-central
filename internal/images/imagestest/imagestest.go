package imagestest

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/netip"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SSinghNet/music-central/internal/images"
)

const endpointVariable = "TEST_S3_ENDPOINT"

func Open(t testing.TB, pool *pgxpool.Pool) (library *images.Library, publicURL string) {
	t.Helper()
	endpoint := os.Getenv(endpointVariable)
	if endpoint == "" {
		if os.Getenv("CI") != "" {
			t.Fatalf("%s is not set", endpointVariable)
		}
		t.Skipf("%s is not set", endpointVariable)
	}
	bucket := "test-" + uuid.NewString()
	publicURL = endpoint + "/" + bucket
	storage, err := images.NewStorage(images.Config{
		Bucket: bucket, Endpoint: endpoint, AccessKeyID: os.Getenv("TEST_S3_ACCESS_KEY_ID"), SecretKey: os.Getenv("TEST_S3_SECRET_ACCESS_KEY"), PublicURL: publicURL,
	})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := storage.SetUpBucket(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	return images.NewLibrary(pool, storage, images.NewFetcher(Anywhere)), publicURL
}

func Anywhere(netip.AddrPort) bool { return true }

func PNG(t testing.TB, width, height int, fill color.Color) []byte {
	t.Helper()
	picture := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			picture.Set(x, y, fill)
		}
	}
	var out bytes.Buffer
	if err := png.Encode(&out, picture); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func Get(t testing.TB, address string) (int, []byte, http.Header) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, address, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, body, resp.Header
}
