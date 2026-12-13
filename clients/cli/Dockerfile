# Test ccopy and build it for Linux and macOS (static binaries, no cgo).
# From the repo root:
#   docker build -f clients/cli/Dockerfile -o dist .
# Produces dist/ccopy-linux-amd64, ccopy-linux-arm64, ccopy-macos-arm64, ccopy-macos-amd64.
FROM golang:1.27-alpine@sha256:116c17d8c68fa18fe4d06e6701246279c4640780f2b45d91282fa33b3bc8e3b1 AS build
WORKDIR /src
COPY clients/cli/ .
ENV CGO_ENABLED=0 GOFLAGS=-buildvcs=false
RUN test -z "$(gofmt -l .)" && go vet ./... && GOOS=darwin go vet ./... && go test ./... \
 && for t in linux/amd64 linux/arm64 darwin/arm64 darwin/amd64; do \
      os=${t%/*}; arch=${t#*/}; name=$os; [ "$os" = darwin ] && name=macos; \
      GOOS=$os GOARCH=$arch go build -trimpath -ldflags="-s -w" -o "/out/ccopy-$name-$arch" . || exit 1; \
    done

FROM scratch
COPY --from=build /out/ /
