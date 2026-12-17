package main

import (
	"context"
	"net"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/connectivity"
	"google.golang.org/grpc/credentials/insecure"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/test/bufconn"

	pb "github.com/liranZiv27/utila-grpc-app/proto/helloworld/v1"
)

// TestSayHelloOverGRPC exercises the handler through a real gRPC stack
// (in-memory listener), not just the Go method.
func TestSayHelloOverGRPC(t *testing.T) {
	lis := bufconn.Listen(1 << 20)
	srv := grpc.NewServer()
	pb.RegisterGreeterServiceServer(srv, &greeter{hostname: "pod-a"})
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)

	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	reply, err := pb.NewGreeterServiceClient(conn).SayHello(context.Background(), &pb.SayHelloRequest{Name: "Utila"})
	if err != nil {
		t.Fatal(err)
	}
	if reply.GetMessage() != "Hello Utila" || reply.GetServedBy() != "pod-a" {
		t.Fatalf("unexpected reply: %v", reply)
	}
}

func TestHealthStatusFor(t *testing.T) {
	cases := map[connectivity.ServingMode]healthpb.HealthCheckResponse_ServingStatus{
		connectivity.ServingModeServing:    healthpb.HealthCheckResponse_SERVING,
		connectivity.ServingModeNotServing: healthpb.HealthCheckResponse_NOT_SERVING,
		connectivity.ServingModeStarting:   healthpb.HealthCheckResponse_NOT_SERVING,
	}
	for mode, want := range cases {
		if got := healthStatusFor(mode); got != want {
			t.Errorf("healthStatusFor(%v) = %v, want %v", mode, got, want)
		}
	}
}
