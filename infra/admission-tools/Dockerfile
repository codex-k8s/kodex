# syntax=docker.io/docker/dockerfile:1.19.0@sha256:b6afd42430b15f2d2a4c5a02b919e98a525b785b1aaff16747d2f623364e39b6

FROM ghcr.io/sigstore/cosign/cosign:v3.1.3@sha256:9e5c2f2edc34351160407ca3416c61855bdf9403c3c5936e0f0be7fc261611b8 AS cosign
FROM docker.io/anchore/syft:v1.51.0@sha256:678bfa565b60f747aac0f8e964fe5588a24445b8d0a480e91f6efd70020dfbb0 AS syft
FROM docker.io/anchore/grype:v0.117.0@sha256:ddf9e9f204049f3a4a0955ef70873cabab6a31432125ad4f20a490b54950a253 AS grype
FROM docker.io/regclient/regctl:v0.11.5@sha256:dbe356c6cf9f8f85e302b9e47fed481ef3f1b04807350e99b02ab2cadee0a993 AS regctl

FROM docker.io/library/golang:1.26.12-alpine3.24@sha256:331a6c8bb44067c328e5bf9b1dece056b1583432ece8f14fd160166c12fc98ef AS build
ENV GOTOOLCHAIN=local
RUN test "$(go env GOVERSION)" = "go1.26.12"
WORKDIR /workspace
COPY libs/go/ libs/go/
COPY services/jobs/role-image-builder/ services/jobs/role-image-builder/
RUN CGO_ENABLED=0 GOOS=linux go -C services/jobs/role-image-builder build \
      -trimpath -buildvcs=false -ldflags="-s -w" \
      -o /out/image-tool-inventory-validator ./cmd/image-tool-inventory-validator \
    && CGO_ENABLED=0 GOOS=linux go -C services/jobs/role-image-builder build \
      -trimpath -buildvcs=false -ldflags="-s -w" \
      -o /out/image-vulnerability-report-validator ./cmd/image-vulnerability-report-validator

FROM docker.io/library/alpine:3.22.1@sha256:eafc1edb577d2e9b458664a15f23ea1c370214193226069eb22921169fc7e43f
ARG SOURCE_SHA=unknown
ENV GRYPE_DB_CACHE_DIR=/var/lib/grype/db \
    GRYPE_DB_AUTO_UPDATE=false \
    GRYPE_DB_VALIDATE_AGE=true \
    GRYPE_DB_MAX_ALLOWED_BUILT_AGE=720h \
    GRYPE_CHECK_FOR_APP_UPDATE=false
RUN apk add --no-cache \
      bash=5.2.37-r0 \
      ca-certificates=20261020-r0 \
      coreutils=9.7-r1 \
      curl=8.14.1-r4 \
      grep=3.12-r0 \
      jq=1.8.2-r0 \
      openssl=3.5.10-r0 \
      procps-ng=4.0.4-r3
COPY --from=cosign --chmod=0555 /ko-app/cosign /usr/local/bin/cosign
COPY --from=syft --chmod=0555 /syft /usr/local/bin/syft
COPY --from=grype --chmod=0555 /grype /usr/local/bin/grype
COPY --from=regctl --chmod=0555 /regctl /usr/local/bin/regctl
ADD --checksum=sha256:a9fa80d51dad02ae5848335942f20fb336eda603972a6af8d81ab5959f96a8db \
    https://grype.anchore.io/databases/v6/vulnerability-db_v6.1.10_2026-12-02T00:25:02Z_1796192834.tar.zst \
    /tmp/grype-db.tar.zst
RUN install -d -m 0755 "$GRYPE_DB_CACHE_DIR" \
    && grype db import /tmp/grype-db.tar.zst \
    && grype db status >/dev/null \
    && rm -f /tmp/grype-db.tar.zst \
    && chown -R 10001:10001 /var/lib/grype
# Изменение валидаторов не должно повторять импорт неизменяемой базы Grype.
COPY --from=build --chmod=0555 /out/image-tool-inventory-validator /usr/local/bin/image-tool-inventory-validator
COPY --from=build --chmod=0555 /out/image-vulnerability-report-validator /usr/local/bin/image-vulnerability-report-validator
RUN for tool in base64 bash cmp cosign curl grype image-tool-inventory-validator image-vulnerability-report-validator jq openssl pgrep regctl sha256sum syft tr wc; do \
      command -v "$tool" >/dev/null || exit 1; \
    done
LABEL org.opencontainers.image.title="Kodex image admission tools" \
      org.opencontainers.image.source="https://github.com/codex-k8s/kodex" \
      org.opencontainers.image.revision="$SOURCE_SHA"
USER 10001:10001
