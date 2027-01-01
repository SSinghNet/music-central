package apitest

import (
	"context"
	"testing"

	pb "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	metadatav1 "github.com/SSinghNet/music-contracts/gen/go/music/metadata/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type panickingMetadata struct {
	metadatav1.MetadataServiceClient
}

func (panickingMetadata) Search(context.Context, *metadatav1.SearchRequest, ...grpc.CallOption) (*metadatav1.SearchResponse, error) {
	panic("broken")
}

func TestAPanicInAMethodLeavesTheServerRunning(t *testing.T) {
	t.Parallel()
	api := Start(t, panickingMetadata{})
	admin := api.Login("admin")
	equal(t, "code over HTTP", api.Expect(500, "GET", "/v1/admin/metadata/search?q=x", admin, nil).Get("code"), 13)
	ctx := metadata.AppendToOutgoingContext(t.Context(), "authorization", "Bearer "+admin)
	_, err := pb.NewAdminServiceClient(api.Conn).SearchMetadata(ctx, &pb.SearchMetadataRequest{Q: "x"})
	equal(t, "code over gRPC", status.Code(err), codes.Internal)
	api.Expect(200, "GET", "/healthz", "", nil)
}
