# Образ инструментов не содержит кода выпускаемого приложения.
FROM docker.io/library/golang:1.26.12-alpine3.24@sha256:331a6c8bb44067c328e5bf9b1dece056b1583432ece8f14fd160166c12fc98ef AS cache
WORKDIR /probe
COPY go.mod go.sum main.go ./
COPY proxy /proxy
RUN --network=none test "$(go env GOVERSION)" = "go1.26.12" \
 && GOTOOLCHAIN=local GOWORK=off GOPROXY=file:///proxy CGO_ENABLED=0 go build -mod=readonly -buildvcs=false -trimpath -o /probe/check . \
 && /probe/check

FROM docker.io/library/golang:1.26.12-alpine3.24@sha256:331a6c8bb44067c328e5bf9b1dece056b1583432ece8f14fd160166c12fc98ef
COPY --from=cache /go/pkg/mod/cache/download/ /go/pkg/mod/cache/download/
ENV GOTOOLCHAIN=local GOWORK=off GOPROXY=off CGO_ENABLED=0
