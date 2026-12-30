#!/usr/bin/env sh
set -eu
export TZ=UTC LC_ALL=C
config=/etc/kodex-skill-scanner/clamd.conf

ping_scanner() {
  timeout 5 clamdscan --config-file="$config" --ping=1 >/dev/null 2>&1
}

stop_scanner() {
  if [ -n "$child" ]; then
    kill "$child" 2>/dev/null || :
    for _ in 1 2 3 4 5; do
      kill -0 "$child" 2>/dev/null || break
      sleep 1
    done
    kill -KILL "$child" 2>/dev/null || :
    wait "$child" 2>/dev/null || :
    child=
  fi
}

# Kubelet снимает Ready со всего Pod при перезапуске контейнера. Перезапускаем
# только дочерний daemon, в том числе при старте с ещё пустым томом базы.
if [ "${1:-}" = supervise ]; then
  child=
  trap 'exit 0' TERM INT
  trap stop_scanner EXIT
  while :; do
    /usr/sbin/clamd --config-file="$config" >/dev/null 2>&1 &
    child=$!
    failures=0
    while kill -0 "$child" 2>/dev/null; do
      sleep 5
      if ping_scanner; then
        failures=0
      else
        failures=$((failures + 1))
        # Даём время на загрузку базы, включая плановое перечитывание.
        [ "$failures" -lt 36 ] || break
      fi
    done
    stop_scanner
    echo 'Scanner unavailable, retrying in 10 seconds' >&2
    sleep 10
  done
fi

# Ручная диагностика и прежние профили. Проверяем загруженную версию daemon.
config=${1:-$config}
ping_scanner
version=$(timeout 5 clamdscan --config-file="$config" --version)
case "$version" in
  'ClamAV '*/*/*) ;;
  *) echo 'Skill scanner database version is unavailable' >&2; exit 1 ;;
esac
stamp=${version#*/}
stamp=${stamp#*/}
database_time=$(date -u -D '%a %b %e %H:%M:%S %Y' -d "$stamp" +%s)
age=$(($(date -u +%s) - database_time))
[ "$age" -le 604800 ] && [ "$age" -ge -86400 ] || {
  echo 'Skill scanner database freshness check failed' >&2
  exit 1
}
