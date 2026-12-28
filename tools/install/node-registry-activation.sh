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
  for dependency in flock stat cmp mktemp timeout sha256sum; do
    command -v "$dependency" >/dev/null || fail "$dependency is required"
  done
  registry_profile=$1
  registry_mode=$2
  registry_work=$3
  registry_context=$(kubectl config current-context)
  [[ -n "$registry_context" ]] || fail 'Kubernetes context is unavailable'
  registry_server=/etc/rancher/k3s/config.yaml
  registry_config=/etc/rancher/k3s/registries.yaml
  registry_receipt=/run/kodex-k3s-registry.activation
  registry_privilege=()
  registry_sources=("$registry_work/registries.yaml")
  registry_targets=("$registry_config")
  if [[ "$registry_profile" == local ]]; then
    [[ "$registry_context" == "$7" ]] || fail 'Kubernetes context changed'
    registry_privilege=(sudo -n)
    registry_tls_dir=/etc/rancher/k3s/kodex-registry
    registry_copy_tls "$4" "$5" "$6"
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
  registry_cluster=$(registry_identity) || fail 'local K3s API identity is not confirmed'
  registry_server_version=$(registry_metadata "$registry_server")
  [[ "$registry_server_version" != absent ]] || fail 'K3s server configuration is missing'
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
  details=$(registry_root stat -c '%f:%u:%h:%d:%i:%Z:%z' "$path") ||
    fail 'K3s registry metadata unavailable'
  # 0x8180 — обычный файл 0600. Допускаем только root и одну ссылку.
  # %Z даёт секунды UTC. Из %z берём только целые наносекунды, без даты и зоны.
  [[ "$details" =~ ^(8180:0:1:[0-9]+:[0-9]+:[0-9]+):.*\.([0-9]{9})[[:space:]] ]] ||
    fail 'K3s registry file is not private and root-owned'
  printf '%s.%s' "${BASH_REMATCH[1]}" "${BASH_REMATCH[2]}"
}

# Сверяем выбранный контекст с профилем, который prepare-host.sh создаёт
# на этом сервере. Системный клиент читает только локальный файл K3s.
registry_local_api() {
  registry_root /usr/local/bin/kubectl --kubeconfig=/etc/rancher/k3s/k3s.yaml "$@"
}

registry_cluster_pin() {
  jq -cSe '
    select(type == "array" and length == 1) | .[0].cluster |
    select(.server == "https://127.0.0.1:6443" and
      (."certificate-authority-data" | type == "string" and length > 0) and
      ((keys - ["server","certificate-authority-data","disable-compression"]) == [])) |
    [.server, ."certificate-authority-data"]
  ' | sha256sum | cut -d' ' -f1
}

registry_identity() {
  local trusted selected uid current
  local -a view=(config view --minify --raw -o 'jsonpath={.clusters}')
  local -a query=(get namespace kube-system -o 'jsonpath={.metadata.uid}' --request-timeout=8s)
  [[ "$(registry_metadata /etc/rancher/k3s/k3s.yaml)" == 8180:* ]] || return 1
  trusted=$(registry_local_api "${view[@]}" | registry_cluster_pin) || return 1
  selected=$(kubectl "${view[@]}" --context="$registry_context" | registry_cluster_pin) || return 1
  [[ "$trusted" == "$selected" && "$trusted" =~ ^[0-9a-f]{64}$ ]] || return 1
  uid=$(registry_local_api "${query[@]}") || return 1
  current=$(kubectl "${query[@]}" --context="$registry_context") || return 1
  [[ "$uid" =~ ^[A-Za-z0-9-]{16,128}$ && "$uid" == "$current" ]] || return 1
  printf '%s:%s' "$uid" "$trusted"
}

registry_require_cluster() {
  local observed
  observed=$(registry_identity) || fail 'K3s registry target is unavailable'
  [[ "$observed" == "$registry_cluster" ]] || fail 'K3s registry target changed'
}

# Локальная CA аутентифицирует сервер. Клиентский сертификат выпускает
# отдельная pki-node-pull, поэтому его ключ проверяем независимо от этой CA.
registry_copy_tls() {
  local item cert key
  registry_sources+=("$registry_work/ca.crt" "$registry_work/client.crt" "$registry_work/client.key")
  for item in 1 2 3; do
    cat -- "${!item}" >"${registry_sources[item]}"
  done
  for item in 1 2; do
    openssl x509 -in "${registry_sources[item]}" -noout -checkend 0 >/dev/null 2>&1 ||
      fail 'K3s registry certificate is invalid or expired'
  done
  cert=$(openssl x509 -in "${registry_sources[2]}" -noout -pubkey 2>/dev/null) ||
    fail 'K3s registry certificate read failed'
  key=$(openssl pkey -in "${registry_sources[3]}" -passin pass: -pubout 2>/dev/null) ||
    fail 'K3s registry private key read failed'
  [[ -n "$cert" && "$cert" == "$key" ]] || fail 'K3s registry key and certificate differ'
}

registry_private_directory() {
  local attributes
  attributes=$(registry_root stat -c '%f:%u' "$1") || fail 'K3s TLS directory is absent'
  [[ "$attributes" == 41c0:0 ]] || fail 'K3s TLS directory is not private and root-owned'
}

# Действующее поколение не меняем. После подготовки нового набора единственная
# точка переключения для K3s — атомарная замена registries.yaml.
registry_select_tls() {
  local active directory file index status expanded
  registry_new_generation=true
  active=$(jq -er --arg host "$2" '.configs[$host].tls.ca_file // ""' "$1") ||
    fail 'K3s registry TLS reference is unavailable'
  if registry_root test -e "$registry_tls_dir"; then
    registry_private_directory "$registry_tls_dir"
  fi
  if [[ "$active" == "$registry_tls_dir/"* && "${active#"$registry_tls_dir/"}" =~ ^g-[0-9a-f]{32}/ca\.crt$ ]]; then
    directory=${active%/*}
    registry_private_directory "$directory"
    registry_new_generation=false
    for index in 1 2 3; do
      file="$directory/${registry_sources[index]##*/}"
      [[ "$(registry_metadata "$file")" == 8180:* ]] || fail 'K3s registry generation is incomplete'
      status=0
      registry_root cmp -s - "$file" <"${registry_sources[index]}" || status=$?
      ((status < 2)) || fail 'K3s registry generation comparison failed'
      if ((status != 0)); then registry_new_generation=true; fi
    done
  fi
  if [[ "$registry_new_generation" == true ]]; then
    [[ "$registry_mode" == apply ]] || fail 'K3s registry TLS generation is unconfirmed'
    directory="$registry_tls_dir/g-$(tr -d '-' </proc/sys/kernel/random/uuid)"
    [[ "${directory##*/}" =~ ^g-[0-9a-f]{32}$ ]] || fail 'K3s registry generation name is invalid'
  fi
  registry_generation=$directory
  registry_targets+=("$directory/ca.crt" "$directory/client.crt" "$directory/client.key")
  expanded=$(registry_snapshot)
  [[ "$expanded" == "$registry_initial"* ]] || fail 'K3s registry changed during TLS preparation'
  registry_initial=$expanded
}

registry_snapshot() {
  printf 'v2:%s;%s;' "$registry_cluster" "$registry_server_version"
  local target info
  for target in "${registry_targets[@]}"; do
    info=$(registry_metadata "$target") || return 1
    printf '%s;' "$info"
  done
}

# Поддерживается только unit из prepare-host.sh. Контрольная сумма охватывает
# точные ExecStart и необязательный EnvironmentFile. Проверяем и будущий запуск,
# и окружение текущего процесса, не возвращая содержимое окружения в журнал.
registry_server_profile() {
  local pid=$1 unit=/etc/systemd/system/k3s.service defaults=/etc/default/k3s digest matches status=0
  local overrides='K3S_(CONFIG_FILE|PRIVATE_REGISTRY|DISABLE_DEFAULT_REGISTRY_ENDPOINT)='
  digest=$(registry_root sha256sum "$unit") || fail 'K3s service definition is unavailable'
  [[ "${digest%% *}" == d0c7c7d65bad46bf2eb903b504245737a004a303764f4d12800be717a2600433 ]] ||
    fail 'K3s service definition is outside the supported installation profile'
  registry_root test ! -L "$defaults" || fail 'K3s environment file is a link'
  if ! registry_root test ! -e "$defaults"; then
    if ! registry_root test -f "$defaults" || ! registry_root test ! -s "$defaults"; then
      fail 'custom K3s environment files are unsupported'
    fi
  fi
  registry_root systemctl show --property=Environment --value 2>/dev/null |
    awk -v pattern="$overrides" '$0 ~ pattern { rejected = 1 } END { exit rejected + 0 }' ||
    fail 'systemd environment overrides are unsupported'
  # Отказ sudo тоже возвращает 1. Требуем явный нулевой счётчик от grep.
  matches=$(registry_root grep -azcE "^$overrides" "/proc/$pid/environ" 2>/dev/null) || status=$?
  [[ "$status" == 1 && "$matches" == 0 ]] || fail 'K3s process environment is unconfirmed'
  if ! registry_root test ! -L "$registry_server.d" || ! registry_root test ! -e "$registry_server.d"; then
    fail 'K3s configuration drop-ins are unsupported'
  fi
  # Разрешаем только ключи установщика. В частности, private-registry,
  # private-registry+ и второй документ YAML не могут подменить путь.
  registry_root yq -o=json "$registry_server" 2>/dev/null |
    jq -se 'length == 1 and (.[0] | type == "object" and
      ((keys - ["write-kubeconfig-mode","secrets-encryption","resolv-conf","disable",
        "tls-san","kubelet-arg","advertise-address","disable-default-registry-endpoint"]) == []) and
      ((has("disable-default-registry-endpoint") | not) or
        (."disable-default-registry-endpoint" | type == "boolean")))' >/dev/null 2>&1 ||
    fail 'K3s server registry overrides are unsupported'
  [[ "$(registry_metadata "$registry_server")" == "$registry_server_version" ]] ||
    fail 'K3s server configuration changed'
}

registry_running() {
  local snapshot pid
  snapshot=$(registry_root systemctl show k3s --all --property=LoadState,ActiveState,SubState,NeedDaemonReload,InvocationID,MainPID,FragmentPath,DropInPaths) ||
    fail 'K3s service state is unavailable'
  registry_invocation=$(sed -n 's/^InvocationID=//p' <<<"$snapshot")
  pid=$(sed -n 's/^MainPID=//p' <<<"$snapshot")
  [[ "$pid" =~ ^[1-9][0-9]*$ && "$registry_invocation" =~ ^[0-9a-f]{32}$ && "$registry_invocation" != 00000000000000000000000000000000 &&
     "$(LC_ALL=C sort <<<"$snapshot")" == "ActiveState=active
DropInPaths=
FragmentPath=/etc/systemd/system/k3s.service
InvocationID=$registry_invocation
LoadState=loaded
MainPID=$pid
NeedDaemonReload=no
SubState=running" ]] || fail 'K3s is not running with a confirmed configuration'
  registry_server_profile "$pid"
}

registry_ready() {
  local attempt response deadline=$((SECONDS + 240))
  for ((attempt=0; attempt<120 && SECONDS<deadline; attempt++)); do
    if response=$(registry_local_api get --raw=/readyz --request-timeout=3s 2>/dev/null) &&
       [[ "$response" == ok ]] &&
       response=$(kubectl get --raw=/readyz --context="$registry_context" --request-timeout=3s 2>/dev/null) &&
       [[ "$response" == ok ]]; then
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
  registry_require_cluster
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
    if [[ "$files" == v2:* && "$files" != "v2:$registry_cluster;"* ]]; then
      fail 'K3s activation belongs to another cluster'
    fi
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
  registry_require_cluster
  if [[ "$registry_profile" == local && "$registry_new_generation" == true ]]; then
    if registry_root test ! -e "$registry_tls_dir"; then registry_root mkdir -m 0700 "$registry_tls_dir"; fi
    registry_private_directory "$registry_tls_dir"
    registry_root mkdir -m 0700 "$registry_generation"
    for index in 1 2 3; do
      registry_replace "${registry_sources[index]}" "${registry_targets[index]}"
    done
  fi
  if [[ "$registry_profile" == local ]]; then
    registry_private_directory "$registry_generation"
    for index in 1 2 3; do
      registry_root cmp -s - "${registry_targets[index]}" <"${registry_sources[index]}" ||
        fail 'K3s staged TLS generation changed'
    done
  fi
  registry_guard
  [[ "$registry_initial" == "v2:$registry_cluster;$(registry_metadata "$registry_server");$(registry_metadata "$registry_config");"* ]] ||
    fail 'K3s registry changed before publication'
  registry_replace "${registry_sources[0]}" "$registry_config"
  registry_initial=$(registry_snapshot)
  registry_files_match || fail 'K3s registry changed before activation'
  registry_guard
  previous=$registry_invocation
  registry_running
  [[ "$registry_invocation" == "$previous" ]] || fail 'K3s service changed during preparation'
  before=$(registry_snapshot)
  [[ "$before" == "$registry_initial" ]] || fail 'K3s registry changed before restart'
  registry_require_cluster
  registry_record starting
  # Проверка API и запись намерения занимают время. За этот промежуток
  # другой процесс мог заменить файлы или самостоятельно запустить службу.
  registry_guard
  registry_running
  before=$(registry_snapshot)
  [[ "$registry_invocation" == "$previous" && "$before" == "$registry_initial" ]] ||
    fail 'K3s service or registry changed during restart authorization'
  timeout -k 5s 240s "${registry_privilege[@]}" systemctl restart k3s || fail 'K3s registry restart not confirmed; inspect before retry'
  registry_running
  [[ "$previous" != "$registry_invocation" ]] || fail 'K3s service did not restart'
  registry_confirm
  registry_record active
}
