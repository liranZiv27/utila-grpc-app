# syntax=docker/dockerfile:1
# One image, two binaries: /server (default) and /client.
# Cross-compiles on the build host's platform for any target platform.
FROM --platform=$BUILDPLATFORM golang:1.26 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
ARG TARGETOS TARGETARCH
ARG VERSION=dev
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /out/server ./cmd/server && \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w" -o /out/client ./cmd/client

FROM gcr.io/distroless/static-debian12:nonroot
ARG VERSION=dev
LABEL org.opencontainers.image.source="https://github.com/liranZiv27/utila-grpc-app" \
      org.opencontainers.image.version="${VERSION}"
COPY --from=build /out/server /out/client /
# 65532 is the distroless "nonroot" user; numeric so runAsNonRoot can verify it.
USER 65532:65532
EXPOSE 50051 8080
ENTRYPOINT ["/server"]
