#!/usr/bin/env bash
# shellcheck shell=bash

kodex_load_env() {
  local env_file=$1 line key value mode line_number=0
  [[ -f "$env_file" && -r "$env_file" && ! -L "$env_file" ]] || {
    printf 'Kodex env loading failed: .kodex-env is absent or unreadable\n' >&2
    return 1
  }
  mode=$(stat -c '%a' "$env_file")
  (((8#$mode & 0077) == 0)) || {
    printf 'Kodex env loading failed: .kodex-env permissions must be 0600\n' >&2
    return 1
  }
  declare -A seen=()
  while IFS= read -r line || [[ -n "$line" ]]; do
    line_number=$((line_number + 1))
    line=${line%$'\r'}
    [[ -z "$line" || "$line" =~ ^[[:space:]]*# ]] && continue
    if [[ ! "$line" =~ ^(KODEX_[A-Z0-9_]+)=(.*)$ ]]; then
      printf 'Kodex env loading failed: invalid line %d\n' "$line_number" >&2
      return 1
    fi
    key=${BASH_REMATCH[1]}
    value=${BASH_REMATCH[2]}
    [[ -z "${seen[$key]:-}" ]] || {
      printf 'Kodex env loading failed: duplicate key %s\n' "$key" >&2
      return 1
    }
    seen[$key]=true
    if [[ "$value" =~ ^\'(.*)\'$ || "$value" =~ ^\"(.*)\"$ ]]; then
      value=${BASH_REMATCH[1]}
    fi
    # Проверяются буквальные маркеры shell, их нельзя интерполировать.
    # shellcheck disable=SC2016
    [[ "$value" != *'`'* && "$value" != *'$('* && "$value" != *$'\n'* ]] || {
      printf 'Kodex env loading failed: unsafe value for %s\n' "$key" >&2
      return 1
    }
    printf -v "$key" '%s' "$value"
    export "${key?}"
  done <"$env_file"
}

# Рабочее дерево может измениться между проверкой мастером и запуском этапа.
# Ошибка чтения статуса Git не означает, что дерево чистое.
kodex_workflow_revision() (
  local root=$1 expected=$2 sha changes top
  unset -v "${!GIT_@}"
  cd -- "$root" || return 1
  top=$(git rev-parse --show-toplevel) || return 1
  [[ "$top" == "$(pwd -P)" ]] || return 1
  git ls-files --error-unmatch -- install.sh >/dev/null || return 1
  sha=$(git rev-parse HEAD) || return 1
  [[ "$sha" =~ ^[a-f0-9]{40}$ && ( -z "$expected" || "$expected" == "$sha" ) ]] || return 1
  changes=$(git status --porcelain --untracked-files=no) || return 1
  [[ -z "$changes" ]] || return 1
  printf '%s' "$sha"
)

# Оба workflow отправляются с --ref main. При ошибке чтения даже полный
# вывод gh не подтверждает, что будет запущена согласованная ревизия.
kodex_workflow_main() {
  local expected=$1 observed
  observed=$(GH_HOST=github.com GH_TOKEN="$GH_TOKEN" gh api repos/codex-k8s/kodex/git/ref/heads/main \
    --jq 'select(.ref == "refs/heads/main" and .object.type == "commit") | .object.sha' 2>/dev/null) || return 1
  [[ "$observed" == "$expected" ]]
}

kodex_require_env() {
  local key
  for key in "$@"; do
    [[ -n "${!key:-}" ]] || {
      printf 'Kodex env validation failed: %s is required\n' "$key" >&2
      return 1
    }
  done
}
