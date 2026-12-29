#!/usr/bin/env bash
# Проверяет настоящий Mattermost в одноразовой внутренней сети Docker.
set -euo pipefail
umask 077

repository_root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)
readonly mattermost_image='docker.io/mattermost/mattermost-team-edition@sha256:d5af347bedb54e85754076a131a6a204f4b2efb34369014a50966aa1347245b1'
readonly postgres_image='docker.io/library/postgres@sha256:b0f9560a2de083e2cc7382e75f808c7381a32852a7ec49117deedb300e552b24'

fail() {
  printf 'Mattermost fixture failed: %s\n' "$1" >&2
  exit 1
}

# Контур с хранимой очередью использует независимую PostgreSQL владельца.
readonly owner_image='docker.io/library/postgres:18.3-alpine3.23@sha256:54451ecb8ab38c24c3ec123f2fd501303a3a1856a5c66e98cecf2460d5e1e9d7'
images=("$mattermost_image" "$postgres_image")
build_tags=mattermost_real_peer
peer_test=TestLocalMattermostPeer
peer_timeout=105s
pg_budget=(--cpus .7)
mm_budget=(--cpus 1.5)
test_budget=(--cpus .8 --memory 300m --memory-swap 300m)
stored=false
if (( $# )); then
  [[ $# == 1 && $1 == --stored-queue ]] || fail 'expected only --stored-queue'
  stored=true
  images+=("$owner_image")
  build_tags+=,mattermost_upgrade_peer
  peer_test=TestMattermostUpgradePeer
  peer_timeout=210s
  # Все четыре контейнера делят одно доступное ядро. Во время миграции
  # простаивающие участники не отнимают у PostgreSQL долю общего бюджета.
  cpu=$(awk '/^Cpus_allowed_list:/ {split($2, cores, /[-,]/); print cores[1]}' /proc/self/status)
  [[ "$cpu" =~ ^[0-9]+$ ]] || fail 'one allowed processor is required'
  export GOMAXPROCS=1
  pg_budget=(--cpuset-cpus "$cpu")
  mm_budget=(--cpuset-cpus "$cpu" -e GOMAXPROCS=1)
  test_budget=(--cpuset-cpus "$cpu" --memory 480m --memory-swap 480m -e GOMAXPROCS=1)
fi

for executable in docker go openssl python3 tar awk; do
  command -v "$executable" >/dev/null || fail "required tool is unavailable: $executable"
done
[[ "$(uname -s)/$(uname -m)" == Linux/x86_64 ]] || fail 'the pinned fixture requires Linux amd64'

docker_context=$(docker context show) || fail 'Docker context is unavailable'
docker_host=$(docker context inspect "$docker_context" --format '{{.Endpoints.docker.Host}}') || fail 'Docker context cannot be verified'
[[ "$docker_host" == unix:///* && -S "${docker_host#unix://}" ]] || fail 'a local Unix Docker endpoint is required'

docker_local() {
  docker --context "$docker_context" "$@"
}

for image in "${images[@]}"; do
  [[ "$(docker_local image inspect --format '{{.Os}}/{{.Architecture}}' "$image")" == linux/amd64 ]] ||
    fail "pinned Linux amd64 image not available locally: $image"
done

fixture=$(mktemp -d "${TMPDIR:-/tmp}/kodex-mattermost-fixture.XXXXXXXX")
tag="kodex-mattermost-fixture-${fixture##*.}"
label="kodex.dev/test-fixture=$tag"

# Rejoin by the exact per-run label if a command created an object before its response was lost.
# При потере ответа ищем объекты по точной метке только этого прогона.
cleanup() {
  local status=$? failed=0 containers='' networks='' name='' volumes='' remaining=''
  local id volume
  local -a owned_volumes=()
  trap - EXIT INT TERM
  set +e
  containers=$(docker_local container ls -aq --no-trunc --filter "label=$label") || failed=1
  # Сначала освобождаем общее пространство сети, затем удаляем его владельца.
  containers=$(printf '%s\n' "$containers" | awk -v owner="${owner_id:-}" '
    $0 != "" && $0 == owner { last = $0; next }
    { print }
    END { if (last) print last }
  ') || failed=1
  for id in $containers; do
    name=$(docker_local container inspect --format '{{.Name}}' "$id") || { failed=1; continue; }
    case "$name" in
      "/$tag-db"|"/$tag-server"|"/$tag-test"|"/$tag-owner-db") ;;
      *) failed=1; continue ;;
    esac
    volumes=$(docker_local container inspect --format '{{range .Mounts}}{{if eq .Type "volume"}}{{println .Name}}{{end}}{{end}}' "$id") ||
      { failed=1; continue; }
    for volume in $volumes; do owned_volumes+=("$volume"); done
    docker_local container rm -fv "$id" >/dev/null || failed=1
  done
  networks=$(docker_local network ls -q --filter "label=$label") || failed=1
  for id in $networks; do
    name=$(docker_local network inspect --format '{{.Name}} {{.Internal}}' "$id") || { failed=1; continue; }
    [[ "$name" == "$tag true" ]] || { failed=1; continue; }
    docker_local network rm "$id" >/dev/null || failed=1
  done
  remaining=$(docker_local container ls -aq --filter "label=$label") || failed=1
  [[ -z "$remaining" ]] || failed=1
  remaining=$(docker_local network ls -q --filter "label=$label") || failed=1
  [[ -z "$remaining" ]] || failed=1
  for volume in "${owned_volumes[@]}"; do
    remaining=$(docker_local volume ls -q --filter "name=^$volume\$") || failed=1
    [[ -z "$remaining" ]] || failed=1
  done
  if [[ "$failed" == 0 ]]; then
    find "$fixture" -depth -delete || failed=1
  fi
  if [[ "$failed" != 0 ]]; then
    printf 'Mattermost fixture cleanup could not be verified for %s\n' "$tag" >&2
    [[ "$status" != 0 ]] || status=1
  else
    printf 'Mattermost fixture cleanup verified for %s\n' "$tag"
  fi
  exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
trap 'printf "Mattermost fixture stage failed at line %s\n" "$LINENO" >&2' ERR

(
  cd "$repository_root/services/external/interaction-gateway"
  env -u GOFLAGS GOENV=off GOWORK=off GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
    go test -mod=readonly -tags="$build_tags" -c -o "$fixture/peer.test" ./internal/mattermost
)
chmod 0555 "$fixture/peer.test"
if [[ "$stored" == true ]]; then
  (
    cd "$repository_root/services/internal/control-plane"
    env -u GOFLAGS GOENV=off GOWORK=off GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
      go test -mod=readonly -tags=mattermost_real_peer -c -o "$fixture/owner.test" ./cmd/cli
  )
  chmod 0555 "$fixture/owner.test"
fi
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -sha256 -nodes -days 1 \
  -subj '/CN=mattermost.fixture.test' -addext 'subjectAltName=DNS:mattermost.fixture.test' \
  -keyout "$fixture/server.key" -out "$fixture/server.crt" >/dev/null 2>&1
chmod 0600 "$fixture/server.key"
chmod 0444 "$fixture/server.crt"

python3 - "$fixture" <<'PY'
from pathlib import Path
import secrets
import sys

fixture = Path(sys.argv[1])
password = secrets.token_urlsafe(34)
(fixture / "db.env").write_text(
    f"POSTGRES_PASSWORD={password}\nPOSTGRES_USER=mattermost\nPOSTGRES_DB=mattermost\n", encoding="utf-8"
)
(fixture / "server.env").write_text("\n".join((
    "MM_SQLSETTINGS_DRIVERNAME=postgres",
    f"MM_SQLSETTINGS_DATASOURCE=postgres://mattermost:{password}@postgres.fixture.test:5432/mattermost?sslmode=disable&connect_timeout=10",
    "MM_SERVICESETTINGS_SITEURL=https://mattermost.fixture.test:8443",
    "MM_SERVICESETTINGS_LISTENADDRESS=:8443",
    "MM_SERVICESETTINGS_CONNECTIONSECURITY=TLS",
    "MM_SERVICESETTINGS_TLSCERTFILE=/mattermost/config/fixture-server.crt",
    "MM_SERVICESETTINGS_TLSKEYFILE=/mattermost/config/fixture-server.key",
    "MM_SERVICESETTINGS_ENABLEBOTACCOUNTCREATION=true",
    "MM_SERVICESETTINGS_ENABLEUSERACCESSTOKENS=true",
    "MM_TEAMSETTINGS_ENABLEUSERCREATION=true",
    "MM_EMAILSETTINGS_REQUIREEMAILVERIFICATION=false",
    "MM_EMAILSETTINGS_ENABLESIGNUPWITHEMAIL=true",
    "MM_EMAILSETTINGS_ENABLESIGNINWITHEMAIL=true",
    "MM_PLUGINSETTINGS_ENABLE=false",
    "MM_SERVICESETTINGS_ENABLESECURITYFIXALERT=false",
    "MM_LOGSETTINGS_CONSOLELEVEL=ERROR",
    "MM_LOGSETTINGS_ENABLEFILE=false",
)) + "\n", encoding="utf-8")
PY

network=$(docker_local network create --internal --label "$label" "$tag")
[[ "$(docker_local network inspect --format '{{.Internal}}' "$network")" == true ]] || fail 'Docker network is not internal'

verify_container_boundary() {
  local id=$1 expected=${2:-"$network"} boundary
  boundary=$(docker_local inspect --format '{{.HostConfig.NetworkMode}} {{len .HostConfig.PortBindings}} {{.HostConfig.PublishAllPorts}}' "$id")
  [[ "$boundary" == "$expected 0 false" ]] || fail 'container network or host port binding differs'
  if [[ "$stored" == true ]]; then
    [[ "$(docker_local inspect --format '{{.HostConfig.CpusetCpus}}' "$id")" == "$cpu" ]] || fail 'fixture processor differs'
  fi
}

test_network=(--network "$network" --dns 127.0.0.1)
worker_scope=$network
if [[ "$stored" == true ]]; then
  # Порт доступен только на loopback общего сетевого пространства двух
  # одноразовых контейнеров. Вне него в том числе Mattermost не видит БД.
  owner_id=$(docker_local create --pull=never --name "$tag-owner-db" --network "$network" \
    --dns 127.0.0.1 --label "$label" --cpuset-cpus "$cpu" --memory 768m --memory-swap 768m --pids-limit 96 \
    --read-only --log-driver none -e POSTGRES_HOST_AUTH_METHOD=trust \
    --tmpfs /var/lib/postgresql:rw,noexec,nosuid,nodev,size=512m,mode=0700,uid=70,gid=70 \
    --tmpfs /var/run/postgresql:rw,noexec,nosuid,nodev,size=16m,mode=0775 \
    --tmpfs /tmp:rw,noexec,nosuid,nodev,size=16m,mode=1777 \
    "$owner_image" postgres -c listen_addresses=127.0.0.1 -c shared_buffers=32MB -c max_wal_size=64MB -c min_wal_size=32MB)
  verify_container_boundary "$owner_id"
  docker_local start "$owner_id" >/dev/null
  for attempt in $(seq 1 45); do
    if docker_local exec "$owner_id" pg_isready -h 127.0.0.1 -U postgres >/dev/null 2>&1; then break; fi
    [[ "$attempt" != 45 ]] || fail 'owner PostgreSQL readiness deadline'
    sleep 1
  done
  [[ "$(docker_local exec "$owner_id" psql -h 127.0.0.1 --no-password -U postgres -Atc "SELECT current_setting('server_version_num'),current_setting('listen_addresses')")" == '180003|127.0.0.1' ]] ||
    fail 'owner PostgreSQL version or loopback differs'
  docker_local exec -i "$owner_id" psql -h 127.0.0.1 --no-password -U postgres -v ON_ERROR_STOP=1 \
    <"$repository_root/deploy/k8s/base/platform-state/postgresql/10-bootstrap.sql" >/dev/null
  worker_scope="container:$owner_id"
  test_network=(--network "$worker_scope" --mount "type=bind,source=$fixture/owner.test,target=/fixture/owner.test,readonly")
fi

pg_id=$(docker_local create --pull=never --name "$tag-db" --network "$network" --network-alias postgres.fixture.test \
  --dns 127.0.0.1 --label "$label" "${pg_budget[@]}" --memory 384m --memory-swap 384m --pids-limit 96 \
  --tmpfs /var/lib/postgresql/data:rw,nosuid,nodev,size=240m,mode=0700 \
  --log-opt max-size=1m --env-file "$fixture/db.env" "$postgres_image")
verify_container_boundary "$pg_id"
docker_local start "$pg_id" >/dev/null
for attempt in $(seq 1 45); do
  if docker_local exec "$pg_id" pg_isready -h 127.0.0.1 -U mattermost -d mattermost >/dev/null 2>&1; then break; fi
  [[ "$attempt" != 45 ]] || fail 'PostgreSQL readiness deadline'
  sleep 1
done
[[ "$(docker_local exec "$pg_id" psql --no-password -U mattermost -d mattermost -Atc 'SHOW server_version_num')" == 170011 ]] ||
  fail 'PostgreSQL 17.11 readback differs'

mm_id=$(docker_local create --pull=never --name "$tag-server" --network "$network" --network-alias mattermost.fixture.test \
  --dns 127.0.0.1 --label "$label" "${mm_budget[@]}" --memory 960m --memory-swap 960m --pids-limit 192 \
  --log-opt max-size=1m --env-file "$fixture/server.env" "$mattermost_image")
verify_container_boundary "$mm_id"
read -r mm_uid mm_gid < <(docker_local cp "$mm_id":/etc/passwd - | tar -xO | awk -F: '$1=="mattermost"{print $3,$4}')
[[ "$mm_uid" =~ ^[0-9]+$ && "$mm_gid" =~ ^[0-9]+$ && "$mm_uid" != 0 ]] || fail 'Mattermost fixture user is unavailable'
tar --format=ustar --numeric-owner --owner="$mm_uid" --group="$mm_gid" --mode=0600 \
  --transform='s/^server\./fixture-server./' -C "$fixture" -cf - server.key server.crt |
  docker_local cp -a - "$mm_id":/mattermost/config
docker_local start "$mm_id" >/dev/null

worker=$(docker_local create --pull=never --name "$tag-test" "${test_network[@]}" --label "$label" \
  "${test_budget[@]}" --pids-limit 64 --read-only --tmpfs /tmp:rw,nosuid,nodev,size=24m,mode=1777 \
  --user 10001:10001 --security-opt no-new-privileges --cap-drop ALL \
  --mount "type=bind,source=$fixture/server.crt,target=/fixture/server.crt,readonly" \
  --mount "type=bind,source=$fixture/peer.test,target=/fixture/peer.test,readonly" \
  --entrypoint /fixture/peer.test "$postgres_image" -test.v -test.run "^${peer_test}$" -test.timeout="$peer_timeout")
verify_container_boundary "$worker" "$worker_scope"
printf 'Mattermost fixture %s: internal network and zero published ports verified\n' "$tag"
# Отсутствие совпадений по -test.run само по себе даёт нулевой код.
docker_local start -a "$worker" | awk -v test_name="$peer_test" '
  { print; fflush() }
  index($0, "--- PASS: " test_name " (") == 1 { passed = 1 }
  END { if (!passed) exit 1 }
' || fail 'selected Mattermost test did not pass'
[[ "$(docker_local container inspect --format '{{.State.ExitCode}}' "$worker")" == 0 ]] ||
  fail 'Mattermost peer test container did not pass'
