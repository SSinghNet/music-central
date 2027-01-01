package apitest

import (
	"testing"

	reflection "google.golang.org/grpc/reflection/grpc_reflection_v1"
)

func TestReflectionListsTheServices(t *testing.T) {
	t.Parallel()
	stream, err := reflection.NewServerReflectionClient(Start(t, nil).Conn).ServerReflectionInfo(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := stream.Send(&reflection.ServerReflectionRequest{MessageRequest: &reflection.ServerReflectionRequest_ListServices{}}); err != nil {
		t.Fatal(err)
	}
	answer, err := stream.Recv()
	if err != nil {
		t.Fatal(err)
	}
	equal(t, "services", len(answer.GetListServicesResponse().GetService()), 9)
}
