# syntax=docker/dockerfile:1
FROM --platform=$BUILDPLATFORM golang:1.27-bookworm AS build
ARG VERSION=dev
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags "-s -w -X github.com/kodemillhq/simple-k8s/internal/api.Version=${VERSION}" -o /out/k8s-editor ./cmd/server \
 && mkdir -p /out/data/git

FROM gcr.io/distroless/static-debian12:nonroot
LABEL org.opencontainers.image.licenses="Apache-2.0" \
      org.opencontainers.image.vendor="KodeMill" \
      org.opencontainers.image.url="https://kodemill.com"
COPY --from=build /out/k8s-editor /k8s-editor
COPY --chown=65532:65532 --from=build /out/data /data
COPY migrations /migrations
ENV MIGRATIONS_DIR=/migrations \
    GIT_CACHE_DIR=/data/git \
    LISTEN_ADDR=:8080 \
    K8S_EDITOR_ENV=production
VOLUME /data
EXPOSE 8080
HEALTHCHECK --interval=15s --timeout=5s --start-period=30s --retries=3 CMD ["/k8s-editor", "healthcheck"]
ENTRYPOINT ["/k8s-editor"]
