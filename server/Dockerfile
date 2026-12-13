# syntax=docker/dockerfile:1
# Build from the repository root:  docker build -f server/Dockerfile -t crosscopypaste .

# The web UI (webui/), built once for every platform.
FROM --platform=$BUILDPLATFORM node:26-alpine@sha256:86e5f875d14818ce8131f24a3e8936c20694140045b8f03b645e60534852424e AS webui
ENV NG_CLI_ANALYTICS=false npm_config_update_notifier=false npm_config_fund=false npm_config_audit=false
WORKDIR /webui
COPY webui/package.json webui/package-lock.json ./
RUN npm ci
COPY webui/ ./
RUN npx ng build

FROM --platform=$BUILDPLATFORM golang:1.27-alpine@sha256:116c17d8c68fa18fe4d06e6701246279c4640780f2b45d91282fa33b3bc8e3b1 AS build
ARG TARGETOS TARGETARCH
ARG VERSION=dev
# The apps the release has ("windows,macos,android,cli"), for their update
# notices; "" for all.
ARG APPS=
WORKDIR /src
COPY server/go.mod server/go.sum ./
RUN go mod download
COPY server/cmd/ ./cmd/
COPY server/internal/ ./internal/
COPY --from=webui /webui/dist/ ./internal/webui/web/
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w -X main.version=${VERSION} -X main.apps=${APPS}" -o /out/ccopy-server ./cmd/ccopy-server \
 && mkdir -p /out/data && chmod 700 /out/data

# Nothing in the final image but the binary: no shell, no package manager.
FROM scratch
COPY --from=build /out/ccopy-server /ccopy-server
COPY --from=build --chown=99:100 /out/data /data
ENV CCOPY_DATA_DIR=/data
EXPOSE 8443
VOLUME /data
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 CMD ["/ccopy-server", "healthcheck"]
ENTRYPOINT ["/ccopy-server"]

LABEL org.opencontainers.image.title="CrossCopyPaste" \
      org.opencontainers.image.description="Self-hosted clipboard relay for text, end-to-end encrypted, with a web UI" \
      org.opencontainers.image.source="https://github.com/DenocyteLab/CrossCopyPaste" \
      org.opencontainers.image.licenses="AGPL-3.0-only"
