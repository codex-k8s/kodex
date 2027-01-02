#!/usr/bin/env bash
# Одноразовая рабочая область на диске с двумя UID и штатным сокетом исполнителя.
# Обмен с внешними сервисами заменён локальным репозиторием. Контейнеры не имеют внешней сети.
set -euo pipefail
umask 077
: "${KODEX_TEST_GIT_CLI_DIR:?set the directory of the locally built gh and glab binaries}"
root=$(cd "$(dirname "$0")/../.." && pwd)
image=mcr.microsoft.com/playwright@sha256:57b65fdc9ceabe0ef613124c7bbe2babcf9362c4d85e382fe3b03604e84b428a
docker image inspect "$image" >/dev/null
here=$(mktemp -d)
limits=(--pull=never --cap-drop=ALL --security-opt no-new-privileges --read-only --pids-limit=170 --memory=512m --memory-swap=512m --cpus=1 --tmpfs "/tmp:rw,size=128m,mode=1777")
v=
setup=
executor=
cleanup() {
  if [[ -n "$executor" ]]; then docker rm -f "$executor" >/dev/null; fi
  if [[ -n "$setup" ]]; then docker rm "$setup" >/dev/null; fi
  if [[ -n "$v" ]]; then docker volume rm "$v" >/dev/null; fi
}
finish() {
  cleanup
  rm -rf -- "$here"
}
trap finish EXIT
mkdir "$here/bin"
install -m 0555 "$KODEX_TEST_GIT_CLI_DIR"/{gh,glab} "$here/bin/"
(
  cd "$root/services/jobs/agent-runner"
  export CGO_ENABLED=0
  go build -o "$here/bin/kodex-agent-runner" ./cmd/agent-runner
  go test -c -o "$here/bin/git-test" ./internal/managedworkspace
)

# docker cp присваивает UID из параметров созданного контейнера. Контейнеры
# подготовки тома никогда не запускаются, исполняемые файлы получает UID 0.

for provider in github gitlab; do
  v=$(docker volume create)
  setup=$(docker create --network=none "${limits[@]}" --user 10001:29000 -v "$v:/fixture" --entrypoint /bin/true "$image")
  python3 - <<'PY' | docker cp -a - "$setup:/fixture/"
import sys, tarfile, io
with tarfile.open(fileobj=sys.stdout.buffer,mode='w|') as t:
    for folder in ('root','root/work','root/.kodex','root/.kodex/outbox','socket'):
        a=tarfile.TarInfo(folder)
        a.type=tarfile.DIRTYPE
        a.mode=0o2770
        a.uid,a.gid=10001,29000
        t.addfile(a)
    a=tarfile.TarInfo('socket/synthetic-git')
    a.mode=0o440
    a.uid,a.gid=10001,29000
    a.size=9
    t.addfile(a,io.BytesIO(b'synthetic'))
PY
  docker rm "$setup" >/dev/null
  setup=$(docker create --network=none "${limits[@]}" --user 0:0 -v "$v:/fixture" --entrypoint /bin/true "$image")
  python3 - "$here/bin" <<'PYTOOLS' | docker cp -a - "$setup:/fixture/"
from pathlib import Path
import sys, tarfile
with tarfile.open(fileobj=sys.stdout.buffer,mode='w|') as t:
    for folder in ('bin','role'):
        a=tarfile.TarInfo(folder)
        a.type=tarfile.DIRTYPE
        a.mode=0o755
        t.addfile(a)
    for name in ('gh','glab','kodex-agent-runner','git-test'):
        p=Path(sys.argv[1])/name
        a=tarfile.TarInfo(('role/' if name=='git-test' else 'bin/')+name)
        a.size=p.stat().st_size
        a.mode=0o555
        with p.open('rb') as f:t.addfile(a,f)
PYTOOLS
  docker rm "$setup" >/dev/null
  setup=
  socket=(--mount "type=volume,source=$v,volume-subpath=socket,target=/run/kodex/workspace")
  executor=$(docker run --network=none "${limits[@]}" "${socket[@]}" --user 10002:29000 \
    --mount "type=volume,source=$v,volume-subpath=bin,target=/usr/local/bin,readonly" \
    --mount "type=volume,source=$v,volume-subpath=root/work,target=/workspace/work" \
    --entrypoint /usr/local/bin/kodex-agent-runner -d "$image" runtime-workspace-executor)
  docker run --rm --network="container:$executor" "${limits[@]}" "${socket[@]}" --user 10001:29000 \
    --mount "type=volume,source=$v,volume-subpath=role,target=/fixture,readonly" \
    --mount "type=volume,source=$v,volume-subpath=root,target=/workspace" \
    -e KODEX_TEST_GIT_EXECUTOR=1 --entrypoint /fixture/git-test "$image" -test.v -test.timeout=90s -test.run="^TestGitTransportRoundTrip$/^$provider$"
  docker rm -f "$executor" >/dev/null
  executor=
  # Новый процесс с тем же непривилегированным UID проверяет историю и данные
  # после остановки исполнителя и снятия монтирования временного каталога.
  docker run --rm --network=none "${limits[@]}" --user 10002:29000 \
    --mount "type=volume,source=$v,volume-subpath=root/work,target=/workspace/work,readonly" \
    -w /workspace/work/source --entrypoint /bin/sh "$image" -eu -c '
      export HOME=/tmp GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 GIT_OPTIONAL_LOCKS=0
      test "$(stat -c %u:%g .)" = 10002:29000
      test "$(stat -c %u:%g .git)" = 10002:29000
      test "$(stat -c %u:%g note)" = 10001:29000
      test "$(git rev-parse --abbrev-ref HEAD)" = kodex/unit
      test "$(git rev-list --count HEAD)" = 3
      test "$(git show HEAD:note)" = "local change"
      test -z "$(git status --porcelain)"
      git fsck --strict --no-dangling
    '
  cleanup
  v=
done
