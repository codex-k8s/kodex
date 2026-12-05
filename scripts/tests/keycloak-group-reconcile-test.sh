#!/usr/bin/env bash
set -euo pipefail

fail() { printf 'Keycloak group reconcile test failed: %s\n' "$*" >&2; exit 1; }
repository_root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd -P)
bootstrap="$repository_root/tools/deploy/configure-keycloak.sh"
temporary_directory=$(mktemp -d)
trap 'rm -rf -- "$temporary_directory"' EXIT
group_state="$temporary_directory/groups.json"
operation_log="$temporary_directory/operations.log"
printf '[]\n' >"$group_state"
: >"$operation_log"
# The sourced production functions resolve this global at runtime.
# shellcheck disable=SC2034
realm=fixture

keycloak_request() {
  local operation=${1:-} resource=${2:-} assignment group_name
  shift 2
  case "$operation:$resource" in
    get:groups)
      cat "$group_state"
      ;;
    create:groups)
      group_name=""
      while (($# > 0)); do
        case "$1" in
          -r) shift 2 ;;
          -s)
            assignment=${2:-}
            shift 2
            [[ "$assignment" != name=* ]] || group_name=${assignment#name=}
            ;;
          *) return 1 ;;
        esac
      done
      [[ -n "$group_name" ]] || return 1
      jq -cS --arg id "group-$(($(jq 'length' "$group_state") + 1))" \
        --arg name "$group_name" \
        '. + [{id:$id,name:$name,path:("/" + $name)}]' \
        "$group_state" >"$group_state.next"
      mv -- "$group_state.next" "$group_state"
      printf 'create %s\n' "$group_name" >>"$operation_log"
      ;;
    get:realms/fixture)
      jq -cn --argjson registration "${REGISTRATION_ALLOWED:-false}" '{
        realm:"fixture",id:"realm-id",enabled:true,registrationAllowed:$registration,
        defaultRole:{name:"default-roles-fixture",clientRole:false,containerId:"realm-id"}
      }'
      ;;
    get:roles)
      jq -c '[select(. != null)]' "$login_role_state"
      ;;
    get:roles/kodex-login)
      jq -ce 'select(. != null)' "$login_role_state"
      ;;
    create:roles)
      [[ "$*" == *' -s name=kodex-login '* ]] || return 1
      printf '{"name":"kodex-login","id":"login-id","clientRole":false,"composite":false,"containerId":"realm-id"}\n' >"$login_role_state"
      printf 'create\n' >>"$login_log"
      ;;
    get:roles/default-roles-fixture/composites/realm)
      cat "$login_composites"
      ;;
    add-roles:-r)
      [[ "$operation $resource $*" == 'add-roles -r fixture --rname default-roles-fixture --rolename kodex-login' ]] || return 1
      jq -sc '.[0] + [.[1]]' "$login_composites" "$login_role_state" >"$login_composites.next"
      mv -- "$login_composites.next" "$login_composites"
      printf 'attach\n' >>"$login_log"
      ;;
    *) return 1 ;;
  esac
}

extract_function() {
  local function_name=$1
  awk -v signature="${function_name}() {" '
    $0 == signature { capture = 1 }
    capture { print }
    capture && /^}$/ { exit }
  ' "$bootstrap"
}

bash -n "$bootstrap"
# shellcheck disable=SC1090
source <(extract_function find_group_id)
# shellcheck disable=SC1090
source <(extract_function reconcile_group)

for group_name in kodex-admins kodex-owners kodex-monitoring kodex-developers; do
  reconcile_group "$group_name"
done
for group_name in kodex-admins kodex-owners kodex-monitoring kodex-developers; do
  reconcile_group "$group_name"
done

[[ "$(jq 'length' "$group_state")" == 4 ]] || fail 'repeated reconcile duplicated groups'
[[ "$(wc -l <"$operation_log")" == 4 ]] || fail 'repeated reconcile performed extra mutations'
jq -e '
  ([.[].name] | sort) ==
    ["kodex-admins", "kodex-developers", "kodex-monitoring", "kodex-owners"] and
  all(.[]; .path == ("/" + .name))
' "$group_state" >/dev/null || fail 'canonical root groups are invalid'

jq -cS '. + [{id:"duplicate",name:"kodex-admins",path:"/kodex-admins"}]' \
  "$group_state" >"$group_state.next"
mv -- "$group_state.next" "$group_state"
operations_before_duplicate=$(wc -l <"$operation_log")
if (reconcile_group kodex-admins) >"$temporary_directory/duplicate.out" \
  2>"$temporary_directory/duplicate.err"; then
  fail 'duplicate group names were accepted'
fi
grep -Fq 'Keycloak group is duplicated: kodex-admins' \
  "$temporary_directory/duplicate.err" || fail 'duplicate group failure is not explicit'
[[ "$(wc -l <"$operation_log")" == "$operations_before_duplicate" ]] ||
  fail 'duplicate group state was mutated before fail-closed rejection'

printf 'Keycloak group reconcile test completed\n'

# shellcheck disable=SC1090
source <(extract_function reconcile_control_center_login_role)
login_role_state="$temporary_directory/login-role.json"
login_composites="$temporary_directory/login-composites.json"
login_log="$temporary_directory/login-operations.log"
printf 'null\n' >"$login_role_state"
printf '[{"name":"existing-role","id":"existing"}]\n' >"$login_composites"
: >"$login_log"


reconcile_control_center_login_role apply
reconcile_control_center_login_role apply
reconcile_control_center_login_role readback
[[ "$(cat "$login_log")" == $'create\nattach' ]] || fail 'login role reconcile was not idempotent'
jq -e 'map(.name) == ["existing-role","kodex-login"]' "$login_composites" >/dev/null ||
  fail 'login role reconcile disturbed existing role mappings'
mv -- "$login_role_state" "$login_role_state.valid"
jq '.composite = true' "$login_role_state.valid" >"$login_role_state"
if (reconcile_control_center_login_role apply) 2>"$temporary_directory/role-composite.err"; then
  fail 'a role with inherited permissions was accepted for Control Center sign-in'
fi
grep -Fq 'login role must be a non-composite realm role' "$temporary_directory/role-composite.err" ||
  fail 'unsafe login role was rejected for an unexpected reason'
mv -- "$login_role_state.valid" "$login_role_state"
if (REGISTRATION_ALLOWED=true reconcile_control_center_login_role apply) 2>"$temporary_directory/role-registration.err"; then
  fail 'a realm with public registration was accepted for Control Center sign-in'
fi
grep -Fq 'realm login role target is invalid' "$temporary_directory/role-registration.err" ||
  fail 'public registration was rejected for an unexpected reason'
printf '[{"name":"existing-role","id":"existing"}]\n' >"$login_composites"
if (reconcile_control_center_login_role readback) 2>"$temporary_directory/role-missing.err"; then
  fail 'login role readback claimed an absent assignment'
fi
grep -Fq 'realm default Control Center login role is missing' "$temporary_directory/role-missing.err" ||
  fail 'missing default login role was rejected for an unexpected reason'
[[ "$(cat "$login_log")" == $'create\nattach' ]] || fail 'failed or read-only reconciliation changed roles'
printf 'Control Center first-access role tests completed\n'
