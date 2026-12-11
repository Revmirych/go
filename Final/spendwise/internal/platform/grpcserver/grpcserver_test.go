package grpcserver_test

import (
	"context"
	"net"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"

	"github.com/spendwise/spendwise/internal/platform/grpcserver"
)

func newLocalListener() (net.Listener, error) {
	return net.Listen("tcp", "127.0.0.1:0")
}

func TestCheckHealth(t *testing.T) {
	listener, err := newLocalListener()
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	server := grpc.NewServer()
	healthServer := health.NewServer()
	healthServer.SetServingStatus("", healthpb.HealthCheckResponse_SERVING)
	healthpb.RegisterHealthServer(server, healthServer)

	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)

	if err := grpcserver.CheckHealth(context.Background(), listener.Addr().String()); err != nil {
		t.Fatalf("CheckHealth: %v", err)
	}
}

func TestCheckHealthReportsFailure(t *testing.T) {
	listener, err := newLocalListener()
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	server := grpc.NewServer()
	healthServer := health.NewServer()
	healthServer.SetServingStatus("", healthpb.HealthCheckResponse_NOT_SERVING)
	healthpb.RegisterHealthServer(server, healthServer)

	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)

	if err := grpcserver.CheckHealth(context.Background(), listener.Addr().String()); err == nil {
		t.Fatal("CheckHealth must fail when the service is NOT_SERVING")
	}
}

func TestCheckHealthUnreachableAddress(t *testing.T) {
	if err := grpcserver.CheckHealth(context.Background(), "127.0.0.1:1"); err == nil {
		t.Fatal("CheckHealth must fail for a closed port")
	}
}
