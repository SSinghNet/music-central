package imagestest

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/netip"
	"os"
	"testing"

	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/google/uuid"

	"github.com/SSinghNet/music-central/internal/database"
	"github.com/SSinghNet/music-central/internal/images"
)

const endpointVariable = "TEST_S3_ENDPOINT"

func Open(t testing.TB, pool *database.Pool) (library *images.Library, publicURL string) {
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
	t.Cleanup(func() { removeBucket(t, endpoint, bucket) })
	return images.NewLibrary(pool, storage, images.NewFetcher(Anywhere)), publicURL
}

func removeBucket(t testing.TB, endpoint, bucket string) {
	ctx := context.WithoutCancel(t.Context())
	client := s3.New(s3.Options{
		Region: "us-east-1", BaseEndpoint: &endpoint, UsePathStyle: true,
		Credentials: credentials.NewStaticCredentialsProvider(os.Getenv("TEST_S3_ACCESS_KEY_ID"), os.Getenv("TEST_S3_SECRET_ACCESS_KEY"), ""),
	})
	objects := s3.NewListObjectsV2Paginator(client, &s3.ListObjectsV2Input{Bucket: &bucket})
	for objects.HasMorePages() {
		page, err := objects.NextPage(ctx)
		if err != nil {
			t.Error(err)
			return
		}
		for _, object := range page.Contents {
			if _, err := client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: &bucket, Key: object.Key}); err != nil {
				t.Error(err)
			}
		}
	}
	if _, err := client.DeleteBucket(ctx, &s3.DeleteBucketInput{Bucket: &bucket}); err != nil {
		t.Error(err)
	}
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
