# syntax=docker.io/docker/dockerfile:1.19.0@sha256:b6afd42430b15f2d2a4c5a02b919e98a525b785b1aaff16747d2f623364e39b6

ARG ADMISSION_TOOLS_IMAGE=admission-tools.invalid/kodex/image-admission-tools@sha256:0000000000000000000000000000000000000000000000000000000000000000

FROM docker.io/library/golang:1.26.12-alpine3.24@sha256:331a6c8bb44067c328e5bf9b1dece056b1583432ece8f14fd160166c12fc98ef AS build
ENV GOTOOLCHAIN=local
ARG VERSION=dev
WORKDIR /workspace

COPY libs/go/controlplaneapi/go.mod libs/go/controlplaneapi/go.mod
COPY libs/go/controlplaneclient/go.mod libs/go/controlplaneclient/go.mod
COPY libs/go/grpcserver/go.mod libs/go/grpcserver/go.mod
COPY libs/go/httpserver/go.mod libs/go/httpserver/go.mod
COPY libs/go/internalrpcauth/go.mod libs/go/internalrpcauth/go.mod
COPY libs/go/observability/go.mod libs/go/observability/go.mod
COPY libs/go/serviceruntime/go.mod libs/go/serviceruntime/go.mod
COPY libs/go/securefile/go.mod libs/go/securefile/go.mod
COPY libs/go/runtimecontract/go.mod libs/go/runtimecontract/go.mod
COPY libs/go/sshcompose/go.mod libs/go/sshcompose/go.mod
COPY services/jobs/role-image-builder/go.mod services/jobs/role-image-builder/go.sum services/jobs/role-image-builder/
WORKDIR /workspace/services/jobs/role-image-builder
RUN go mod download

WORKDIR /workspace
COPY libs/go/controlplaneapi/ libs/go/controlplaneapi/
COPY libs/go/controlplaneclient/ libs/go/controlplaneclient/
COPY libs/go/grpcserver/ libs/go/grpcserver/
COPY libs/go/httpserver/ libs/go/httpserver/
COPY libs/go/internalrpcauth/ libs/go/internalrpcauth/
COPY libs/go/observability/ libs/go/observability/
COPY libs/go/serviceruntime/ libs/go/serviceruntime/
COPY libs/go/securefile/ libs/go/securefile/
COPY libs/go/runtimecontract/ libs/go/runtimecontract/
COPY libs/go/sshcompose/ libs/go/sshcompose/
COPY services/jobs/role-image-builder/ services/jobs/role-image-builder/
WORKDIR /workspace/services/jobs/role-image-builder
RUN test "$(go env GOVERSION)" = "go1.26.12"
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -buildvcs=false \
    -ldflags="-s -w -X main.version=${VERSION}" \
    -o /out/role-image-builder ./cmd/role-image-builder
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -buildvcs=false \
    -ldflags="-s -w" \
    -o /out/image-admission-bridge ./cmd/image-admission-bridge
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -buildvcs=false \
    -ldflags="-s -w" \
    -o /out/image-vulnerability-report-validator ./cmd/image-vulnerability-report-validator
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -buildvcs=false \
    -ldflags="-s -w -X main.version=${VERSION}" \
    -o /out/image-admission-controller ./cmd/image-admission-controller
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -buildvcs=false \
    -ldflags="-s -w" \
    -o /out/registry-write-authorizer ./cmd/registry-write-authorizer
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -buildvcs=false \
    -ldflags="-s -w" \
    -o /out/registry-pull-authorizer ./cmd/registry-pull-authorizer

FROM moby/buildkit:v0.35.2-rootless@sha256:0d706fe3ed5604c894881c3c2b15a15f786f90520c3e40d3954b93c03db52585 AS runtime
USER 0:0
RUN mkdir -p /var/run/kodex/work \
    && chown 1000:1000 /var/run/kodex/work \
    && chmod 0700 /var/run/kodex/work
COPY --from=build --chmod=0555 /out/role-image-builder /usr/local/bin/role-image-builder
USER 1000:1000
ENTRYPOINT ["/usr/local/bin/role-image-builder"]

FROM ${ADMISSION_TOOLS_IMAGE} AS admission-runtime
COPY --from=build --chmod=0555 /out/image-admission-bridge /usr/local/bin/image-admission-bridge
COPY --from=build --chmod=0555 /out/image-vulnerability-report-validator /usr/local/bin/image-vulnerability-report-validator
COPY --from=build --chmod=0555 /out/image-admission-controller /usr/local/bin/image-admission-controller
COPY --from=build --chmod=0555 /out/registry-write-authorizer /usr/local/bin/registry-write-authorizer
COPY --from=build --chmod=0555 /out/registry-pull-authorizer /usr/local/bin/registry-pull-authorizer
COPY --chmod=0555 tools/render-image-admission-job.sh /opt/kodex/render-image-admission-job.sh
RUN command -v image-vulnerability-report-validator >/dev/null
USER 10001:10001

# Штатный pull gateway не получает сканеры, shell или builder runtime.
FROM gcr.io/distroless/static-debian12:nonroot@sha256:f5b485ea962d9bd1186b2f6b3a061191539b905b82ec395de78cbfae51f20e35 AS registry-pull-runtime
ARG SOURCE_SHA=unknown
LABEL org.opencontainers.image.source="https://github.com/codex-k8s/kodex" \
      org.opencontainers.image.revision="$SOURCE_SHA"
COPY --from=build --chmod=0555 /out/registry-pull-authorizer /usr/local/bin/registry-pull-authorizer
USER 10001:10001
ENTRYPOINT ["/usr/local/bin/registry-pull-authorizer"]

# Orchestrator получает только renderer dependencies, без registry/scanner tools.
FROM docker.io/library/alpine:3.22.1@sha256:eafc1edb577d2e9b458664a15f23ea1c370214193226069eb22921169fc7e43f AS admission-controller-runtime
RUN apk add --no-cache bash=5.2.37-r0 jq=1.8.2-r0
ARG SOURCE_SHA=unknown
LABEL org.opencontainers.image.source="https://github.com/codex-k8s/kodex" \
      org.opencontainers.image.revision="$SOURCE_SHA"
COPY --from=build --chmod=0555 /out/image-admission-controller /usr/local/bin/image-admission-controller
COPY --chmod=0555 tools/render-image-admission-job.sh /opt/kodex/render-image-admission-job.sh
USER 10001:10001
ENTRYPOINT ["/usr/local/bin/image-admission-controller"]
CMD []
