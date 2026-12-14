# syntax=docker.io/docker/dockerfile:1.19.0@sha256:b6afd42430b15f2d2a4c5a02b919e98a525b785b1aaff16747d2f623364e39b6

FROM docker.io/library/golang:1.26.12-alpine3.24@sha256:331a6c8bb44067c328e5bf9b1dece056b1583432ece8f14fd160166c12fc98ef AS build
ENV GOTOOLCHAIN=local
ARG VERSION=dev
WORKDIR /workspace

COPY libs/go/controlplaneapi/go.mod libs/go/controlplaneapi/go.mod
COPY libs/go/controlplaneclient/go.mod libs/go/controlplaneclient/go.mod
COPY libs/go/grpcserver/go.mod libs/go/grpcserver/go.mod
COPY libs/go/httpserver/go.mod libs/go/httpserver/go.mod
COPY libs/go/internalrpcauth/go.mod libs/go/internalrpcauth/go.mod
COPY libs/go/objectstorage/go.mod libs/go/objectstorage/go.mod
COPY libs/go/observability/go.mod libs/go/observability/go.mod
COPY libs/go/runtimecontract/go.mod libs/go/runtimecontract/go.mod
COPY libs/go/securefile/go.mod libs/go/securefile/go.mod
COPY libs/go/serviceruntime/go.mod libs/go/serviceruntime/go.mod
COPY services/jobs/session-archive/go.mod services/jobs/session-archive/go.sum services/jobs/session-archive/
WORKDIR /workspace/services/jobs/session-archive
RUN go mod download

WORKDIR /workspace
COPY libs/go/controlplaneapi/ libs/go/controlplaneapi/
COPY libs/go/controlplaneclient/ libs/go/controlplaneclient/
COPY libs/go/grpcserver/ libs/go/grpcserver/
COPY libs/go/httpserver/ libs/go/httpserver/
COPY libs/go/internalrpcauth/ libs/go/internalrpcauth/
COPY libs/go/objectstorage/ libs/go/objectstorage/
COPY libs/go/observability/ libs/go/observability/
COPY libs/go/runtimecontract/ libs/go/runtimecontract/
COPY libs/go/securefile/ libs/go/securefile/
COPY libs/go/serviceruntime/ libs/go/serviceruntime/
COPY services/jobs/session-archive/ services/jobs/session-archive/
WORKDIR /workspace/services/jobs/session-archive
RUN test "$(go env GOVERSION)" = "go1.26.12"
RUN --mount=type=tmpfs,target=/tmp,size=4294967296 \
    export GOCACHE=/tmp/go-build-cache GOTMPDIR=/tmp/go-tmp GOMAXPROCS=2 GOMEMLIMIT=768MiB \
 && mkdir -p "$GOCACHE" "$GOTMPDIR" \
 && CGO_ENABLED=0 GOOS=linux go build -p=1 -trimpath -buildvcs=false \
    -ldflags="-s -w -X main.version=${VERSION}" \
    -o /out/session-archive ./cmd/session-archive \
 && CGO_ENABLED=0 GOOS=linux go build -p=1 -trimpath -buildvcs=false \
    -ldflags="-s -w" -o /out/workspace-reader ./cmd/workspace-reader \
 && CGO_ENABLED=0 GOOS=linux go build -p=1 -trimpath -buildvcs=false \
    -ldflags="-s -w" -o /out/workspace-writer ./cmd/workspace-writer

FROM gcr.io/distroless/static-debian12:nonroot@sha256:f5b485ea962d9bd1186b2f6b3a061191539b905b82ec395de78cbfae51f20e35 AS runtime
COPY --from=build --chmod=0555 /out/session-archive /usr/local/bin/session-archive
COPY --from=build --chmod=0555 /out/workspace-reader /usr/local/bin/workspace-reader
COPY --from=build --chmod=0555 /out/workspace-writer /usr/local/bin/workspace-writer
USER 10001:10001
ENTRYPOINT ["/usr/local/bin/session-archive"]
