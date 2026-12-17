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
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/admin"
	"google.golang.org/grpc/connectivity"
	"google.golang.org/grpc/credentials/insecure"
	xdscreds "google.golang.org/grpc/credentials/xds"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/reflection"
	"google.golang.org/grpc/xds"

	pb "github.com/liranZiv27/utila-grpc-app/proto/helloworld/v1"
)

var (
	port      = flag.Int("port", 50051, "port for the xDS-managed Greeter service")
	adminPort = flag.Int("admin_port", 8080, "port for health, admin and reflection (plaintext, not managed by xDS)")
	// drainDelay gives the mesh time to drop this pod from EDS after it goes
	// NOT_SERVING, before connections are closed.
	drainDelay  = flag.Duration("drain_delay", 5*time.Second, "time to keep serving after SIGTERM while the mesh removes the endpoint")
	stopTimeout = flag.Duration("stop_timeout", 20*time.Second, "max time to wait for in-flight RPCs before a hard stop")
	version     = "dev" // set with -ldflags "-X main.version=..."
)

type greeter struct {
	pb.UnimplementedGreeterServiceServer
	hostname string
}

func (g *greeter) SayHello(ctx context.Context, req *pb.SayHelloRequest) (*pb.SayHelloResponse, error) {
	slog.Info("SayHello", "name", req.GetName())
	return &pb.SayHelloResponse{
		Message:  fmt.Sprintf("Hello %s", req.GetName()),
		ServedBy: g.hostname,
	}, nil
}

// healthStatusFor maps the xDS server's serving mode to gRPC health, so the
// pod is Ready only while the mesh has configured its listener.
func healthStatusFor(mode connectivity.ServingMode) healthpb.HealthCheckResponse_ServingStatus {
	if mode == connectivity.ServingModeServing {
		return healthpb.HealthCheckResponse_SERVING
	}
	return healthpb.HealthCheckResponse_NOT_SERVING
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
	healthSrv.SetServingStatus(pb.GreeterService_ServiceDesc.ServiceName, healthpb.HealthCheckResponse_NOT_SERVING)

	// xDS server credentials: use mTLS when the mesh sends a security policy,
	// otherwise fall back to plaintext.
	creds, err := xdscreds.NewServerCredentials(xdscreds.ServerOptions{FallbackCreds: insecure.NewCredentials()})
	if err != nil {
		slog.Error("creating xDS server credentials", "err", err)
		os.Exit(1)
	}

	srv, err := xds.NewGRPCServer(
		grpc.Creds(creds),
		// Recycle connections periodically so long-lived clients also pick up
		// endpoints added later, even outside xDS (defence in depth, gRFC A9).
		grpc.KeepaliveParams(keepalive.ServerParameters{
			MaxConnectionAge:      5 * time.Minute,
			MaxConnectionAgeGrace: 30 * time.Second,
		}),
		grpc.KeepaliveEnforcementPolicy(keepalive.EnforcementPolicy{
			MinTime:             10 * time.Second,
			PermitWithoutStream: true,
		}),
		xds.ServingModeCallback(func(addr net.Addr, args xds.ServingModeChangeArgs) {
			slog.Info("xDS serving mode changed", "addr", addr.String(), "mode", args.Mode.String(), "err", args.Err)
			status := healthStatusFor(args.Mode)
			healthSrv.SetServingStatus("", status)
			healthSrv.SetServingStatus(pb.GreeterService_ServiceDesc.ServiceName, status)
		}),
	)
	if err != nil {
		slog.Error("creating xDS gRPC server", "err", err)
		os.Exit(1)
	}
	pb.RegisterGreeterServiceServer(srv, &greeter{hostname: hostname})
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

	// tcp4 on 0.0.0.0, not "tcp": on a dual-stack host Go reports a "tcp"
	// wildcard listener as [::]:port, and the xDS server asks the control plane
	// for the Listener named after that address
	// (grpc/server?xds.resource.listening_address=[::]:50051). Cloud Service Mesh
	// serves 0.0.0.0:<port>, so the listener would never be found.
	lis, err := net.Listen("tcp4", fmt.Sprintf("0.0.0.0:%d", *port))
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

	// Warn if the control plane never configures the listener: the pod will
	// stay NOT_SERVING (unready). Inspect with the CSDS service on :8080.
	go func() {
		select {
		case <-ctx.Done():
		case <-time.After(30 * time.Second):
			if resp, err := healthSrv.Check(ctx, &healthpb.HealthCheckRequest{}); err == nil &&
				resp.GetStatus() != healthpb.HealthCheckResponse_SERVING {
				slog.Warn("xDS listener still not SERVING after 30s; check CSDS on the admin port and roles/trafficdirector.client")
			}
		}
	}()

	done := make(chan struct{})
	go func() {
		defer close(done)
		<-ctx.Done()
		slog.Info("shutting down", "drain_delay", drainDelay.String())
		healthSrv.Shutdown() // readiness -> NOT_SERVING, endpoint leaves the mesh
		time.Sleep(*drainDelay)
		hardStop := time.AfterFunc(*stopTimeout, srv.Stop)
		srv.GracefulStop() // waits for in-flight RPCs
		hardStop.Stop()
		adminSrv.GracefulStop()
	}()

	slog.Info("xDS Greeter server listening", "addr", lis.Addr().String(), "hostname", hostname, "version", version)
	if err := srv.Serve(lis); err != nil {
		slog.Error("xDS server stopped", "err", err)
		os.Exit(1)
	}
	<-done
	slog.Info("shutdown complete")
}
