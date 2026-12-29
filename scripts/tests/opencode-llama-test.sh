#!/usr/bin/env bash
# Локальная модель доступна только через сокет в закрытом каталоге.
set -euo pipefail
umask 077
: "${KODEX_TEST_OPENCODE_BINARY:?set an absolute path to the v2.4.6 Linux x64 baseline executable}"
: "${KODEX_TEST_LLAMA_ARCHIVE:?set a path to llama-b13801-bin-ubuntu-x64.tar.gz}"
: "${KODEX_TEST_LLAMA_MODEL:?set a path to Qwen3-0.6B-Q8_0.gguf}"
[[ "$KODEX_TEST_OPENCODE_BINARY" == /* && -x "$KODEX_TEST_OPENCODE_BINARY" ]] || exit 1
repository=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
sandbox=$(mktemp -d)
server_pid=
cleanup() {
  if [[ -n "$server_pid" ]]; then
    kill "$server_pid" 2>/dev/null || true
    wait "$server_pid" 2>/dev/null || true
  fi
  rm -rf -- "$sandbox"
}
trap cleanup EXIT
cp --reflink=auto -- "$KODEX_TEST_LLAMA_ARCHIVE" "$sandbox/llama.tar.gz"
cp --reflink=auto -- "$KODEX_TEST_LLAMA_MODEL" "$sandbox/model.gguf"
(
  cd "$sandbox"
  sha256sum --check <<'DIGESTS'
55a4deab44cd11f9543c1f081e48155137dcc11d4a887116a86aa85b0e85b48f  llama.tar.gz
9465e63a22add5354d9bb4b99e90117043c7124007664907259bd16d043bb031  model.gguf
DIGESTS
  tar -xzf llama.tar.gz
)
export KODEX_TEST_MODEL_GATEWAY="$sandbox/gateway.test"
export KODEX_TEST_LLAMA_SOCKET="$sandbox/model.sock"
export GOENV=off GOWORK=off
unset GOFLAGS
timeout 120s go -C "$repository/services/external/egress-gateway" test -c -o "$KODEX_TEST_MODEL_GATEWAY" ./internal/gateway
printf '%s\n' synthetic-placeholder > "$sandbox/key"
printf '%s\n' 'Authorization: Bearer synthetic-placeholder' > "$sandbox/header"
runtime="$sandbox/llama-b13801"
env -i HOME="$sandbox" LD_LIBRARY_PATH="$runtime" timeout --foreground -k 5s 210s "$runtime/llama-server" \
  -m "$sandbox/model.gguf" --api-prefix /api --host "$KODEX_TEST_LLAMA_SOCKET" \
  --api-key-file "$sandbox/key" --alias synthetic -c 8192 --jinja --no-ui --no-agent \
  --reasoning off --seed 42 --temp 0 -t 2 -tb 2 -np 1 --threads-http 2 --log-disable &
server_pid=$!
for _ in {1..120}; do
  kill -0 "$server_pid"
  if curl -q --silent --fail --noproxy '*' --max-time 1 --unix-socket "$KODEX_TEST_LLAMA_SOCKET" \
    --header "@$sandbox/header" http://localhost/api/health >/dev/null; then
    break
  fi
  sleep 0.1
done
[[ "$(curl -q --silent --noproxy '*' --max-time 2 --unix-socket "$KODEX_TEST_LLAMA_SOCKET" \
  --output /dev/null --write-out '%{http_code}' http://localhost/api/v1/models)" == 401 ]]
curl -q --silent --show-error --fail --noproxy '*' --max-time 2 --unix-socket "$KODEX_TEST_LLAMA_SOCKET" \
  --header "@$sandbox/header" http://localhost/api/v1/models |
  jq -e '.data | length == 1 and .[0].id == "synthetic" and .[0].meta.n_ctx == 8192' >/dev/null
timeout 180s go -C "$repository/services/jobs/agent-runner" test -count=1 -race -v -timeout=160s \
  -run '^TestNativeV2(LlamaStock|LocalModelStock)$' ./internal/opencode
