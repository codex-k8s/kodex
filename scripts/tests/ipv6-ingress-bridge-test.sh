#!/usr/bin/env bash
set -euo pipefail

fail() {
  printf 'Kodex IPv6 ingress bridge test failed: %s\n' "$*" >&2
  exit 1
}

repository_root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd -P)
bridge_script="$repository_root/tools/install/configure-ipv6-ingress-bridge.sh"
temporary_directory=$(mktemp -d)
cleanup() { rm -rf -- "$temporary_directory"; }
trap cleanup EXIT

fake_bin="$temporary_directory/bin"
state_directory="$temporary_directory/systemd-state"
systemd_log="$temporary_directory/systemd.log"
install_root="$temporary_directory/root"
mkdir -p "$fake_bin" "$state_directory" "$install_root"

cat >"$fake_bin/systemctl" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
state_directory=${KODEX_TEST_SYSTEMD_STATE:?}
command_name=${1:-}
shift || true
printf '%s %s\n' "$command_name" "$*" >>"${KODEX_TEST_SYSTEMD_LOG:?}"
[[ "${KODEX_TEST_DBUS_OFFLINE:-}" != true ]] || exit 1
case "$command_name" in
  daemon-reload) [[ "${KODEX_TEST_RELOAD_FAILURE:-}" != true ]] ;;
  enable)
    start_now=false
    if [[ "${1:-}" == --now ]]; then
      start_now=true
      shift
    fi
    for unit in "$@"; do
      : >"$state_directory/$unit.enabled"
      [[ "$start_now" == false ]] || : >"$state_directory/$unit.active"
    done
    ;;
  restart)
    for unit in "$@"; do
      if [[ "${KODEX_TEST_RESTART_FAILURE:-}" == "$unit" ]]; then
        exit 1
      fi
      [[ "${KODEX_TEST_RESTART_LOST:-}" != "$unit" ]] || continue
      tr -d '-' </proc/sys/kernel/random/uuid >"$state_directory/$unit.id"
      file="$KODEX_INSTALL_TEST_ROOT/etc/systemd/system/$unit"
      sed -n 's/^ListenStream=//p' "$file" >"$state_directory/$unit.address"
      : >"$state_directory/$unit.active"
      if [[ "${KODEX_TEST_NEW_PROXY_FAILURE:-false}" == true ]]; then
        : >"$state_directory/${unit%.socket}.service.failed"
      fi
    done
    ;;
  disable)
    for unit in "$@"; do
      [[ "${KODEX_TEST_DISABLE_FAILURE:-}" != "$unit" ]] || exit 1
      rm -f -- "$state_directory/$unit.enabled"
    done
    ;;
  stop)
    for unit in "$@"; do
      [[ "${KODEX_TEST_STOP_FAILURE:-}" != "$unit" ]] || exit 1
      [[ "${KODEX_TEST_STOP_LOST:-}" != "$unit" ]] || continue
      if [[ "${KODEX_TEST_REPLACE_DURING_STOP:-}" == "$unit" ]]; then
        printf '# external change\n' >>"$KODEX_INSTALL_TEST_ROOT/etc/systemd/system/$unit"
      fi
      rm -f -- "$state_directory/$unit.active"
    done
    ;;
  reset-failed)
    for unit in "$@"; do
      rm -f -- "$state_directory/$unit.failed"
    done
    ;;
  is-enabled)
    [[ "${1:-}" == --quiet ]] && shift
    [[ -f "$state_directory/${1:?}.enabled" ]]
    ;;
  is-active)
    [[ "${1:-}" == --quiet ]] && shift
    [[ -f "$state_directory/${1:?}.active" ]]
    ;;
  is-failed)
    [[ "${1:-}" == --quiet ]] && shift
    [[ -f "$state_directory/${1:?}.failed" ]]
    ;;
  show)
    unit=${*: -1}
    [[ "${KODEX_TEST_QUERY_FAILURE:-}" != "$unit" ]] || exit 1
    file="$KODEX_INSTALL_TEST_ROOT/etc/systemd/system/$unit"
    if [[ ! -f "$file" ]]; then
      [[ "${KODEX_TEST_STALE_ACTIVE:-}" != "$unit" ]] || {
        printf 'LoadState=not-found\nActiveState=active\nFragmentPath=\nDropInPaths=\n'
        exit 4
      }
      printf 'LoadState=not-found\nActiveState=inactive\nFragmentPath=\nDropInPaths=\n'
      exit 4
    fi
    [[ "${KODEX_TEST_TRUNCATED:-}" != "$unit" ]] || exit 0
    state=inactive
    [[ ! -e "$state_directory/$unit.active" ]] || state=active
    [[ ! -e "$state_directory/$unit.failed" ]] || state=failed
    reload=no
    [[ "${KODEX_TEST_RELOAD:-}" != "$unit" ]] || reload=yes
    printf 'LoadState=loaded\nFragmentPath=%s\nDropInPaths=%s\n' "$file" "${KODEX_TEST_DROP_IN:-}"
    printf 'ActiveState=%s\nNeedDaemonReload=%s\n' "$state" "$reload"
    if [[ "$unit" == *.socket ]]; then
      enabled=disabled
      [[ ! -e "$state_directory/$unit.enabled" ]] || enabled=enabled
      printf 'UnitFileState=%s\nSubState=%s\n' "$enabled" "${KODEX_TEST_SOCKET_SUBSTATE:-listening}"
      if [[ -e "$state_directory/$unit.id" ]]; then
        printf 'InvocationID=%s\nListen=%s (Stream)\n' "$(<"$state_directory/$unit.id")" "$(<"$state_directory/$unit.address")"
      fi
    else
      echo UnitFileState=static
    fi
    ;;
  *)
    printf 'unsupported fake systemctl command: %s\n' "$command_name" >&2
    exit 1
    ;;
esac
EOF

cat >"$fake_bin/ip" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
printf '[{"ifname":"eth0","addr_info":[{"family":"inet6","local":"%s","prefixlen":64,"scope":"global"}]}]\n' \
  "${KODEX_TEST_HOST_IPV6:?}"
EOF

cat >"$fake_bin/curl" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
if [[ "${KODEX_TEST_FAILURE_DURING_PROBE:-false}" == true ]]; then
  : >"${KODEX_TEST_SYSTEMD_STATE:?}/kodex-ipv6-ingress-bridge-443.service.failed"
fi
printf '404'
EOF

cat >"$fake_bin/systemd-socket-proxyd" <<'EOF'
#!/usr/bin/env bash
exit 0
EOF
chmod +x "$fake_bin"/*

export PATH="$fake_bin:$PATH"
export KODEX_INSTALL_TEST_ROOT="$install_root"
export KODEX_TEST_SYSTEMD_STATE="$state_directory"
export KODEX_TEST_SYSTEMD_LOG="$systemd_log"
export KODEX_TEST_HOST_IPV6=2606:4700:4700::1111

run_bridge() {
  "$bridge_script" "$@" >/dev/null
}

expect_failure() {
  if "$@" >/dev/null 2>&1; then
    fail "command unexpectedly succeeded: $*"
  fi
}

run_bridge --mode preflight \
  --server-public-ipv6-address "$KODEX_TEST_HOST_IPV6"
run_bridge --mode apply \
  --server-public-ipv6-address "$KODEX_TEST_HOST_IPV6"
http=kodex-ipv6-ingress-bridge-80
https=kodex-ipv6-ingress-bridge-443
assert_no_changes() {
  if grep -Eq '^(stop|restart|enable|disable|daemon-reload|reset-failed) ' "$systemd_log"; then
    fail 'healthy bridge was interrupted'
  fi
}
assert_restart_only() {
  local changed=$1 kept=$2
  grep -Fxq "restart $changed.socket" "$systemd_log" || fail 'missing targeted restart'
  if grep -E '^(stop|restart|enable|reset-failed) ' "$systemd_log" | grep -F "$kept." >/dev/null; then
    fail 'unrelated bridge port was interrupted'
  fi
}
for unit in "$http" "$https"; do
  grep -Eq "^restart .*${unit}\.socket( |$)" "$systemd_log" || fail 'missing initial restart'
done
: >"$systemd_log"
KODEX_TEST_SOCKET_SUBSTATE=running run_bridge --mode apply --server-public-ipv6-address "$KODEX_TEST_HOST_IPV6"
assert_no_changes

unit_directory="$install_root/etc/systemd/system"
for port in 80 443; do
  socket_file="$unit_directory/kodex-ipv6-ingress-bridge-$port.socket"
  service_file="$unit_directory/kodex-ipv6-ingress-bridge-$port.service"
  [[ -f "$socket_file" && -f "$service_file" ]] || fail "unit pair is absent: $port"
  grep -Fxq "ListenStream=[$KODEX_TEST_HOST_IPV6]:$port" "$socket_file" ||
    fail "socket does not use the exact IPv6 address: $port"
  grep -Fxq 'BindIPv6Only=ipv6-only' "$socket_file" ||
    fail "socket is not IPv6-only: $port"
  grep -Fq -- "--connections-max=256 --exit-idle-time=5min 127.0.0.1:$port" \
    "$service_file" || fail "proxy target or connection bound is invalid: $port"
  grep -Fxq 'NoNewPrivileges=yes' "$service_file" || fail "service hardening is absent: $port"
  grep -Fxq 'Type=notify' "$service_file" || fail "notification readiness is absent: $port"
  grep -Fxq 'RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6' "$service_file" ||
    fail "notification socket family is unavailable: $port"
  grep -Fxq 'CapabilityBoundingSet=' "$service_file" ||
    fail "service capabilities are not empty: $port"
  if grep -Fq 'ListenStream=[::]:' "$socket_file"; then
    fail "wildcard IPv6 listener was rendered: $port"
  fi
done

# Stop/restart не стирает прежний failed state. Apply обязан восстановить
# только свои units; readback и новый отказ не имеют права сбрасывать state.
for port in 80 443; do
  for kind in socket service; do
    : >"$state_directory/kodex-ipv6-ingress-bridge-$port.$kind.failed"
  done
done
: >"$state_directory/unrelated.service.failed"
expect_failure run_bridge --mode readback \
  --server-public-ipv6-address "$KODEX_TEST_HOST_IPV6"
run_bridge --mode apply --server-public-ipv6-address "$KODEX_TEST_HOST_IPV6"
[[ -f "$state_directory/unrelated.service.failed" ]] || fail 'unrelated failure was reset'
: >"$systemd_log"
: >"$state_directory/$http.service.failed"
KODEX_TEST_NEW_PROXY_FAILURE=true expect_failure run_bridge --mode apply \
  --server-public-ipv6-address "$KODEX_TEST_HOST_IPV6"
[[ -f "$state_directory/kodex-ipv6-ingress-bridge-80.service.failed" ]] ||
  fail 'new service failure was erased'
assert_restart_only "$http" "$https"
run_bridge --mode apply --server-public-ipv6-address "$KODEX_TEST_HOST_IPV6"
KODEX_TEST_FAILURE_DURING_PROBE=true expect_failure run_bridge --mode readback \
  --server-public-ipv6-address "$KODEX_TEST_HOST_IPV6"
run_bridge --mode apply --server-public-ipv6-address "$KODEX_TEST_HOST_IPV6"

# Сбой чтения или чужая конфигурация не разрешают прервать работающие соединения.
: >"$systemd_log"
for mode in apply readback; do
  KODEX_TEST_QUERY_FAILURE="$https.service" expect_failure run_bridge --mode "$mode" --server-public-ipv6-address "$KODEX_TEST_HOST_IPV6"
  KODEX_TEST_TRUNCATED="$https.socket" expect_failure run_bridge --mode "$mode" --server-public-ipv6-address "$KODEX_TEST_HOST_IPV6"
  KODEX_TEST_DROP_IN=foreign.conf expect_failure run_bridge --mode "$mode" --server-public-ipv6-address "$KODEX_TEST_HOST_IPV6"
done
assert_no_changes
KODEX_TEST_RELOAD="$http.service" expect_failure run_bridge --mode readback --server-public-ipv6-address "$KODEX_TEST_HOST_IPV6"
printf '[%s]:443\n' "$KODEX_TEST_HOST_IPV6" >"$state_directory/$http.socket.address"
expect_failure run_bridge --mode readback --server-public-ipv6-address "$KODEX_TEST_HOST_IPV6"
run_bridge --mode apply --server-public-ipv6-address "$KODEX_TEST_HOST_IPV6"
assert_restart_only "$http" "$https"

# Файлы на диске ещё не подтверждают запуск. Проверяем потерю квитанции,
# смену запуска и обрыв второй замены после удачного переключения первого порта.
for reason in receipt invocation; do
  : >"$systemd_log"
  if [[ "$reason" == receipt ]]; then
    rm "$install_root/run/kodex-ipv6-ingress-bridge/443"
    KODEX_TEST_RESTART_LOST="$https.socket" expect_failure run_bridge --mode apply --server-public-ipv6-address "$KODEX_TEST_HOST_IPV6"
    : >"$systemd_log"
  else
    printf '%032d\n' 42 >"$state_directory/$https.socket.id"
  fi
  expect_failure run_bridge --mode readback --server-public-ipv6-address "$KODEX_TEST_HOST_IPV6"
  run_bridge --mode apply --server-public-ipv6-address "$KODEX_TEST_HOST_IPV6"
  assert_restart_only "$https" "$http"
done
KODEX_TEST_HOST_IPV6=2606:4700:4700::1001
KODEX_TEST_RESTART_FAILURE="$https.socket" expect_failure run_bridge --mode apply --server-public-ipv6-address "$KODEX_TEST_HOST_IPV6"
expect_failure run_bridge --mode readback --server-public-ipv6-address "$KODEX_TEST_HOST_IPV6"
: >"$systemd_log"
run_bridge --mode apply --server-public-ipv6-address "$KODEX_TEST_HOST_IPV6"
assert_restart_only "$https" "$http"
run_bridge --mode readback --server-public-ipv6-address "$KODEX_TEST_HOST_IPV6"

first_digest=$(sha256sum "$unit_directory"/kodex-ipv6-ingress-bridge-* | sha256sum)
run_bridge --mode apply \
  --server-public-ipv6-address "$KODEX_TEST_HOST_IPV6"
second_digest=$(sha256sum "$unit_directory"/kodex-ipv6-ingress-bridge-* | sha256sum)
[[ "$first_digest" == "$second_digest" ]] || fail 'repeated apply changed managed units'
run_bridge --mode readback \
  --server-public-ipv6-address "$KODEX_TEST_HOST_IPV6"
KODEX_TEST_SOCKET_SUBSTATE=running \
  run_bridge --mode readback \
    --server-public-ipv6-address "$KODEX_TEST_HOST_IPV6"
KODEX_TEST_SOCKET_SUBSTATE=dead \
  expect_failure run_bridge --mode readback \
    --server-public-ipv6-address "$KODEX_TEST_HOST_IPV6"
if command -v systemd-analyze >/dev/null 2>&1; then
  systemd-analyze verify \
    "$unit_directory"/kodex-ipv6-ingress-bridge-*.socket \
    "$unit_directory"/kodex-ipv6-ingress-bridge-*.service >/dev/null ||
    fail 'systemd rejected the rendered unit files'
fi

printf '# drift\n' >>"$unit_directory/kodex-ipv6-ingress-bridge-80.service"
expect_failure run_bridge --mode readback \
  --server-public-ipv6-address "$KODEX_TEST_HOST_IPV6"
sed -i '$d' "$unit_directory/kodex-ipv6-ingress-bridge-80.service"

expect_failure run_bridge --mode preflight --server-public-ipv6-address '::'
KODEX_TEST_HOST_IPV6=2606:4700:4700::1001 \
  expect_failure run_bridge --mode preflight \
    --server-public-ipv6-address 2606:4700:4700::1111

# Недоступный systemd и неизвестный состав не разрешают остановку или удаление.
: >"$systemd_log"
for mode in preflight apply readback; do
  KODEX_TEST_DBUS_OFFLINE=true expect_failure run_bridge --mode "$mode"
  KODEX_TEST_QUERY_FAILURE="$https.service" expect_failure run_bridge --mode "$mode"
  KODEX_TEST_TRUNCATED="$https.socket" expect_failure run_bridge --mode "$mode"
  KODEX_TEST_DROP_IN=foreign.conf expect_failure run_bridge --mode "$mode"
done
cp "$unit_directory/$https.service" "$temporary_directory/known.service"
printf '\n# external change\n' >>"$unit_directory/$https.service"
expect_failure run_bridge --mode apply
grep -q 'external change' "$unit_directory/$https.service" || fail 'foreign unit was removed'
cp "$temporary_directory/known.service" "$unit_directory/$https.service"
assert_no_changes

# Отказ на втором порту, потеря ответа и ложный успех stop. До подтверждения
# отключения обеих пар все четыре файла должны остаться на месте.
: >"$state_directory/$https.service.active"
KODEX_TEST_DISABLE_FAILURE="$https.socket" expect_failure run_bridge --mode apply
[[ -e "$state_directory/$https.socket.enabled" && ! -e "$state_directory/$http.socket.enabled" ]] ||
  fail 'partial disable fixture failed'
KODEX_TEST_STOP_FAILURE="$https.socket" expect_failure run_bridge --mode apply
KODEX_TEST_STOP_LOST="$https.service" expect_failure run_bridge --mode apply
[[ -e "$state_directory/$https.service.active" ]] || fail 'failed stop fixture lost its service'
[[ "$first_digest" == "$(sha256sum "$unit_directory"/kodex-ipv6-ingress-bridge-* | sha256sum)" ]] ||
  fail 'unconfirmed stop removed bridge files'
expect_failure run_bridge --mode readback

KODEX_TEST_REPLACE_DURING_STOP="$https.service" expect_failure run_bridge --mode apply
grep -q 'external change' "$unit_directory/$https.service" || fail 'replacement was deleted'
cp "$temporary_directory/known.service" "$unit_directory/$https.service"

# Повтор дочитывает состояние после потери подтверждения daemon-reload.
KODEX_TEST_RELOAD_FAILURE=true expect_failure run_bridge --mode apply
expect_failure run_bridge --mode readback
[[ ! -e "$unit_directory/$https.service" ]] || fail 'reload failure was not reached'
KODEX_TEST_DBUS_OFFLINE=true expect_failure run_bridge --mode preflight
run_bridge --mode preflight
: >"$systemd_log"
run_bridge --mode apply
grep -q '^daemon-reload ' "$systemd_log" || fail 'interrupted reload was not completed'
: >"$systemd_log"
for mode in preflight apply readback; do
  KODEX_TEST_DBUS_OFFLINE=true expect_failure run_bridge --mode "$mode"
  KODEX_TEST_STALE_ACTIVE="$https.socket" expect_failure run_bridge --mode "$mode"
done
run_bridge --mode apply
run_bridge --mode readback
# После перезагрузки узла /run пуст, отсутствие моста подтверждает сам systemd.
rmdir "$install_root/run/kodex-ipv6-ingress-bridge"
run_bridge --mode readback
run_bridge --mode apply
assert_no_changes
if find "$unit_directory" -name 'kodex-ipv6-ingress-bridge-*' -print -quit | grep -q .; then
  fail 'disabled profile retained bridge units'
fi

unmanaged_path="$unit_directory/kodex-ipv6-ingress-bridge-80.socket"
printf '[Socket]\nListenStream=[::]:80\n' >"$unmanaged_path"
expect_failure run_bridge --mode apply \
  --server-public-ipv6-address "$KODEX_TEST_HOST_IPV6"
grep -Fxq 'ListenStream=[::]:80' "$unmanaged_path" ||
  fail 'unmanaged conflicting unit was overwritten'
rm -f -- "$unmanaged_path"

fresh_root="$temporary_directory/a-only-root"
fresh_state="$temporary_directory/a-only-state"
mkdir -p "$fresh_root" "$fresh_state"
KODEX_INSTALL_TEST_ROOT="$fresh_root" KODEX_TEST_SYSTEMD_STATE="$fresh_state" \
  KODEX_TEST_SYSTEMD_LOG="$systemd_log" \
  run_bridge --mode preflight
KODEX_INSTALL_TEST_ROOT="$fresh_root" KODEX_TEST_SYSTEMD_STATE="$fresh_state" \
  KODEX_TEST_SYSTEMD_LOG="$systemd_log" \
  run_bridge --mode apply
KODEX_INSTALL_TEST_ROOT="$fresh_root" KODEX_TEST_SYSTEMD_STATE="$fresh_state" \
  KODEX_TEST_SYSTEMD_LOG="$systemd_log" \
  run_bridge --mode readback
[[ ! -e "$fresh_root/etc/systemd/system/kodex-ipv6-ingress-bridge-80.socket" ]] ||
  fail 'A-only profile created bridge units'

printf 'Kodex IPv6 ingress bridge tests passed\n'
