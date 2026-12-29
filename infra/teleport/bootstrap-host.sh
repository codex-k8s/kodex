#!/usr/bin/env bash
set -euo pipefail

fail() {
  printf 'Kodex Teleport host bootstrap failed: %s\n' "$*" >&2
  exit 1
}

usage() {
  printf '%s\n' \
    "Usage: $0 --mode preflight|apply|readback --host <exact-DNS>" \
    '  --backend-address <private-IPv4> --kube-cluster-name <name>' \
    '  --kubeconfig <root-owned-path> --github-client-id-file <path>' \
    '  --github-client-secret-file <path> --github-organization <name>' \
    '  --github-team <slug> [--ssh-login <name>] [--kubernetes-group <name>] [--new-host-only]' \
    '  [--host-attempt <id> [--resume-host [--reviewed-host-sha256 <sha256>]]]' >&2
}

new_host_only=false
host_attempt=""
resume_host=false
reviewed_host=""
mode=""
host=""
backend_address=""
kube_cluster_name=kodex-dev
kubeconfig=/etc/rancher/k3s/k3s.yaml
github_client_id_file=""
github_client_secret_file=""
github_organization=""
github_team=""
ssh_login=kodex-teleport
kubernetes_group=kodex-teleport-dev-observers
while (($# > 0)); do
  case "$1" in
    --host-attempt) host_attempt=${2:-}; shift 2 ;;
    --resume-host) resume_host=true; shift ;;
    --reviewed-host-sha256) reviewed_host=${2:-}; shift 2 ;;
    --new-host-only) new_host_only=true; shift ;;
    --mode) mode=${2:-}; shift 2 ;;
    --host) host=${2:-}; shift 2 ;;
    --backend-address) backend_address=${2:-}; shift 2 ;;
    --kube-cluster-name) kube_cluster_name=${2:-}; shift 2 ;;
    --kubeconfig) kubeconfig=${2:-}; shift 2 ;;
    --github-client-id-file) github_client_id_file=${2:-}; shift 2 ;;
    --github-client-secret-file) github_client_secret_file=${2:-}; shift 2 ;;
    --github-organization) github_organization=${2:-}; shift 2 ;;
    --github-team) github_team=${2:-}; shift 2 ;;
    --ssh-login) ssh_login=${2:-}; shift 2 ;;
    --kubernetes-group) kubernetes_group=${2:-}; shift 2 ;;
    --help) usage; exit 0 ;;
    *) usage; fail "unsupported argument: $1" ;;
  esac
done

case "$mode" in preflight|apply|readback) ;; *) fail 'mode is invalid' ;; esac
((EUID == 0)) || fail 'host bootstrap must run as root'
[[ "$host" =~ ^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$ && "$host" == *.* ]] ||
  fail 'Teleport host must be an exact DNS name'
[[ "$kube_cluster_name" =~ ^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$ ]] ||
  fail 'Teleport Kubernetes cluster name is invalid'
[[ "$ssh_login" =~ ^[a-z_][a-z0-9_-]{0,30}$ ]] || fail 'Teleport SSH login is invalid'
[[ "$kubernetes_group" =~ ^[a-z0-9]([a-z0-9:-]*[a-z0-9])?$ ]] ||
  fail 'Teleport Kubernetes group is invalid'
python3 - "$backend_address" <<'PY' || fail 'Teleport backend address must be a private non-loopback IPv4 address'
import ipaddress
import sys

address = ipaddress.ip_address(sys.argv[1])
if address.version != 4 or not address.is_private or address.is_loopback or address.is_unspecified:
    raise SystemExit(1)
PY
for command_name in cmp curl getent id jq openssl passwd python3 sha256sum stat systemctl \
  tctl teleport useradd yq; do
  command -v "$command_name" >/dev/null 2>&1 || fail "$command_name is required"
done
[[ "$kubeconfig" == /* && -f "$kubeconfig" && ! -L "$kubeconfig" ]] ||
  fail 'root-owned Kubernetes configuration is invalid'
[[ "$(stat -c '%u' "$kubeconfig")" == 0 && $((8#$(stat -c '%a' "$kubeconfig") & 8#077)) == 0 ]] ||
  fail 'root-owned Kubernetes configuration is not private'

config_file=/etc/teleport.yaml
data_directory=/var/lib/teleport
set_material_paths() {
  certificate_directory=$data_directory/certs
  system_ca_file=/etc/ssl/certs/ca-certificates.crt
  ca_key_file=$certificate_directory/internal-ca.key
  ca_certificate_file=$certificate_directory/internal-ca.crt
  proxy_key_file=$certificate_directory/proxy.key
  proxy_certificate_file=$certificate_directory/proxy.crt
  trust_bundle_file=$certificate_directory/trust-bundle.pem
  teleport_kubeconfig=$data_directory/kubeconfig
}
set_material_paths
unit_file=/etc/systemd/system/teleport.service
role_name=kodex-dev-access

teleport_ctl() {
  SSL_CERT_FILE="$trust_bundle_file" tctl "$@"
}

validate_credential_file() {
  local path=$1
  [[ "$path" == /* && -f "$path" && -s "$path" && ! -L "$path" &&
    $((8#$(stat -c '%a' "$path") & 8#077)) == 0 ]] ||
    fail 'GitHub OAuth credential file is invalid or not private'
}

validate_identity_inputs() {
  validate_credential_file "$github_client_id_file"
  validate_credential_file "$github_client_secret_file"
  [[ "$github_organization" =~ ^[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?$ ]] ||
    fail 'GitHub organization is invalid'
  [[ "$github_team" =~ ^[a-z0-9]([a-z0-9-]*[a-z0-9])?$ ]] ||
    fail 'GitHub team slug is invalid'
}

render_config() {
  local output=$1
  HOST="$host" BACKEND_ADDRESS="$backend_address" KUBE_CLUSTER_NAME="$kube_cluster_name" \
    SSH_LOGIN="$ssh_login" DATA_DIRECTORY="$data_directory" \
    PROXY_KEY_FILE="$proxy_key_file" PROXY_CERTIFICATE_FILE="$proxy_certificate_file" \
    TELEPORT_KUBECONFIG="$teleport_kubeconfig" yq -n -o=yaml '
      .version = "v3" |
      .teleport.nodename = strenv(KUBE_CLUSTER_NAME) |
      .teleport.data_dir = strenv(DATA_DIRECTORY) |
      .teleport.log.output = "stderr" |
      .teleport.log.severity = "INFO" |
      .teleport.log.format.output = "text" |
      .auth_service.enabled = true |
      .auth_service.listen_addr = "127.0.0.1:3025" |
      .auth_service.cluster_name = strenv(HOST) |
      .auth_service.proxy_listener_mode = "multiplex" |
      .auth_service.authentication.type = "github" |
      .auth_service.authentication.connector_name = "github" |
      .auth_service.authentication.local_auth = false |
      .auth_service.authentication.second_factors = ["sso"] |
      .proxy_service.enabled = true |
      .proxy_service.web_listen_addr = strenv(BACKEND_ADDRESS) + ":3080" |
      .proxy_service.public_addr = [strenv(HOST) + ":443"] |
      .proxy_service.trust_x_forwarded_for = true |
      .proxy_service.https_keypairs = [{"key_file":strenv(PROXY_KEY_FILE),"cert_file":strenv(PROXY_CERTIFICATE_FILE)}] |
      .proxy_service.https_keypairs_reload_interval = "12h" |
      .ssh_service.enabled = true |
      .ssh_service.listen_addr = "127.0.0.1:3022" |
      .ssh_service.labels.environment = "development" |
      .kubernetes_service.enabled = true |
      .kubernetes_service.listen_addr = "127.0.0.1:3026" |
      .kubernetes_service.kubeconfig_file = strenv(TELEPORT_KUBECONFIG) |
      .kubernetes_service.labels.environment = "development"
    ' >"$output"
}

render_unit() {
  local output=$1
  cat >"$output" <<'EOF'
[Unit]
Description=Teleport access plane for Kodex development
Documentation=https://goteleport.com/docs/
Wants=network-online.target
After=network-online.target k3s.service kodex-local-api-address.service

[Service]
Type=simple
User=root
Group=root
UMask=0077
ExecStart=/usr/local/bin/teleport start --config=/etc/teleport.yaml
Restart=on-failure
RestartSec=5s
LimitNOFILE=1048576
PrivateTmp=true
Environment=SSL_CERT_FILE=/var/lib/teleport/certs/trust-bundle.pem

[Install]
WantedBy=multi-user.target
EOF
}

ensure_certificates() {
  install -d -m 0700 -o root -g root "$certificate_directory"
  [[ -f "$system_ca_file" && -s "$system_ca_file" ]] ||
    fail 'system CA bundle is unavailable'
  if [[ ! -s "$ca_key_file" || ! -s "$ca_certificate_file" ]]; then
    openssl genpkey -algorithm EC -pkeyopt ec_paramgen_curve:P-256 -out "$ca_key_file" >/dev/null 2>&1
    openssl req -x509 -new -sha256 -key "$ca_key_file" -out "$ca_certificate_file" \
      -days 3650 -subj '/CN=Kodex Teleport Host Internal CA' \
      -addext 'basicConstraints=critical,CA:TRUE' \
      -addext 'keyUsage=critical,keyCertSign,cRLSign' >/dev/null 2>&1
  fi
  chmod 0600 "$ca_key_file"
  chmod 0644 "$ca_certificate_file"

  local renew_certificate=false temporary_directory extension_file
  if [[ ! -s "$proxy_key_file" || ! -s "$proxy_certificate_file" ]] ||
    ! openssl x509 -in "$proxy_certificate_file" -noout -checkend 2592000 >/dev/null 2>&1 ||
    ! openssl verify -CAfile "$ca_certificate_file" "$proxy_certificate_file" >/dev/null 2>&1 ||
    ! openssl x509 -in "$proxy_certificate_file" -noout -checkhost "$host" >/dev/null 2>&1; then
    renew_certificate=true
  fi
  if [[ "$renew_certificate" == true ]]; then
    temporary_directory=$(mktemp -d)
    extension_file=$temporary_directory/extensions.cnf
    printf '%s\n' \
      'basicConstraints=critical,CA:FALSE' \
      'keyUsage=critical,digitalSignature,keyEncipherment' \
      'extendedKeyUsage=serverAuth' \
      "subjectAltName=DNS:$host" >"$extension_file"
    openssl genpkey -algorithm EC -pkeyopt ec_paramgen_curve:P-256 -out "$proxy_key_file" >/dev/null 2>&1
    openssl req -new -sha256 -key "$proxy_key_file" -subj "/CN=$host" \
      -out "$temporary_directory/proxy.csr" >/dev/null 2>&1
    openssl x509 -req -sha256 -in "$temporary_directory/proxy.csr" \
      -CA "$ca_certificate_file" -CAkey "$ca_key_file" -CAcreateserial \
      -days 397 -extfile "$extension_file" -out "$proxy_certificate_file" >/dev/null 2>&1
    rm -rf -- "$temporary_directory"
  fi
  chmod 0600 "$proxy_key_file"
  chmod 0644 "$proxy_certificate_file"

  [[ ! -e "$trust_bundle_file" || (-f "$trust_bundle_file" && ! -L "$trust_bundle_file") ]] ||
    fail 'Teleport trust bundle path is unsafe'
  local temporary_bundle
  temporary_bundle=$(mktemp "$certificate_directory/.trust-bundle.XXXXXX")
  cat "$system_ca_file" "$ca_certificate_file" >"$temporary_bundle"
  chmod 0644 "$temporary_bundle"
  mv -- "$temporary_bundle" "$trust_bundle_file"
}

readback_certificates() {
  for path in "$ca_certificate_file" "$proxy_certificate_file" "$trust_bundle_file"; do
    [[ -f "$path" && ! -L "$path" ]] || fail 'Teleport certificate is absent or unsafe'
  done
  [[ -f "$ca_key_file" && -f "$proxy_key_file" && ! -L "$ca_key_file" && ! -L "$proxy_key_file" &&
    "$(stat -c '%a' "$ca_key_file")" == 600 && "$(stat -c '%a' "$proxy_key_file")" == 600 ]] ||
    fail 'Teleport private key permissions are invalid'
  cmp --silent "$trust_bundle_file" <(cat "$system_ca_file" "$ca_certificate_file") ||
    fail 'Teleport trust bundle differs from the supported CA set'
  openssl verify -CAfile "$trust_bundle_file" "$proxy_certificate_file" >/dev/null ||
    fail 'Teleport backend certificate chain is invalid'
  openssl x509 -in "$proxy_certificate_file" -noout -checkhost "$host" >/dev/null ||
    fail 'Teleport backend certificate identity is invalid'
  openssl x509 -in "$proxy_certificate_file" -noout -checkend 2592000 >/dev/null ||
    fail 'Teleport backend certificate expires too soon'
}

render_teleport_kubeconfig() {
  local candidate=$1
  if ! KUBE_CLUSTER_NAME="$kube_cluster_name" yq -o=yaml '
    select(
      (.clusters | length) == 1 and (.contexts | length) == 1 and
      (.users | length) == 1
    ) |
    .clusters[0].name = strenv(KUBE_CLUSTER_NAME) |
    .contexts[0].name = strenv(KUBE_CLUSTER_NAME) |
    .contexts[0].context.cluster = strenv(KUBE_CLUSTER_NAME) |
    ."current-context" = strenv(KUBE_CLUSTER_NAME)
  ' "$kubeconfig" >"$candidate" || [[ ! -s "$candidate" ]]; then
    rm -f -- "$candidate"
    fail 'root-owned Kubernetes configuration cannot be normalized for Teleport'
  fi
  chmod 0600 "$candidate"
}

install_teleport_kubeconfig() {
  local candidate
  candidate=$(mktemp "$data_directory/.kubeconfig.XXXXXX")
  render_teleport_kubeconfig "$candidate"
  mv -- "$candidate" "$teleport_kubeconfig"
}

readback_teleport_kubeconfig() {
  [[ -f "$teleport_kubeconfig" && ! -L "$teleport_kubeconfig" &&
    "$(stat -c '%u' "$teleport_kubeconfig")" == 0 &&
    "$(stat -c '%a' "$teleport_kubeconfig")" == 600 ]] ||
    fail 'Teleport Kubernetes configuration is unsafe'
  KUBE_CLUSTER_NAME="$kube_cluster_name" yq -e '
    (.clusters | length) == 1 and (.contexts | length) == 1 and
    (.users | length) == 1 and
    .clusters[0].name == strenv(KUBE_CLUSTER_NAME) and
    .contexts[0].name == strenv(KUBE_CLUSTER_NAME) and
    .contexts[0].context.cluster == strenv(KUBE_CLUSTER_NAME) and
    ."current-context" == strenv(KUBE_CLUSTER_NAME)
  ' "$teleport_kubeconfig" >/dev/null ||
    fail 'Teleport Kubernetes configuration differs from the supported profile'
}

# Совпадения файлов недостаточно. При потере связи после записи служба
# могла остаться на прежних данных. Сверяем также время старта и поколение.
running_host_evidence() {
  {
    require_absent "$unit_file.d"
    host_data_evidence
    file_evidence "$config_file" 600
    file_evidence "$unit_file" 644
    service_evidence
  } | sha256sum
}

same_material() {
  local status=0
  cmp -s "$1" "$2" || status=$?
  ((status == 0 || status == 1)) || fail 'Teleport host file comparison failed'
  return "$status"
}

running_material_matches() {
  local started expiry expires_at now status=0
  cat "$system_ca_file" "$ca_certificate_file" >"$temporary_directory/trust-bundle" ||
    fail 'Teleport trust bundle comparison failed'
  same_material "$candidate_config" "$config_file" &&
    same_material "$candidate_unit" "$unit_file" &&
    same_material "$temporary_directory/kubeconfig" "$teleport_kubeconfig" &&
    same_material "$temporary_directory/trust-bundle" "$trust_bundle_file" || return 1
  # Обновляем истекающий сертификат. Сбой чтения сам по себе не повод для замены.
  expiry=$(LC_ALL=C openssl x509 -in "$proxy_certificate_file" -noout -enddate) ||
    fail 'Teleport certificate expiration is unavailable'
  [[ "$expiry" == notAfter=?* ]] || fail 'Teleport certificate expiration is unknown'
  expires_at=$(LC_ALL=C date -u -d "${expiry#notAfter=}" +%s) || fail 'Teleport certificate expiration is invalid'
  now=$(date +%s) || fail 'Teleport host clock is unavailable'
  ((expires_at > now + 2592000)) || return 1
  readback_certificates
  readback_teleport_kubeconfig
  started=$(LC_ALL=C TZ=UTC systemctl show --timestamp=us --property=ExecMainStartTimestamp --value teleport.service) ||
    fail 'Teleport process start time is unavailable'
  python3 -I - "$started" "$config_file" "$unit_file" "$teleport_kubeconfig" "$ca_key_file" \
    "$ca_certificate_file" "$proxy_key_file" "$proxy_certificate_file" "$trust_bundle_file" \
    /usr/local/bin/teleport <<'PYTIME' || status=$?
import calendar
import datetime
import os
import sys
import time

try:
    stamp = datetime.datetime.strptime(sys.argv[1], "%a %Y-%m-%d %H:%M:%S.%f UTC")
    start = calendar.timegm(stamp.timetuple()) * 10**9 + stamp.microsecond * 1000
    if start <= 0 or start > time.time_ns():
        raise SystemExit(2)
    current = all(os.stat(path).st_ctime_ns < start for path in sys.argv[2:])
except (OSError, ValueError):
    raise SystemExit(2)
raise SystemExit(0 if current else 3)
PYTIME
  ((status == 0 || status == 3)) || fail 'Teleport process start time cannot be verified'
  ((status == 0))
}

# Код 1 от jq означает отличие данных, только если сам tctl завершился
# успешно. Недоступность Auth Service не разрешает повторную запись.
identity_difference() {
  if [[ "$1" == compare && "$2" == 0 && "$3" == 1 ]]; then return 1; fi
  fail "$4"
}

verify_role() {
  teleport_ctl --config="$config_file" get "role/$role_name" --format=json | jq -e \
    --arg login "$ssh_login" --arg group "$kubernetes_group" '
      if type != "array" or length != 1 or .[0].kind != "role" or .[0].metadata.name != "kodex-dev-access" then
        error("unexpected Teleport identity")
      else . end |
      .[0].version == "v8" and
      (.[0].spec | keys | sort) == ["allow","deny","options"] and
      (.[0].spec.allow | keys | sort) ==
        ["kubernetes_groups","kubernetes_labels","kubernetes_resources","logins","node_labels"] and
      .[0].spec.allow.logins == [$login] and
      .[0].spec.allow.node_labels.environment == "development" and
      .[0].spec.allow.node_labels == {"environment":"development"} and
      .[0].spec.allow.kubernetes_labels.environment == "development" and
      .[0].spec.allow.kubernetes_labels == {"environment":"development"} and
      .[0].spec.allow.kubernetes_groups == [$group] and
      .[0].spec.allow.kubernetes_resources ==
        [{"api_group":"*","kind":"*","name":"*","namespace":"*","verbs":["*"]}] and
      .[0].spec.deny == {} and
      .[0].spec.options.forward_agent == false and
      .[0].spec.options.ssh_file_copy == false and
      .[0].spec.options.create_db_user == false and
      .[0].spec.options.create_desktop_user == false and
      .[0].spec.options.max_session_ttl == "8h0m0s"
    ' >/dev/null || identity_difference "${1:-}" "${PIPESTATUS[0]}" "${PIPESTATUS[1]}" \
      'Teleport bounded development role readback failed'
}

verify_connector() {
  teleport_ctl --config="$config_file" get github/github --format=json --with-secrets | jq -e \
    --arg host "$host" --arg organization "$github_organization" --arg team "$github_team" \
    --rawfile client_id "$github_client_id_file" --rawfile client_secret "$github_client_secret_file" '
      if type != "array" or length != 1 or .[0].kind != "github" or .[0].metadata.name != "github" then
        error("unexpected Teleport identity")
      else . end |
      .[0].version == "v3" and
      (.[0].spec | keys | sort) ==
        ["api_endpoint_url","client_id","client_secret","display","endpoint_url","redirect_url","teams_to_logins","teams_to_roles"] and
      .[0].spec.client_id == ($client_id | rtrimstr("\n")) and
      .[0].spec.client_secret == ($client_secret | rtrimstr("\n")) and
      .[0].spec.display == "GitHub" and
      .[0].spec.endpoint_url == "" and .[0].spec.api_endpoint_url == "" and
      .[0].spec.teams_to_logins == null and
      .[0].spec.redirect_url == ("https://" + $host + "/v1/webapi/github/callback") and
      .[0].spec.teams_to_roles ==
        [{"organization":$organization,"team":$team,"roles":["kodex-dev-access"]}]
    ' >/dev/null || identity_difference "${1:-}" "${PIPESTATUS[0]}" "${PIPESTATUS[1]}" \
      'Teleport GitHub connector readback failed'
}

# У прежнего CLI нет журнала шагов. Читаем список перед записью,
# чтобы после обрыва создать только отсутствующий объект без замены.
apply_host_identity() {
  local kind=$1 name=$2 candidate=$3 count
  local -a flags=()
  require_unprivileged_account
  count=$(teleport_ctl --config="$config_file" get "$kind" --format=json | jq -er --arg name "$name" '
    select(type == "array" and all(.[]; (.metadata.name | type) == "string")) |
    map(select(.metadata.name == $name)) | length
  ') || fail 'Teleport identity inventory is unavailable'
  case "$count" in
    0) ;;
    1)
      if [[ "$kind" == roles ]]; then
        if verify_role compare; then return; fi
      elif verify_connector compare; then
        return
      fi
      flags=(-f)
      ;;
    *) fail 'Teleport identity inventory is ambiguous' ;;
  esac
  require_unprivileged_account
  if [[ -n "$running_id" ]]; then
    [[ "$(running_host_evidence)" == "$running_id" ]] || fail 'Teleport service changed before identity update'
  fi
  teleport_ctl --config="$config_file" create "${flags[@]}" "$candidate" >/dev/null
}

wait_for_teleport() {
  for _ in $(seq 1 90); do
    systemctl is-active --quiet teleport &&
      teleport_ctl --config="$config_file" status >/dev/null 2>&1 && break
    sleep 2
  done
  systemctl is-active --quiet teleport || fail 'Teleport host service is unavailable'
  teleport_ctl --config="$config_file" status >/dev/null 2>&1 || fail 'Teleport Auth Service is unavailable'
}

# shellcheck source=infra/teleport/host-checkpoint.sh
source "$(dirname -- "${BASH_SOURCE[0]}")/host-checkpoint.sh"
if [[ -n "$host_attempt" ]]; then
  [[ "$new_host_only" == true && "$host_attempt" =~ ^[a-f0-9]{32}$ &&
     "$ssh_login" == kodex-teleport && "$kubernetes_group" == kodex-teleport-dev-observers ]] ||
    fail 'invalid Teleport host attempt'
elif [[ "$resume_host" == true ]]; then
  fail 'Teleport host attempt required'
fi
if [[ "$resume_host" == true && "$mode" == apply ]]; then
  [[ "$reviewed_host" =~ ^[a-f0-9]{64}$ ]] || fail 'reviewed Teleport checkpoint required'
elif [[ -n "$reviewed_host" || ( "$resume_host" == true && "$mode" == readback ) ]]; then
  fail 'unexpected Teleport continuation'
fi
validate_identity_inputs
[[ -x /usr/bin/sudo && -f /usr/bin/sudo ]] || fail 'sudo policy inspection is required'
if [[ "$mode" == apply || -n "$host_attempt" ]]; then
  lock_host_setup
fi
if [[ "$resume_host" == true || ( -n "$host_attempt" && "$mode" == readback ) ]]; then
  open_checkpoint
elif [[ "$new_host_only" == true && "$mode" != readback ]]; then
  [[ "$ssh_login" == kodex-teleport && "$kubernetes_group" == kodex-teleport-dev-observers ]] ||
    fail 'unexpected development access profile'
  check_account_free
  for candidate in "$config_file" "$data_directory" "$unit_file" "$unit_file.d" "$checkpoint_dir"; do
    require_absent "$candidate"
  done
  check_unit_free
  if [[ -n "$host_attempt" && "$mode" == apply ]]; then
    checkpoint_digest 0 >/dev/null
    mkdir -m 0700 "$checkpoint_dir"
    save_checkpoint 0
  fi
elif [[ "$mode" == apply && -e "$checkpoint_dir" ]]; then
  # Старый клиент не может перезаписать незавершённую попытку мастера.
  if [[ ! -f "$checkpoint_file" || -L "$checkpoint_file" ]] ||
     ! grep -Eq '^7 [a-f0-9]{64}$' "$checkpoint_file"; then
    fail 'unfinished Teleport setup requires review'
  fi
fi

if [[ "$mode" == preflight ]]; then
  if [[ "$new_host_only" == false ]]; then
    account_status=0
    getent passwd "$ssh_login" >/dev/null || account_status=$?
    case "$account_status" in
      0) require_unprivileged_account ;;
      2) ;;
      *) fail 'Teleport SSH account lookup failed' ;;
    esac
  fi
  [[ -d /run/systemd/system ]] || fail 'systemd is required'
  printf 'Kodex Teleport host preflight completed\n'
  exit 0
fi

running_id=""
if [[ "$mode" == apply ]]; then
  temporary_directory=$(mktemp -d)
  cleanup() { rm -rf -- "$temporary_directory"; }
  trap cleanup EXIT
  candidate_config=$temporary_directory/teleport.yaml
  candidate_unit=$temporary_directory/teleport.service
  render_config "$candidate_config"
  render_unit "$candidate_unit"
  if [[ "$new_host_only" == false ]]; then
    activation=$(systemctl show -p ActiveState --value teleport.service) || fail 'Teleport activation is unknown'
    case "$activation" in
      active|inactive|failed) ;;
      *) fail 'Teleport activation is unknown or in progress' ;;
    esac
  fi
  if [[ "$new_host_only" == false && "$activation" == active ]]; then
    require_unprivileged_account
    before=$(running_host_evidence)
    render_teleport_kubeconfig "$temporary_directory/kubeconfig"
    password_state=$(LC_ALL=C passwd -S "$ssh_login") || fail 'Teleport SSH account lock status is unavailable'
    [[ "$password_state" == "$ssh_login L "* ]] || fail 'Teleport SSH account must be locked'
    if running_material_matches; then
      running_id=$(running_host_evidence)
      [[ "$running_id" == "$before" ]] || fail 'Teleport service changed during host comparison'
    fi
  fi
  if [[ -n "$host_attempt" ]]; then
    prepare_attempt
  elif [[ -z "$running_id" ]]; then
    if [[ "$new_host_only" == true ]] || ! getent passwd "$ssh_login" >/dev/null; then
      useradd --create-home --shell /bin/bash --user-group "$ssh_login"
    fi
    require_unprivileged_account
    if [[ "$new_host_only" == true ]]; then
      passwd --lock "$ssh_login" >/dev/null 2>&1 || fail 'Teleport password lock failed'
    else
      passwd --lock "$ssh_login" >/dev/null 2>&1 || true
    fi
    install -d -m 0700 -o root -g root "$data_directory"
    ensure_certificates
    install_teleport_kubeconfig
    teleport configure --test="$candidate_config" >/dev/null || fail 'Teleport host configuration is invalid'
    install -m 0600 -o root -g root "$candidate_config" "$config_file"
    install -m 0644 -o root -g root "$candidate_unit" "$unit_file"
    systemctl daemon-reload
    systemctl enable teleport >/dev/null
    require_unprivileged_account
    systemctl restart teleport
    wait_for_teleport
  fi

  role_file=$temporary_directory/role.json
  connector_file=$temporary_directory/github.json
  SSH_LOGIN="$ssh_login" KUBERNETES_GROUP="$kubernetes_group" jq -n '
    {
      kind:"role",version:"v8",metadata:{name:"kodex-dev-access"},
      spec:{
        options:{max_session_ttl:"8h0m0s",forward_agent:false,ssh_file_copy:false},
        allow:{
          logins:[env.SSH_LOGIN],
          node_labels:{environment:"development"},
          kubernetes_labels:{environment:"development"},
          kubernetes_groups:[env.KUBERNETES_GROUP]
        }
      }
    }
  ' >"$role_file"
  jq -n --rawfile client_id "$github_client_id_file" \
    --rawfile client_secret "$github_client_secret_file" \
    --arg redirect_url "https://$host/v1/webapi/github/callback" \
    --arg organization "$github_organization" --arg team "$github_team" '
      {
        kind:"github",version:"v3",metadata:{name:"github"},
        spec:{
          display:"GitHub",
          client_id:($client_id | rtrimstr("\n")),
          client_secret:($client_secret | rtrimstr("\n")),
          redirect_url:$redirect_url,
          teams_to_logins:null,
          teams_to_roles:[{organization:$organization,team:$team,roles:["kodex-dev-access"]}]
        }
      }
    ' >"$connector_file"
  chmod 0600 "$role_file" "$connector_file"
  if [[ -n "$host_attempt" ]]; then
    if ((phase == 5)); then
      check_identity_vacancy
      check_checkpoint
      teleport_ctl --config="$config_file" create "$role_file" >/dev/null
      save_checkpoint 6
    fi
    check_identity_vacancy
    check_checkpoint
    teleport_ctl --config="$config_file" create "$connector_file" >/dev/null
    save_checkpoint 7
  else
    apply_host_identity roles "$role_name" "$role_file"
    apply_host_identity github github "$connector_file"
  fi
fi

systemctl is-enabled --quiet teleport || fail 'Teleport host service is not enabled'
systemctl is-active --quiet teleport || fail 'Teleport host service is not active'
[[ -f "$config_file" && ! -L "$config_file" && "$(stat -c '%u' "$config_file")" == 0 &&
  $((8#$(stat -c '%a' "$config_file") & 8#077)) == 0 ]] || fail 'Teleport host configuration is unsafe'
host_data_evidence >/dev/null
teleport configure --test="$config_file" >/dev/null || fail 'Teleport host configuration readback failed'
readback_certificates
readback_teleport_kubeconfig
require_unprivileged_account
if [[ "$new_host_only" == true ]]; then
  LC_ALL=C passwd -S "$ssh_login" | grep -Eq '^kodex-teleport L ' ||
    fail 'dedicated Teleport password is not locked'
  yq -e -o=json '.clusters[0].cluster' "$kubeconfig" | jq -e --slurpfile target <(
    yq -e -o=json '.clusters[0].cluster' "$teleport_kubeconfig"
  ) '. == $target[0]' >/dev/null || fail 'Teleport Kubernetes target changed'
fi
HOST="$host" BACKEND_ADDRESS="$backend_address" TELEPORT_KUBECONFIG="$teleport_kubeconfig" \
  yq -e '
  .auth_service.enabled == true and
  .auth_service.authentication.type == "github" and
  .auth_service.authentication.local_auth == false and
  .proxy_service.enabled == true and
  .proxy_service.web_listen_addr == (strenv(BACKEND_ADDRESS) + ":3080") and
  (.proxy_service.public_addr | length) == 1 and
  .proxy_service.public_addr[0] == (strenv(HOST) + ":443") and
  .proxy_service.trust_x_forwarded_for == true and
  .ssh_service.enabled == true and
  .ssh_service.labels.environment == "development" and
  .kubernetes_service.enabled == true and
  .kubernetes_service.kubeconfig_file == strenv(TELEPORT_KUBECONFIG) and
  .kubernetes_service.labels.environment == "development"
' "$config_file" >/dev/null || fail 'Teleport host service configuration differs from the supported profile'
verify_role
verify_connector
curl --proto '=https' --tlsv1.2 --fail --silent --show-error \
  --resolve "$host:3080:$backend_address" --cacert "$ca_certificate_file" \
  "https://$host:3080/webapi/ping" | jq -e '.auth.type == "github"' >/dev/null ||
  fail 'Teleport host TLS endpoint readback failed'
if [[ -n "$running_id" ]]; then
  [[ "$(running_host_evidence)" == "$running_id" ]] || fail 'Teleport service changed during host readback'
fi
if [[ -n "$host_attempt" ]]; then check_checkpoint; else require_unprivileged_account; fi
printf 'Kodex Teleport host bootstrap completed: %s\n' "$mode"
