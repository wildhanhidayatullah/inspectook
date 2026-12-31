# syntax=docker/dockerfile:1

ARG GO_VERSION=1.27.5

# Build on the native builder platform, then cross-compile for the target image.
FROM --platform=$BUILDPLATFORM golang:${GO_VERSION}-bookworm AS builder

WORKDIR /src

# Keep dependency downloads in a separate layer, so source changes do not invalidate the module-download cache.
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download

COPY . .

ARG TARGETOS
ARG TARGETARCH

# Run checks using the builder's native platform, then create static binaries for the requested target platform.
RUN --mount=type=cache,target=/root/.cache/go-build \
  test -z "$(gofmt -l ./cmd ./internal ./migrations ./tests)" && \
  go vet ./... && \
  go test ./... && \
  mkdir -p /out && \
  CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath -ldflags="-s -w -buildid" -o /out/dashboard ./cmd/dashboard && \
  CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath -ldflags="-s -w -buildid" -o /out/receiver ./cmd/receiver && \
  CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath -ldflags="-s -w -buildid" -o /out/migrate ./cmd/migrate && \
  CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath -ldflags="-s -w -buildid" -o /out/healthcheck ./cmd/healthcheck

# The runtime contains only application binaries and the minimal files supplied by Distroless.
# It has no shell, package manager, curl, or wget.
FROM gcr.io/distroless/static-debian13:nonroot AS runtime

WORKDIR /app
COPY --from=builder --chown=65532:65532 /out/ /app/

USER 65532:65532

EXPOSE 8080 8081
STOPSIGNAL SIGTERM

# Compose overrides CMD for receiver and migrate services, reusing this image.
CMD ["/app/dashboard"]