package resolve

import (
	"net"
	"testing"
	"time"

	metadatav1 "github.com/SSinghNet/music-contracts/gen/go/music/metadata/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestReconnectsSoonAfterALongOutage(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	listener.Close()

	conn, err := Connect(address)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	client := metadatav1.NewMetadataServiceClient(conn)
	code := func() codes.Code {
		_, err := client.GetTrack(t.Context(), &metadatav1.GetTrackRequest{})
		return status.Code(err)
	}
	for outageEnds := time.Now().Add(16 * time.Second); time.Now().Before(outageEnds); time.Sleep(100 * time.Millisecond) {
		if got := code(); got != codes.Unavailable {
			t.Fatalf("during the outage: %v", got)
		}
	}

	if listener, err = net.Listen("tcp", address); err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer()
	metadatav1.RegisterMetadataServiceServer(server, metadatav1.UnimplementedMetadataServiceServer{})
	go server.Serve(listener)
	defer server.Stop()
	for recovered := time.Now(); code() == codes.Unavailable; time.Sleep(100 * time.Millisecond) {
		if time.Since(recovered) > 7*time.Second {
			t.Fatal("still not connected 7 seconds after the outage")
		}
	}
}
