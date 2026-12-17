# utila-grpc-app

A proxyless gRPC Greeter service and client for **Google Cloud Service Mesh** (xDS), written in Go with grpc-go 1.86.

Deployment (Terraform and Kubernetes manifests, reconciled by Argo CD) lives in the companion repo, [utila-gitops](https://github.com/liranZiv27/utila-gitops).

## Layout

| Path | What it is |
|---|---|
| [`cmd/server/server.go`](cmd/server/server.go) | Greeter server. `SayHello` on **:50051**, created with `xds.NewGRPCServer`, so its listener config (and mTLS, if a policy is set) comes from the mesh over xDS. |
| [`cmd/client/client.go`](cmd/client/client.go) | Client that dials `xds:///helloworld.grpc-mesh.svc.cluster.local:50051` and calls `SayHello` in a loop, logging which pod answered. |
| [`proto/helloworld`](proto/helloworld) | Service definition and generated code. The reply carries `served_by` (the server pod name) so load balancing is visible. |
| [`Dockerfile`](Dockerfile) | Multi-stage build; one distroless, non-root image holding `/server` (default) and `/client`. |
| [`cloudbuild.yaml`](cloudbuild.yaml) | Vet, test, build and push to Artifact Registry on Cloud Build. |
| [`scripts/release.sh`](scripts/release.sh) | Build on Cloud Build, then bump `image.tag` in the GitOps repo's Helm values; Argo CD rolls it out. |

## How it works

```
 client pod                         Cloud Service Mesh                   server pods (x3)
 ┌────────────────────┐  xDS (ADS)  ┌─────────────────────┐   xDS (LDS)  ┌──────────────────────┐
 │ grpc-go xds resolver│◀──────────▶│ trafficdirector.     │◀────────────▶│ xds.NewGRPCServer    │
 │ + round_robin LB   │             │ googleapis.com       │              │ :50051               │
 └─────────┬──────────┘             └─────────────────────┘              └──────────────────────┘
           │  direct HTTP/2 to each pod IP, one subchannel per endpoint (no sidecar, no kube-proxy)
           └────────────────────────────────────────────────────────────────────▶
```

1. An init container (`td-grpc-bootstrap`) writes the xDS bootstrap file; the app finds it through `GRPC_XDS_BOOTSTRAP`.
2. The client's `xds:///` target makes grpc-go ask the mesh for listener, route, cluster and endpoint resources. It opens a connection to **every** healthy server pod and balances requests across them, so the long-lived HTTP/2 connection problem of DNS + kube-proxy goes away.
3. The server uses `xds.NewGRPCServer`. It serves only once the mesh has sent its listener configuration. Health (on the plaintext admin port **:8080**) follows that serving mode, so a pod is Ready only when the mesh has configured it.
4. Both sides use xDS credentials with an insecure fallback, so mTLS can be turned on from the mesh without a code change.

The admin port also serves gRPC reflection, channelz and CSDS, so the xDS config a pod received can be dumped live:

```bash
kubectl -n grpc-mesh port-forward deploy/greeter-server 8080
grpcurl -plaintext localhost:8080 envoy.service.status.v3.ClientStatusDiscoveryService/FetchClientStatus
```

## Build and test

```bash
go test ./...
```

```bash
docker build -t greeter .
```

Or with no local Docker, on Cloud Build:

```bash
scripts/release.sh <project-id> ../utila-gitops
```

## Regenerating the protobuf code

```bash
protoc --go_out=. --go_opt=paths=source_relative \
  --go-grpc_out=. --go-grpc_opt=paths=source_relative proto/helloworld/helloworld.proto
```
