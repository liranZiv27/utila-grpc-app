// Command server is a proxyless gRPC server for Cloud Service Mesh.
//
// The Greeter service listens on :50051 through xds.NewGRPCServer, so its
// listener configuration (and, if configured, mTLS) comes from the Cloud
// Service Mesh control plane over xDS. The xDS bootstrap file is located with
// the GRPC_XDS_BOOTSTRAP environment variable, which is written by the
// td-grpc-bootstrap init container.
//
// A second, plain gRPC server on :8080 serves health checks, admin (CSDS and
// channelz) and reflection. It is kept off the xDS listener on purpose: the
// kubelet and operators must be able to reach it even when the xDS server is
// in NOT_SERVING mode.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"syscall"

	"google.golang.org/grpc"
	"google.golang.org/grpc/admin"
	"google.golang.org/grpc/connectivity"
	"google.golang.org/grpc/credentials/insecure"
	xdscreds "google.golang.org/grpc/credentials/xds"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/reflection"
	"google.golang.org/grpc/xds"

	pb "github.com/liranZiv27/utila-grpc-app/proto/helloworld"
)

var (
	port      = flag.Int("port", 50051, "port for the xDS-managed Greeter service")
	adminPort = flag.Int("admin_port", 8080, "port for health, admin and reflection (plaintext, not managed by xDS)")
)

type greeter struct {
	pb.UnimplementedGreeterServer
	hostname string
}

func (g *greeter) SayHello(ctx context.Context, req *pb.HelloRequest) (*pb.HelloReply, error) {
	slog.Info("SayHello", "name", req.GetName())
	return &pb.HelloReply{
		Message:  fmt.Sprintf("Hello %s", req.GetName()),
		ServedBy: g.hostname,
	}, nil
}

func main() {
	flag.Parse()
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	hostname, _ := os.Hostname()
	if os.Getenv("GRPC_XDS_BOOTSTRAP") == "" && os.Getenv("GRPC_XDS_BOOTSTRAP_CONFIG") == "" {
		slog.Error("no xDS bootstrap: set GRPC_XDS_BOOTSTRAP to the file written by td-grpc-bootstrap")
		os.Exit(1)
	}

	// Health starts NOT_SERVING and follows the xDS server's serving mode, so
	// the pod only becomes Ready once the control plane has configured it.
	healthSrv := health.NewServer()
	healthSrv.SetServingStatus("", healthpb.HealthCheckResponse_NOT_SERVING)
	healthSrv.SetServingStatus(pb.Greeter_ServiceDesc.ServiceName, healthpb.HealthCheckResponse_NOT_SERVING)

	// xDS server credentials: use mTLS when the mesh sends a security policy,
	// otherwise fall back to plaintext.
	creds, err := xdscreds.NewServerCredentials(xdscreds.ServerOptions{FallbackCreds: insecure.NewCredentials()})
	if err != nil {
		slog.Error("creating xDS server credentials", "err", err)
		os.Exit(1)
	}

	srv, err := xds.NewGRPCServer(
		grpc.Creds(creds),
		xds.ServingModeCallback(func(addr net.Addr, args xds.ServingModeChangeArgs) {
			slog.Info("xDS serving mode changed", "addr", addr.String(), "mode", args.Mode.String(), "err", args.Err)
			status := healthpb.HealthCheckResponse_NOT_SERVING
			if args.Mode == connectivity.ServingModeServing {
				status = healthpb.HealthCheckResponse_SERVING
			}
			healthSrv.SetServingStatus("", status)
			healthSrv.SetServingStatus(pb.Greeter_ServiceDesc.ServiceName, status)
		}),
	)
	if err != nil {
		slog.Error("creating xDS gRPC server", "err", err)
		os.Exit(1)
	}
	pb.RegisterGreeterServer(srv, &greeter{hostname: hostname})
	healthpb.RegisterHealthServer(srv, healthSrv)

	adminSrv := grpc.NewServer()
	healthpb.RegisterHealthServer(adminSrv, healthSrv)
	reflection.Register(adminSrv)
	cleanup, err := admin.Register(adminSrv) // CSDS + channelz, for debugging xDS state
	if err != nil {
		slog.Error("registering admin services", "err", err)
		os.Exit(1)
	}
	defer cleanup()

	lis, err := net.Listen("tcp", fmt.Sprintf("0.0.0.0:%d", *port))
	if err != nil {
		slog.Error("listen", "port", *port, "err", err)
		os.Exit(1)
	}
	adminLis, err := net.Listen("tcp", fmt.Sprintf("0.0.0.0:%d", *adminPort))
	if err != nil {
		slog.Error("listen", "port", *adminPort, "err", err)
		os.Exit(1)
	}

	go func() {
		slog.Info("admin server listening", "addr", adminLis.Addr().String())
		if err := adminSrv.Serve(adminLis); err != nil {
			slog.Error("admin server stopped", "err", err)
		}
	}()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		slog.Info("shutting down")
		healthSrv.Shutdown()
		srv.GracefulStop()
		adminSrv.GracefulStop()
	}()

	slog.Info("xDS Greeter server listening", "addr", lis.Addr().String(), "hostname", hostname)
	if err := srv.Serve(lis); err != nil {
		slog.Error("xDS server stopped", "err", err)
		os.Exit(1)
	}
}
