# utila-grpc-app

[![ci](https://github.com/liranZiv27/utila-grpc-app/actions/workflows/ci.yaml/badge.svg)](https://github.com/liranZiv27/utila-grpc-app/actions/workflows/ci.yaml)

A proxyless gRPC `GreeterService` and client for **Google Cloud Service Mesh** (xDS), written in Go with grpc-go 1.86.

Deployment (Terraform, the Helm chart reconciled by Argo CD), the technical write-up and the evidence live in the companion repo, [utila-gitops](https://github.com/liranZiv27/utila-gitops).

## Layout

| Path | What it is |
|---|---|
| [`cmd/server/server.go`](cmd/server/server.go) | Greeter server. `SayHello` on **:50051**, created with `xds.NewGRPCServer`, so its listener config (and mTLS, if a policy is set) comes from the mesh over xDS. |
| [`cmd/client/client.go`](cmd/client/client.go) | Client that dials `xds:///helloworld.grpc-mesh.svc.cluster.local:50051` and calls `SayHello` in a loop, logging which pod answered. |
| [`proto/helloworld/v1`](proto/helloworld/v1) | Service definition (`helloworld.v1.GreeterService`) and generated code, managed with [buf](buf.yaml). The response carries `served_by` (the server pod name) so load balancing is visible. |
| [`Dockerfile`](Dockerfile) | Multi-stage, cross-platform build; one distroless, non-root image holding `/server` (default) and `/client`, with the version stamped in. |
| [`.github/workflows/ci.yaml`](.github/workflows/ci.yaml) | golangci-lint, race tests, govulncheck, buf lint, image build and Trivy scan. On merge to `main`, `deploy-dev` pushes `greeter:<sha>` (keyless, Workload Identity Federation) and commits the tag to the GitOps repo's dev values, so **every merge deploys to dev**. Prod is promoted manually from the GitOps repo. Actions are pinned by SHA. |
| [`cloudbuild.yaml`](cloudbuild.yaml) | Vet, test, build and push to Artifact Registry on Cloud Build. |
| [`scripts/release.sh`](scripts/release.sh) | Break-glass manual deploy to dev through Cloud Build, for when GitHub Actions is unavailable. |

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
3. The server uses `xds.NewGRPCServer`. It serves only once the mesh has sent its listener configuration. Health (on the plaintext admin port **:8080**) follows that serving mode, so a pod is Ready only when the mesh has configured it. If that hasn't happened after 30s, it logs a warning pointing at CSDS and IAM.
4. On SIGTERM the server reports NOT_SERVING, keeps serving for `--drain_delay` while the mesh removes the endpoint, then drains in-flight RPCs (with a hard-stop budget). `MaxConnectionAge` recycles connections every 5 minutes as defence in depth (gRFC A9).
5. Both sides use xDS credentials with an insecure fallback, so mTLS can be turned on from the mesh without a code change.

The admin port also serves gRPC reflection, channelz and CSDS, so the xDS config a pod received can be dumped live:

```bash
kubectl -n grpc-mesh port-forward deploy/greeter-server 8080
grpcurl -plaintext localhost:8080 envoy.service.status.v3.ClientStatusDiscoveryService/FetchClientStatus
```

## Build and test

```bash
go test -race ./...
```

```bash
golangci-lint run ./... && buf lint
```

```bash
docker build -t greeter .
```

Deploying is automatic: merge to `main` and CI ships the image to dev. Promotion to prod is a reviewed pull request in the GitOps repo; see its [delivery pipeline](https://github.com/liranZiv27/utila-gitops#delivery-pipeline).

## Regenerating the protobuf code

```bash
buf generate
```
