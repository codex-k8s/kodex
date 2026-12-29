# shellcheck shell=bash
# Включается только из bootstrap-host.sh. Журнал принадлежит самому узлу.
# shellcheck disable=SC2154
checkpoint_dir=/var/lib/kodex-teleport-setup
checkpoint_lock=/run/kodex-teleport-setup.lock
checkpoint_file=$checkpoint_dir/state
account_home=/home/$ssh_login
phase=0
seal=""

lock_host_setup() {
  [[ ! -L "$checkpoint_lock" && ( ! -e "$checkpoint_lock" || -f "$checkpoint_lock" ) ]] ||
    fail 'unsafe Teleport host lock'
  exec 9>>"$checkpoint_lock"
  flock --nonblock 9 || fail 'concurrent Teleport host setup'
}

require_absent() {
  [[ ! -e "$1" && ! -L "$1" ]] || fail 'existing Teleport host requires separate review'
}

check_account_free() {
  local kind result
  for kind in passwd group; do
    result=0
    getent "$kind" "$ssh_login" >/dev/null || result=$?
    [[ "$result" == 2 ]] || fail 'dedicated Teleport identity is not available'
  done
  require_absent "$account_home"
}

check_unit_free() {
  local status=0 state
  state=$(systemctl show -p LoadState --value teleport.service) || status=$?
  [[ "$state" == not-found && ( "$status" == 0 || "$status" == 4 ) ]] ||
    fail 'existing Teleport unit requires separate review'
}

# Правила sudoers могут обращаться к имени пользователя напрямую или через
# внешний источник. Список групп этого не показывает. Запрашиваем только
# список на текущем узле, без выполнения команды или перехода к пользователю.
require_unprivileged_account() {
  local uid
  uid=$(id -u "$ssh_login")
  [[ "$uid" =~ ^[0-9]+$ && "$uid" -ge 1000 && "$(id -Gn "$ssh_login")" == "$ssh_login" ]] ||
    fail 'Teleport SSH account differs from the unprivileged profile'
  python3 -I - "$ssh_login" <<'PY' || fail 'Teleport SSH account sudo denial is not confirmed'
import os
import re
import socket
import stat
import subprocess
import sys

binary = "/usr/bin/sudo"
login = sys.argv[1]
try:
    info = os.stat(binary)
    if not stat.S_ISREG(info.st_mode) or info.st_uid != os.geteuid() or info.st_mode & 0o022:
        raise SystemExit(1)
    host = socket.gethostname()
    if not re.fullmatch(r"[a-zA-Z0-9][a-zA-Z0-9._-]{0,252}", host):
        raise SystemExit(1)
    result = subprocess.run([binary, "-n", "-l", "-U", login], stdin=subprocess.DEVNULL,
                            capture_output=True, timeout=10, check=False,
                            env={"PATH": "/usr/sbin:/usr/bin:/sbin:/bin", "LC_ALL": "C"})
except (OSError, subprocess.SubprocessError):
    raise SystemExit(1)
# Код 1 также возвращается при недоступности политики. Принимаем ровно
# одно сообщение об отказе и отбрасываем весь служебный вывод sudo.
denials = {f"User {login} is not allowed to run sudo on {name}.\n".encode()
           for name in (host, host.split(".")[0])}
if result.returncode != 1 or (result.stdout and result.stderr) or (result.stdout or result.stderr) not in denials:
    raise SystemExit(1)
PY
}

# Вывод этой функции и всех функций с суффиксом _evidence поступает только в sha256sum.
account_evidence() {
  local uid gid
  uid=$(id -u "$ssh_login")
  gid=$(id -g "$ssh_login")
  [[ "$uid" =~ ^[0-9]+$ && "$uid" -ge 1000 && "$gid" =~ ^[0-9]+$ && "$gid" -ge 1000 &&
     "$(id -Gn "$ssh_login")" == "$ssh_login" &&
     "$(getent passwd "$ssh_login")" == "$ssh_login:x:$uid:$gid:kodex-$host_attempt:$account_home:/bin/bash" &&
     "$(getent group "$ssh_login")" == "$ssh_login:x:$gid:" ]] ||
    fail 'dedicated Teleport identity changed'
  LC_ALL=C passwd -S "$ssh_login" | grep -Eq '^kodex-teleport L ' ||
    fail 'dedicated Teleport password is not locked'
  [[ -d "$account_home" && ! -L "$account_home" && "$(stat -c '%u:%g' "$account_home")" == "$uid:$gid" ]] ||
    fail 'dedicated Teleport home changed'
  stat -c '%d:%i:%u:%g:%a' "$account_home"
}

file_evidence() {
  local file=$1 permissions=$2
  [[ -f "$file" && ! -L "$file" && "$(stat -c '%u:%g:%a:%h' "$file")" == "0:0:$permissions:1" ]] ||
    fail 'unsafe Teleport installation material'
  stat -c '%d:%i:%z' "$file"
  sha256sum <"$file"
}

service_evidence() {
  local properties invocation property
  properties=$(systemctl show --all --property=FragmentPath,DropInPaths,NeedDaemonReload,LoadState,ActiveState,UnitFileState,InvocationID teleport.service)
  for property in "FragmentPath=$unit_file" 'DropInPaths=' NeedDaemonReload=no LoadState=loaded UnitFileState=enabled; do
    grep -Fxq "$property" <<<"$properties" || fail 'Teleport service definition changed'
  done
  if [[ "${1:-}" == before-start ]]; then
    grep -Fxq 'ActiveState=inactive' <<<"$properties" || fail 'unexpected Teleport service activation'
    return
  fi
  grep -Fxq 'ActiveState=active' <<<"$properties" || fail 'Teleport service is not active'
  invocation=$(sed -n 's/^InvocationID=//p' <<<"$properties")
  [[ "$invocation" =~ ^[a-f0-9]{32}$ && "$invocation" != 00000000000000000000000000000000 ]] ||
    fail 'Teleport service activation is unknown'
  printf '%s\n' "$invocation"
}

host_data_evidence() {
  local directory
  for directory in "$data_directory" "$certificate_directory"; do
    [[ -d "$directory" && ! -L "$directory" && "$(stat -c '%u:%g:%a' "$directory")" == 0:0:700 ]] ||
      fail 'unsafe Teleport data directory'
    stat -c '%d:%i' "$directory"
  done
  file_evidence "$teleport_kubeconfig" 600
  file_evidence "$ca_key_file" 600
  file_evidence "$proxy_key_file" 600
  file_evidence "$ca_certificate_file" 644
  file_evidence "$proxy_certificate_file" 644
  file_evidence "$trust_bundle_file" 644
}

host_evidence() {
  set -e
  local stage=$1
  printf '%s\0' "$stage" "$host_attempt" "$host" "$backend_address" "$kube_cluster_name" "$github_organization" \
    "$github_team" "$ssh_login" "$kubernetes_group"
  sha256sum </etc/machine-id
  file_evidence /var/lib/kodex-dev/cluster-identity.json 600
  sha256sum <"$kubeconfig"
  file_evidence "$github_client_id_file" 600
  file_evidence "$github_client_secret_file" 600
  require_absent "$unit_file.d"
  if ((stage >= 1)); then account_evidence; fi
  if ((stage >= 2)); then host_data_evidence; fi
  if ((stage >= 3)); then file_evidence "$config_file" 600; fi
  if ((stage >= 4)); then file_evidence "$unit_file" 644; fi
  if ((stage >= 5)); then service_evidence; fi
  if ((stage >= 6)); then
    verify_role
    teleport_ctl --config="$config_file" get "role/$role_name" --format=json | jq -ceS '.' | sha256sum
  fi
  if ((stage >= 7)); then verify_connector; fi
}

# Ошибка любой проверки в конвейере прерывает выполнение до следующего эффекта.
checkpoint_digest() {
  host_evidence "$1" | sha256sum | cut -d' ' -f1
}

check_checkpoint() {
  local actual
  actual=$(checkpoint_digest "$phase")
  [[ -n "$seal" && "$actual" == "$seal" ]] || fail 'Teleport attempt or host identity changed'
  if ((phase >= 1)); then require_unprivileged_account; fi
}

save_checkpoint() {
  local next=$1 temporary
  if ((next > 0)); then check_checkpoint; fi
  phase=$next
  seal=$(checkpoint_digest "$phase")
  temporary=$(mktemp "$checkpoint_dir/.state.XXXXXXXX")
  printf '%s %s\n' "$phase" "$seal" >"$temporary"
  mv -T -- "$temporary" "$checkpoint_file"
  sync -f "$checkpoint_dir"
}

open_checkpoint() {
  local extra
  [[ -d "$checkpoint_dir" && ! -L "$checkpoint_dir" && "$(stat -c '%u:%g:%a' "$checkpoint_dir")" == 0:0:700 &&
     -f "$checkpoint_file" && ! -L "$checkpoint_file" && "$(stat -c '%u:%g:%a:%h' "$checkpoint_file")" == 0:0:600:1 ]] ||
    fail 'Teleport host checkpoint is absent or unsafe'
  read -r phase seal extra <"$checkpoint_file"
  [[ "$phase" =~ ^[0-7]$ && "$seal" =~ ^[0-9a-f]{64}$ && -z "$extra" ]] || fail 'invalid Teleport host checkpoint'
  check_checkpoint
  if [[ "$mode" == readback ]]; then
    ((phase == 7)) || fail 'Teleport host setup is incomplete'
    return
  fi
  ((phase < 7)) || fail 'Teleport setup is already complete'
  if ((phase == 0)); then check_account_free; fi
  if ((phase < 2)); then require_absent "$data_directory"; fi
  if ((phase < 3)); then require_absent "$config_file"; fi
  if ((phase < 4)); then require_absent "$unit_file"; check_unit_free; fi
  if ((phase >= 2 && phase < 5)); then check_inactive_data; fi
  if ((phase >= 5)); then check_identity_vacancy; fi
  if [[ "$mode" == apply ]]; then
    [[ "$reviewed_host" == "$seal" ]] || fail 'reviewed Teleport checkpoint changed'
  else
    printf 'Kodex Teleport host checkpoint: %s %s\n' "$phase" "$seal"
  fi
}

# Создаём материалы в закрытой области того же тома. Существующий каталог
# даже при гонке не заменяется. Незавершённые материалы остаются непубличными.
render_host_data() {
  local data_directory=$1
  set_material_paths
  ensure_certificates
  install_teleport_kubeconfig
  readback_certificates
  readback_teleport_kubeconfig
}

prepare_host_data() (
  local candidate
  candidate=$(mktemp -d "$checkpoint_dir/.data.XXXXXXXX")
  trap 'if [[ -d "$candidate" ]]; then rm -rf -- "$candidate"; fi' EXIT
  render_host_data "$candidate"
  mv -nT -- "$candidate" "$data_directory"
  [[ ! -e "$candidate" ]] || fail 'Teleport data directory already exists'
)

publish_host_file() (
  local source=$1 destination=$2 permissions=$3 temporary
  temporary=$(mktemp "$destination.XXXXXXXX")
  trap 'rm -f -- "$temporary"' EXIT
  install -m "$permissions" -o root -g root "$source" "$temporary"
  ln -T -- "$temporary" "$destination"
)

# До первого запуска у службы ещё нет собственной базы пользователей.
# Вложенные данные чужой службы не могут стать источником полномочий.
check_inactive_data() {
  local other
  other=$(find "$data_directory" -mindepth 1 -maxdepth 1 ! -name certs ! -name kubeconfig -print -quit)
  [[ -z "$other" ]] || fail 'unexpected pre-existing Teleport state'
}

# В пустом Auth Service не принимаем ранее заведённые подключения GitHub.
# От гонки после чтения дополнительно защищает создание без флага force.
check_identity_vacancy() {
  teleport_ctl --config="$config_file" get github --format=json |
    jq -e 'type == "array" and length == 0' >/dev/null ||
    fail 'pre-existing GitHub connector requires separate review'
  if ((phase == 5)); then
    teleport_ctl --config="$config_file" get roles --format=json |
      jq -e --arg name "$role_name" 'type == "array" and all(.[]; .metadata.name != $name)' >/dev/null ||
      fail 'pre-existing Teleport role requires separate review'
  fi
}

prepare_attempt() {
  if ((phase == 0)); then
    check_checkpoint
    check_account_free
    useradd --create-home --shell /bin/bash --user-group --comment "kodex-$host_attempt" "$ssh_login"
    save_checkpoint 1
  fi
  if ((phase == 1)); then
    check_checkpoint
    prepare_host_data
    save_checkpoint 2
  fi
  if ((phase == 2)); then
    check_checkpoint
    teleport configure --test="$candidate_config" >/dev/null || fail 'Teleport host configuration is invalid'
    publish_host_file "$candidate_config" "$config_file" 0600
    save_checkpoint 3
  fi
  if ((phase == 3)); then
    check_checkpoint
    check_unit_free
    publish_host_file "$candidate_unit" "$unit_file" 0644
    save_checkpoint 4
  fi
  if ((phase == 4)); then
    check_checkpoint
    systemctl daemon-reload
    local overrides
    overrides=$(systemctl show -p DropInPaths --value teleport.service)
    [[ "$(systemctl show -p FragmentPath --value teleport.service)" == "$unit_file" && -z "$overrides" ]] ||
      fail 'unexpected Teleport unit source'
    systemctl enable teleport >/dev/null
    service_evidence before-start
    check_checkpoint
    check_inactive_data
    systemctl start teleport
    save_checkpoint 5
  fi
  wait_for_teleport
}
