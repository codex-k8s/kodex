# syntax=docker.io/docker/dockerfile:1.19.0@sha256:b6afd42430b15f2d2a4c5a02b919e98a525b785b1aaff16747d2f623364e39b6

FROM docker.io/library/golang:1.26.12-alpine3.24@sha256:331a6c8bb44067c328e5bf9b1dece056b1583432ece8f14fd160166c12fc98ef AS build
ENV GOTOOLCHAIN=local
ARG VERSION=dev
WORKDIR /workspace

COPY libs/go/controlplaneapi/ libs/go/controlplaneapi/
COPY libs/go/controlplaneclient/ libs/go/controlplaneclient/
COPY libs/go/credentialfs/ libs/go/credentialfs/
COPY libs/go/emailbridgeapi/ libs/go/emailbridgeapi/
COPY libs/go/grpcserver/ libs/go/grpcserver/
COPY libs/go/httpserver/ libs/go/httpserver/
COPY libs/go/internalrpcauth/ libs/go/internalrpcauth/
COPY libs/go/integrationpackage/ libs/go/integrationpackage/
COPY libs/go/repositorybundle/ libs/go/repositorybundle/
COPY libs/go/observability/ libs/go/observability/
COPY libs/go/serviceruntime/ libs/go/serviceruntime/
COPY libs/go/securefile/ libs/go/securefile/
COPY libs/go/sshcompose/ libs/go/sshcompose/
COPY libs/go/secretbrokerapi/ libs/go/secretbrokerapi/
COPY libs/go/managedkubernetes/ libs/go/managedkubernetes/
COPY libs/go/managedssh/ libs/go/managedssh/
COPY services/external/integration-gateway/ services/external/integration-gateway/

WORKDIR /workspace/services/external/integration-gateway
RUN test "$(go env GOVERSION)" = "go1.26.12"
RUN go mod download
RUN --mount=type=tmpfs,target=/tmp,size=4294967296 \
    export GOCACHE=/tmp/go-build-cache GOTMPDIR=/tmp/go-tmp GOMAXPROCS=2 GOMEMLIMIT=768MiB \
 && mkdir -p "$GOCACHE" "$GOTMPDIR" \
 && CGO_ENABLED=0 GOOS=linux go build -p=1 -trimpath -buildvcs=false \
    -ldflags="-s -w -X main.version=${VERSION}" \
    -o /out/integration-gateway ./cmd/integration-gateway

FROM build AS synthetic-build
RUN --mount=type=tmpfs,target=/tmp,size=4294967296 \
    export GOCACHE=/tmp/go-build-cache GOTMPDIR=/tmp/go-tmp GOMAXPROCS=2 GOMEMLIMIT=768MiB \
 && mkdir -p "$GOCACHE" "$GOTMPDIR" \
 && CGO_ENABLED=0 GOOS=linux go build -p=1 -trimpath -buildvcs=false \
    -ldflags="-s -w -X main.version=${VERSION}" \
    -o /out/integration-synthetic ./cmd/integration-synthetic

FROM docker.io/library/alpine:3.23@sha256:fd791d74b68913cbb027c6546007b3f0d3bc45125f797758156952bc2d6daf40 AS runtime-base
RUN apk add --no-cache git=2.52.1-r0 ca-certificates && \
    addgroup -g 10001 kodex && adduser -D -H -u 10001 -G kodex kodex

# Существующий тестовый adapter имеет отдельный образ и не попадает в gateway.
FROM runtime-base AS synthetic
COPY --from=synthetic-build --chmod=0555 /out/integration-synthetic /usr/local/bin/integration-synthetic
USER 10001:10001
ENTRYPOINT ["/usr/local/bin/integration-synthetic"]

FROM runtime-base AS runtime
COPY --from=build --chmod=0555 /out/integration-gateway /usr/local/bin/integration-gateway
USER 10001:10001
ENTRYPOINT ["/usr/local/bin/integration-gateway"]
