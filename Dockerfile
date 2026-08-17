# syntax=docker/dockerfile:1
# Build stage: use a pinned Go 1.26 image (no "latest") that supports both
# amd64 and arm64 via buildx cross-compilation.
FROM --platform=$BUILDPLATFORM golang:1.26 AS builder

ARG TARGETOS=linux
ARG TARGETARCH=amd64

WORKDIR /src

# Cache module downloads. The project is stdlib-only, so this is effectively a
# no-op, but keeps the layer cache shape stable.
COPY go.mod ./
RUN go mod download

COPY . .

ENV CGO_ENABLED=0
RUN GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath -ldflags="-s -w" -o /out/goldrecon ./cmd/goldrecon

# Runtime stage: minimal static image, no shell, no toolchain. Only the binary
# is copied in and set as the entrypoint. This is a CLI tool, so no ports are
# exposed.
FROM gcr.io/distroless/static-debian12:nonroot

COPY --from=builder /out/goldrecon /usr/local/bin/goldrecon

ENTRYPOINT ["/usr/local/bin/goldrecon"]
