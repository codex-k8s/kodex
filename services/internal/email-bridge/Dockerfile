# syntax=docker.io/docker/dockerfile:1.19.0@sha256:b6afd42430b15f2d2a4c5a02b919e98a525b785b1aaff16747d2f623364e39b6
FROM docker.io/library/golang:1.26.12-alpine3.24@sha256:331a6c8bb44067c328e5bf9b1dece056b1583432ece8f14fd160166c12fc98ef AS build
ENV GOTOOLCHAIN=local
WORKDIR /workspace
COPY libs/go/emailbridgeapi/ libs/go/emailbridgeapi/
COPY libs/go/controlplaneapi/ libs/go/controlplaneapi/
COPY libs/go/controlplaneclient/ libs/go/controlplaneclient/
COPY libs/go/securefile/ libs/go/securefile/
COPY libs/go/serviceruntime/ libs/go/serviceruntime/
COPY libs/go/httpserver/ libs/go/httpserver/
COPY libs/go/observability/ libs/go/observability/
COPY libs/go/grpcserver/ libs/go/grpcserver/
COPY libs/go/internalrpcauth/ libs/go/internalrpcauth/
COPY services/internal/email-bridge/ services/internal/email-bridge/
WORKDIR /workspace/services/internal/email-bridge
RUN test "$(go env GOVERSION)" = "go1.26.12"
RUN go mod download
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags="-s -w -X main.version=${VERSION}" -o /out/email-bridge ./cmd/email-bridge
RUN CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags="-s -w" -o /out/email-bridge-migrate ./cmd/cli
FROM gcr.io/distroless/static-debian12:nonroot@sha256:f5b485ea962d9bd1186b2f6b3a061191539b905b82ec395de78cbfae51f20e35 AS runtime
COPY --from=build --chmod=0555 /out/email-bridge /usr/local/bin/email-bridge
USER 10001:10001
ENTRYPOINT ["/usr/local/bin/email-bridge"]
FROM gcr.io/distroless/static-debian12:nonroot@sha256:f5b485ea962d9bd1186b2f6b3a061191539b905b82ec395de78cbfae51f20e35 AS migration
COPY --from=build --chmod=0555 /out/email-bridge-migrate /usr/local/bin/email-bridge-migrate
USER 10001:10001
ENTRYPOINT ["/usr/local/bin/email-bridge-migrate", "up"]
