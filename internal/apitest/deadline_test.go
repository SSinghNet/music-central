package apitest

import (
	"context"
	"net/http"
	"testing"
	"time"

	metadatav1 "github.com/SSinghNet/music-contracts/gen/go/music/metadata/v1"
	"google.golang.org/grpc"
)

type deadlineRecorder struct {
	metadatav1.MetadataServiceClient
	left time.Duration
}

func (r *deadlineRecorder) Search(ctx context.Context, _ *metadatav1.SearchRequest, _ ...grpc.CallOption) (*metadatav1.SearchResponse, error) {
	if deadline, ok := ctx.Deadline(); ok {
		r.left = time.Until(deadline)
	}
	return &metadatav1.SearchResponse{}, nil
}

func TestClientsCannotExtendTheDeadline(t *testing.T) {
	t.Parallel()
	recorder := &deadlineRecorder{}
	api := Start(t, recorder)
	token := api.Login("admin")
	for asked, most := range map[string]time.Duration{"": 30 * time.Second, "99999999H": 30 * time.Second, "5S": 5 * time.Second} {
		recorder.left = 0
		req, err := http.NewRequestWithContext(t.Context(), "GET", api.URL+"/v1/admin/metadata/search?q=a", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		if asked != "" {
			req.Header.Set("Grpc-Timeout", asked)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 200 || recorder.left <= 0 || recorder.left > most {
			t.Errorf("Grpc-Timeout %q: status %d with %s left", asked, resp.StatusCode, recorder.left)
		}
	}
}
