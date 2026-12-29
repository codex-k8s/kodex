#!/usr/bin/env bash
# Собственных портов хоста, установленных служб и сетей стенда у проверки нет.
set -euo pipefail
umask 077
export PATH=/usr/bin:/bin
((EUID != 0)) || { echo 'Run the bridge test as an unprivileged user' >&2; exit 1; }
scripts=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)
for path in /usr/bin/{bwrap,systemd-socket-activate,curl,python3,openssl,jq} \
            /usr/lib/systemd/systemd-socket-proxyd; do
  [[ -x "$path" ]] || { echo "Bridge test requires $path" >&2; exit 1; }
done

# Создаём отдельные PID и сеть с единственным lo. Программы из /usr доступны
# только для чтения. Домашний каталог и сокеты управления хоста не монтируются.
# Временный сертификат существует только в tmpfs этой проверки.
ulimit -v 98304
env -i PATH="$PATH" timeout -k 2s 45s bwrap --die-with-parent --new-session --unshare-all \
  --ro-bind /usr /usr --symlink usr/bin /bin --symlink usr/lib /lib --symlink usr/lib64 /lib64 \
  --proc /proc --dev /dev --tmpfs /tmp --tmpfs /run --chdir /tmp \
  --ro-bind "$scripts/../../tools/install/configure-ipv6-ingress-bridge.sh" /bridge.sh \
  --ro-bind "$scripts/ipv6_ingress_continuity.py" /fixture/check.py \
  --ro-bind "$scripts/ipv6_ingress_fixture.py" /fixture/adapter.py \
  --symlink adapter.py /fixture/systemctl --symlink adapter.py /fixture/ip --symlink adapter.py /fixture/curl \
  --setenv PATH /fixture:/usr/lib/systemd:/usr/bin:/bin --setenv HOME /tmp \
  --setenv MALLOC_ARENA_MAX 1 --setenv OPENSSL_CONF /dev/null \
  --setenv KODEX_INSTALL_TEST_ROOT /tmp/units \
  /usr/bin/python3 -ISB /fixture/check.py
