# syntax=docker.io/docker/dockerfile:1.19.0@sha256:b6afd42430b15f2d2a4c5a02b919e98a525b785b1aaff16747d2f623364e39b6

FROM docker.io/library/golang:1.26.12-alpine3.24@sha256:331a6c8bb44067c328e5bf9b1dece056b1583432ece8f14fd160166c12fc98ef AS build

ENV GOTOOLCHAIN=local

ARG VERSION=dev

WORKDIR /workspace

COPY libs/go/grpcserver/go.mod libs/go/grpcserver/go.mod
COPY libs/go/httpserver/go.mod libs/go/httpserver/go.mod
COPY libs/go/objectstorage/go.mod libs/go/objectstorage/go.mod
COPY libs/go/observability/go.mod libs/go/observability/go.mod
COPY libs/go/securefile/go.mod libs/go/securefile/go.mod
COPY libs/go/serviceruntime/go.mod libs/go/serviceruntime/go.mod
COPY services/jobs/backup-controller/go.mod services/jobs/backup-controller/go.sum services/jobs/backup-controller/

WORKDIR /workspace/services/jobs/backup-controller

RUN test "$(go env GOVERSION)" = "go1.26.12"
RUN go mod download

WORKDIR /workspace

COPY libs/go/grpcserver/ libs/go/grpcserver/
COPY libs/go/httpserver/ libs/go/httpserver/
COPY libs/go/objectstorage/ libs/go/objectstorage/
COPY libs/go/observability/ libs/go/observability/
COPY libs/go/securefile/ libs/go/securefile/
COPY libs/go/serviceruntime/ libs/go/serviceruntime/
COPY services/jobs/backup-controller/ services/jobs/backup-controller/

WORKDIR /workspace/services/jobs/backup-controller

RUN --mount=type=tmpfs,target=/tmp,size=4294967296 \
    export GOCACHE=/tmp/go-build-cache GOTMPDIR=/tmp/go-tmp \
 && mkdir -p "$GOCACHE" "$GOTMPDIR" \
 && CGO_ENABLED=0 GOOS=linux go build -trimpath -buildvcs=false \
    -ldflags="-s -w -X main.version=${VERSION}" \
    -o /out/backup-controller ./cmd/backup-controller

FROM docker.io/library/postgres:18.3-alpine3.23@sha256:54451ecb8ab38c24c3ec123f2fd501303a3a1856a5c66e98cecf2460d5e1e9d7 AS runtime

COPY --from=build --chmod=0555 /out/backup-controller /usr/local/bin/backup-controller

USER 10001:10001

ENTRYPOINT ["/usr/local/bin/backup-controller"]
