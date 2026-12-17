// Command client calls Greeter.SayHello through Cloud Service Mesh.
//
// The target uses the xds:/// scheme, so name resolution, endpoint discovery
// and load balancing all come from the Cloud Service Mesh control plane over
// xDS, not from DNS. The client spreads calls over every healthy server pod
// itself (no sidecar), and logs which pod answered each call so the load
// balancing is visible in the logs.
package main

import (
	"context"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	xdscreds "google.golang.org/grpc/credentials/xds"
	_ "google.golang.org/grpc/xds" // registers the xds:/// resolver and xDS balancers

	pb "github.com/liranZiv27/utila-grpc-app/proto/helloworld/v1"
)

var (
	target   = flag.String("target", "xds:///helloworld.grpc-mesh.svc.cluster.local:50051", "xDS target of the Greeter service")
	name     = flag.String("name", "Utila", "name to send in SayHello")
	interval = flag.Duration("interval", 2*time.Second, "delay between calls")
	count    = flag.Int("count", 0, "number of calls to make; 0 means run until stopped")
	timeout  = flag.Duration("timeout", 5*time.Second, "per-call deadline")
)

func main() {
	flag.Parse()
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))

	// Use mTLS if the mesh configures it, otherwise plaintext.
	creds, err := xdscreds.NewClientCredentials(xdscreds.ClientOptions{FallbackCreds: insecure.NewCredentials()})
	if err != nil {
		slog.Error("creating xDS client credentials", "err", err)
		os.Exit(1)
	}

	conn, err := grpc.NewClient(*target, grpc.WithTransportCredentials(creds))
	if err != nil {
		slog.Error("creating client", "target", *target, "err", err)
		os.Exit(1)
	}
	defer func() {
		if err := conn.Close(); err != nil {
			slog.Warn("closing connection", "err", err)
		}
	}()
	client := pb.NewGreeterServiceClient(conn)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	servedBy := map[string]int{}
	ticker := time.NewTicker(*interval)
	defer ticker.Stop()
	for i := 1; *count == 0 || i <= *count; i++ {
		callCtx, cancel := context.WithTimeout(ctx, *timeout)
		reply, err := client.SayHello(callCtx, &pb.SayHelloRequest{Name: *name}, grpc.WaitForReady(true))
		cancel()
		if err != nil {
			slog.Error("SayHello failed", "call", i, "err", err)
		} else {
			servedBy[reply.GetServedBy()]++
			slog.Info("SayHello", "call", i, "message", reply.GetMessage(), "served_by", reply.GetServedBy(), "distribution", servedBy)
		}

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
