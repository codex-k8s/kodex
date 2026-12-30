#!/bin/sh
set -eu
export TZ=UTC LC_ALL=C

db=/var/lib/clamav
state=$db/.kodex-update
config=/etc/kodex-freshclam/freshclam.conf
if [ -n "${KODEX_CLAMAV_UI_MIRRORS:-}" ] && [ -f /etc/kodex-clamav-owner/freshclam.conf ]; then
  config=/etc/kodex-clamav-owner/freshclam.conf
  mirror=$(sed -n 's/^PrivateMirror //p' "$config")
  if [ -z "$mirror" ]; then mirror=https://database.clamav.net; fi
  case ",$KODEX_CLAMAV_UI_MIRRORS," in
    *,"$mirror",*) ;;
    *) echo 'Configured mirror is outside the installation allowlist' >&2; exit 1 ;;
  esac
fi

# CronJob исключает параллельные запуски по расписанию. Отдельно исключаем
# пересечение с Job первичной установки, в том числе при повторном apply.
exec 9>>"$db/.kodex-update.lock"
if ! flock -n 9; then
  echo 'Database update lock unavailable' >&2
  exit 1
fi

# Разбираем только версию локальной daily базы. Содержимое журналов, имена
# зеркал и строки внешнего сервера не сохраняем в статус или вывод контейнера.
database_version() {
  version=0
  built=0
  info=$(freshclam --config-file="$config" --version 2>/dev/null) || return 0
  case "$info" in
    'ClamAV '*/*/*) ;;
    *) return 0 ;;
  esac
  daily=${info#*/}
  number=${daily%%/*}
  case "$number" in
    ''|0*|*[!0-9]*) return 0 ;;
  esac
  [ "${#number}" -le 10 ] || return 0
  version=$number
  built=$(date -u -D '%a %b %e %H:%M:%S %Y' -d "${daily#*/}" +%s 2>/dev/null) || built=0
}

previous=0
if [ ! -L "$state" ] && [ -f "$state" ] && [ "$(wc -c <"$state")" -le 96 ]; then
  previous=$(awk -v now="$(date -u +%s)" '
    NR == 1 && NF == 5 && $1 ~ /^(UPDATED|CURRENT|STALE|CDN_BLOCKED|FAILED)$/ &&
    $2 ~ /^[0-9]+$/ && $3 ~ /^[0-9]+$/ && $4 ~ /^[0-9]+$/ && $5 ~ /^[0-9]+$/ &&
    $3 <= $2 && $2 <= now { result = $3 }
    END { printf "%.0f", NR == 1 ? result : 0 }
  ' "$state")
fi
database_version
before=$version
log=$(mktemp /tmp/freshclam.XXXXXXXX)
temporary=
trap 'rm -f "$log" "$temporary"' EXIT
trap 'exit 1' INT TERM
rc=0
freshclam --config-file="$config" --stdout --verbose >"$log" 2>&1 || rc=$?
database_version
now=$(date -u +%s)
retry_after=$now
outcome=FAILED
if grep -Eiq '(HTTP/[0-9.]+ |received (a )?)(403|429)([^0-9]|$)|cool[- ]?down until after|blocked by (the ClamAV )?CDN|rate limited by the CDN' "$log"; then
  outcome=CDN_BLOCKED
  # FreshClam иногда возвращает успех даже во время обязательной паузы.
  # Учитываем только ограниченную числовую дату, полученную из штатной строки.
  stamp=$(sed -n 's/.*cool-down until after: \([A-Za-z0-9 :]*\)$/\1/p' "$log" | head -n 1)
  until_time=$(date -u -D '%a %b %e %H:%M:%S %Y' -d "$stamp" +%s 2>/dev/null) || until_time=0
  if [ "$until_time" -gt "$now" ] && [ "$until_time" -le "$((now + 172800))" ]; then
    retry_after=$until_time
  fi
elif [ "$rc" -eq 0 ] && [ "$built" -gt 0 ] && [ "$version" -ge "$before" ]; then
  if [ "$((now - built))" -gt 604800 ] || [ "$((now - built))" -lt -86400 ]; then
    outcome=STALE
  elif [ "$version" -gt "$before" ]; then
    outcome=UPDATED
    previous=$now
  else
    outcome=CURRENT
  fi
fi
# Первое расписание CronJob (7 */6 * * *, UTC) после известной границы.
next=$(( ( (retry_after - 420) / 21600 + 1 ) * 21600 + 420 ))
temporary=$(mktemp "$db/.kodex-update.XXXXXXXX")
printf '%s %s %s %s %s\n' "$outcome" "$now" "$previous" "$next" "$version" >"$temporary"
# Только несекретные числа и закрытый статус. Локальный профиль запускает
# читателей с UID хоста, в штатном профиле у обоих читателей только RO-том.
chmod 0644 "$temporary"
mv -fT "$temporary" "$state"
echo "Database update status: $outcome"
case "$outcome" in
  UPDATED|CURRENT) exit 0 ;;
  *) [ "${KODEX_CLAMAV_BOOTSTRAP:-}" = true ] || exit 1 ;;
esac
