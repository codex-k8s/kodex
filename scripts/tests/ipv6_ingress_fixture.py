#!/usr/bin/python3 -IS
"""Три команды изолированной проверки. Системная шина недоступна."""

import json
import os
from pathlib import Path
import socket
import subprocess
import sys


def main():
    if Path(__file__).parent != Path("/fixture") or socket.if_nameindex() != [(1, "lo")]:
        raise SystemExit("The bridge fixture requires an isolated network")
    name = Path(sys.argv[0]).name
    args = sys.argv[1:]
    address = os.environ["KODEX_TEST_HOST_IPV6"]
    if name == "ip" and args == ["-j", "-6", "address", "show"]:
        record = {"family": "inet6", "local": address, "scope": "global"}
        print(json.dumps([{"addr_info": [record]}]))
        return 0
    if name == "curl":
        # Публичный адрес существует только в модели команды ip. Реальный
        # запрос и ограничения по времени проверяем на порту 10080 в lo.
        host = "kodex-ipv6-ingress-probe.invalid"
        flags = ["--noproxy", "*", "--ipv6", "--silent", "--show-error", "--output", "/dev/null",
                 "--write-out", "%{http_code}", "--connect-timeout", "1", "--max-time", "2", "--resolve"]
        if args == [*flags, f"{host}:80:[{address}]", f"http://{host}/"]:
            return subprocess.run(["/usr/bin/curl", *flags, f"{host}:10080:[::1]",
                                   f"http://{host}:10080/"], check=False).returncode
    if name == "systemctl":
        # Модель запускает только две заранее заданные пары прокси.
        with socket.socket(socket.AF_UNIX) as control:
            control.settimeout(4)
            control.connect("/tmp/manager")
            control.sendall(json.dumps(args).encode() + b"\n")
            status, response = json.loads(control.makefile("rb").readline(4096))
            print(response, end="")
            return status
    raise SystemExit("Unsupported bridge fixture request")


if __name__ == "__main__":
    sys.exit(main())
