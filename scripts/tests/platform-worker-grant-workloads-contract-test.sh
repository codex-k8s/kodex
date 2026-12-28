#!/usr/bin/env sh
set -eu
export LC_ALL=C

repository_root="$(CDPATH='' cd -- "$(dirname -- "$0")/../.." && pwd)"
policy="$repository_root/deploy/k8s/base/internal-rpc-authority-publisher/authority-policy.json"
migrations="$repository_root/services/internal/control-plane/cmd/cli/migrations"

temporary_directory="$(mktemp -d)"
trap 'rm -rf "$temporary_directory"' EXIT HUP INT TERM

jq -er '.policy.authority_proof_producers[] | select(.application_credential == "PLATFORM_WORKER_GRANT") | .caller_workload_id' "$policy" \
  >"$temporary_directory/producers"
sort -u "$temporary_directory/producers" >"$temporary_directory/policy-workloads"

# Имена миграций начинаются с 14 цифр, поэтому glob в C-локали идёт по версии.
# Проверяем последнее изменение в Up. Удаление без замены закрывает проверку.
awk -F "'" '
  FNR == 1 { up = 0; statement = "" }
  /^-- \+goose Up[[:space:]]*$/ { up = 1 }
  /^-- \+goose Down[[:space:]]*$/ { up = 0 }
  !up || /^[[:space:]]*--/ { next }
  {
    statement = statement " " $0
    if ($0 !~ /;/) next
    sql = tolower(statement)
    gsub(/[[:space:]]+/, " ", sql)
    if (sql ~ /(drop|add) constraint worker_grant_high_watermarks_workload_id_check([ ,;]|$)/) {
      latest = FILENAME
      workloads = ""
      if (sql ~ /add constraint worker_grant_high_watermarks_workload_id_check check *\(workload_id in *\(/) {
        count = split(statement, literals, FS)
        for (i = 2; i <= count; i += 2) workloads = workloads literals[i] "\n"
      }
    }
    statement = ""
  }
  END {
    if (!workloads) {
      print "platform worker grant workload constraint missing or unsupported" > "/dev/stderr"
      exit 1
    }
    print latest > path
    printf "%s", workloads
  }
' path="$temporary_directory/latest" "$migrations"/[0-9]*.sql >"$temporary_directory/workloads"
migration="$(cat "$temporary_directory/latest")"
sort -u "$temporary_directory/workloads" >"$temporary_directory/migration-workloads"

if ! cmp -s "$temporary_directory/policy-workloads" "$temporary_directory/migration-workloads"; then
  printf 'platform worker grant workload constraint in %s does not match authority policy\n' "${migration##*/}" >&2
  diff -u "$temporary_directory/policy-workloads" "$temporary_directory/migration-workloads" >&2 || true
  exit 1
fi

printf '%s\n' 'platform worker grant workload contract: PASS'
