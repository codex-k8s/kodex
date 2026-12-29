#!/usr/bin/env bash
# Компилируем только из локального кэша. В отдельной сети доступны только
# loopback, тестовый исполняемый файл и проверенная политика исходящего доступа.
set -euo pipefail
umask 077
(( EUID != 0 )) || { echo 'Run the egress tests as an unprivileged user' >&2; exit 1; }
root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd -P)
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
cd "$root/services/external/egress-gateway"
env -i HOME="$HOME" PATH="$PATH" GOENV=off GOWORK=off GOPROXY=off GOMAXPROCS=2 GOMEMLIMIT=500MiB \
  GOCACHE="${GOCACHE:-$(GOTOOLCHAIN=local GOENV=off GOWORK=off GOPROXY=off go env GOCACHE)}" GOTOOLCHAIN="go$(awk '$1 == "go" {print $2}' go.mod)" \
  CGO_ENABLED=0 timeout 180s go test -mod=readonly -p=2 -c -o "$tmp/gateway.test" ./internal/gateway
env -i PATH=/usr/bin:/bin timeout -k 2s 25s bwrap --die-with-parent --new-session --unshare-all \
  --ro-bind "$tmp/gateway.test" /gateway.test --proc /proc --dev /dev --tmpfs /tmp \
  --ro-bind "$root/deploy/k8s/base/egress-gateway/policy.json" /deploy/k8s/base/egress-gateway/policy.json \
  --dir /services/external/egress-gateway/internal/gateway --chdir /services/external/egress-gateway/internal/gateway \
  --setenv GOMAXPROCS 2 --setenv GOMEMLIMIT 500MiB \
  /gateway.test -test.v -test.timeout=20s -test.run '^(TestIntegrationDNSContinuity|TestProviderRouteContinuity|TestProviderRouteCancellation)$' | tee "$tmp/result"
grep -q '^--- PASS: TestIntegrationDNSContinuity ' "$tmp/result"
grep -q '^--- PASS: TestProviderRouteContinuity ' "$tmp/result"
grep -q '^--- PASS: TestProviderRouteCancellation ' "$tmp/result"
