#!/usr/bin/env bash
# Общий переход только для K3s под управлением systemd. Для локального
# профиля sudo запускает отдельные команды, никогда не весь сценарий.

registry_root() {
  "${registry_privilege[@]}" "$@"
}

# Удерживаем блокировку каталога на самом узле от чтения исходной версии
# до конца сверки. При закрытии канала cat завершится и flock отпустит её.
registry_guard() {
  local answer
  kill -0 "$registry_guard_pid" 2>/dev/null &&
    printf 'locked\n' >&"$registry_guard_write" &&
    read -r -t 10 -u "$registry_guard_read" answer && [[ "$answer" == locked ]] ||
    fail 'K3s registry operation lock is unavailable'
}

registry_begin() {
  local dependency
  for dependency in flock stat cmp mktemp timeout; do
    command -v "$dependency" >/dev/null || fail "$dependency is required"
  done
  registry_profile=$1
  registry_mode=$2
  registry_work=$3
  registry_context=$(kubectl config current-context)
  [[ -n "$registry_context" ]] || fail 'Kubernetes context is unavailable'
  registry_config=/etc/rancher/k3s/registries.yaml
  registry_receipt=/run/kodex-k3s-registry.activation
  registry_privilege=()
  registry_sources=("$registry_work/registries.yaml")
  registry_targets=("$registry_config")
  if [[ "$registry_profile" == local ]]; then
    [[ "$registry_context" == "$7" ]] || fail 'Kubernetes context changed'
    registry_privilege=(sudo -n)
    registry_tls_dir=/etc/rancher/k3s/kodex-registry
    registry_sources+=("$4" "$5" "$6")
    registry_targets+=("$registry_tls_dir/ca.crt" "$registry_tls_dir/client.crt" "$registry_tls_dir/client.key")
  fi
  registry_root test -d /etc/rancher/k3s || fail 'K3s configuration directory is missing'
  registry_root test ! -L /etc/rancher/k3s || fail 'unexpected K3s directory link'
  coproc REGISTRY_LOCK { registry_root flock -n /etc/rancher/k3s cat; }
  registry_guard_pid=$REGISTRY_LOCK_PID
  registry_guard_write=${REGISTRY_LOCK[1]}
  registry_guard_read=${REGISTRY_LOCK[0]}
  registry_guard
  if [[ "$registry_profile" == local ]]; then
    registry_root test ! -L "$registry_tls_dir" || fail 'unexpected K3s TLS directory link'
  fi
  registry_initial=$(registry_snapshot)
}

# В квитанции только идентификаторы файлов и время изменения их метаданных.
# Материалы и их контрольные суммы не помещаем ни в журнал, ни в параметры.
registry_metadata() {
  local path=$1 details
  registry_root test ! -L "$path" || fail 'unexpected K3s registry link'
  if registry_root test ! -e "$path"; then
    printf 'absent'
    return
  fi
  details=$(registry_root stat -c '%f:%u:%h:%d:%i:%z' "$path") ||
    fail 'K3s registry metadata unavailable'
  # 0x8180 — обычный файл 0600. Допускаем только root и одну ссылку.
  [[ "$details" == 8180:0:1:* ]] || fail 'K3s registry file is not private and root-owned'
  printf '%s' "$details"
}

registry_snapshot() {
  local target info
  for target in "${registry_targets[@]}"; do
    info=$(registry_metadata "$target") || return 1
    printf '%s;' "$info"
  done
}

registry_running() {
  local snapshot
  snapshot=$(registry_root systemctl show k3s --property=LoadState,ActiveState,SubState,NeedDaemonReload,InvocationID) ||
    fail 'K3s service state is unavailable'
  registry_invocation=$(sed -n 's/^InvocationID=//p' <<<"$snapshot")
  [[ "$registry_invocation" =~ ^[0-9a-f]{32}$ && "$registry_invocation" != 00000000000000000000000000000000 &&
     "$(LC_ALL=C sort <<<"$snapshot")" == "ActiveState=active
InvocationID=$registry_invocation
LoadState=loaded
NeedDaemonReload=no
SubState=running" ]] || fail 'K3s is not running with a confirmed configuration'
}

registry_ready() {
  local attempt response deadline=$((SECONDS + 240))
  for ((attempt=0; attempt<120 && SECONDS<deadline; attempt++)); do
    if response=$(kubectl get --raw=/readyz --context="$registry_context" --request-timeout=3s 2>/dev/null) && [[ "$response" == ok ]]; then
      return
    fi
    sleep 2
  done
  fail 'Kubernetes API readiness was not confirmed'
}

registry_files_match() {
  local index status
  for index in "${!registry_targets[@]}"; do
    if registry_root test ! -e "${registry_targets[index]}"; then return 1; fi
    status=0
    registry_root cmp -s - "${registry_targets[index]}" <"${registry_sources[index]}" || status=$?
    ((status < 2)) || fail 'K3s registry comparison failed'
    ((status == 0)) || return 1
  done
}

# Один rename на файл исключает усечение действующей конфигурации. Чтение
# источника происходит от имени вызывающего пользователя, до запуска sudo.
registry_replace() {
  local source=$1 target=$2 staged
  staged=$(registry_root mktemp "$target.XXXXXXXX") || fail 'K3s registry staging failed'
  if ! registry_root tee "$staged" <"$source" >/dev/null ||
     ! registry_root cmp -s - "$staged" <"$source" ||
     ! registry_root mv -T -- "$staged" "$target"; then
    registry_root rm -f -- "$staged"
    fail 'K3s registry file update failed'
  fi
}

registry_record() {
  printf '%s %s %s %s\n' "$1" "$registry_profile" "$registry_invocation" "$registry_initial" >"$registry_work/activation"
  registry_replace "$registry_work/activation" "$registry_receipt"
  registry_root cmp -s - "$registry_receipt" <"$registry_work/activation" ||
    fail 'K3s activation record readback mismatch'
}

registry_confirm() {
  local current=$registry_invocation after
  registry_ready
  registry_running
  registry_guard
  after=$(registry_snapshot)
  [[ "$current" == "$registry_invocation" && "$after" == "$registry_initial" ]] ||
    fail 'K3s registry activation changed during readiness'
  registry_files_match || fail 'K3s registry configuration readback mismatch'
}

registry_activate() {
  local activation_state=none profile="" previous="" files="" before index receipt
  registry_guard
  registry_running
  before=$(registry_snapshot)
  [[ "$before" == "$registry_initial" ]] || fail 'K3s registry changed during preparation'
  local record_state
  record_state=$(registry_metadata "$registry_receipt")
  if [[ "$record_state" != absent ]]; then
    receipt=$(registry_root cat "$registry_receipt") || fail 'K3s activation record is unavailable'
    read -r activation_state profile previous files <<<"$receipt"
    [[ "$receipt" != *$'\n'* && "$activation_state" =~ ^(starting|active)$ &&
       "$profile" =~ ^(bare|local)$ && "$previous" =~ ^[0-9a-f]{32}$ && -n "$files" ]] ||
      fail 'K3s registry activation record is invalid'
  fi

  # После потери ответа второй restart запрещён. Новая InvocationID,
  # те же файлы и рабочий API позволяют подтвердить первую попытку.
  if [[ "$activation_state" == starting ]]; then
    [[ "$previous" != "$registry_invocation" && "$profile" == "$registry_profile" &&
       "$files" == "$registry_initial" ]] || fail 'K3s registry restart outcome requires reconciliation'
    registry_confirm
    if [[ "$registry_mode" == apply ]]; then registry_record active; fi
    return
  fi
  if [[ "$activation_state" == active && "$previous" == "$registry_invocation" &&
        "$profile" == "$registry_profile" && "$files" == "$registry_initial" ]] && registry_files_match; then
    registry_confirm
    return
  fi
  [[ "$registry_mode" == apply ]] || fail 'K3s registry activation is unconfirmed'
  if [[ "$registry_profile" == local ]]; then
    registry_root install -d -m 0700 "$registry_tls_dir"
  fi
  # Публикуем ссылки на TLS только после подготовки материалов.
  for ((index=${#registry_targets[@]}-1; index>=0; index--)); do
    registry_replace "${registry_sources[index]}" "${registry_targets[index]}"
  done
  registry_initial=$(registry_snapshot)
  registry_files_match || fail 'K3s registry changed before activation'
  registry_guard
  previous=$registry_invocation
  registry_running
  [[ "$registry_invocation" == "$previous" ]] || fail 'K3s service changed during preparation'
  before=$(registry_snapshot)
  [[ "$before" == "$registry_initial" ]] || fail 'K3s registry changed before restart'
  registry_record starting
  timeout -k 5s 240s "${registry_privilege[@]}" systemctl restart k3s || fail 'K3s registry restart not confirmed; inspect before retry'
  registry_running
  [[ "$previous" != "$registry_invocation" ]] || fail 'K3s service did not restart'
  registry_confirm
  registry_record active
}
