#!/usr/bin/env python3
"""Отдельный API без агентов и сети, только со специально созданными тестовыми данными."""
import json
import os
from pathlib import Path
import re
import secrets
import subprocess
import tempfile
import time

root = Path(__file__).resolve().parents[2]
label = "kodex.dev/orphan-api-fixture"


def run(args, timeout=30, cwd=None):
    return subprocess.run(args, capture_output=True, text=True, timeout=timeout, cwd=cwd)


def require(ok, message):
    if not ok:
        raise RuntimeError(message)


def identify(cidfile, owner, image):
    """Только полный ID из приватного каталога этого запуска и его собственная метка."""
    container = cidfile.read_text(encoding="ascii").strip()
    require(re.fullmatch("[0-9a-f]{64}", container), "invalid fixture container ID")
    result = run(["docker", "container", "inspect", container])
    require(result.returncode == 0, "fixture container inspection failed")
    record, = json.loads(result.stdout)
    require(record["Id"] == container and record["Image"] == image and
            record["Config"]["Labels"].get(label) == owner and
            record["HostConfig"]["NetworkMode"] == "none", "fixture ownership mismatch")
    return container, [v["Name"] for v in record["Mounts"] if v["Type"] == "volume"]


def exercise(binary, image):
    cidfile = binary.parent / "container.id"
    owner = secrets.token_hex(16)
    try:
        started = run(["docker", "run", "-d", "--pull=never", "--network=none",
                       "--cidfile", str(cidfile), "--label", f"{label}={owner}", "--env", "GOMAXPROCS=2",
                       "--tmpfs", "/run", "--mount", f"type=bind,src={binary},dst=/orphan.test,readonly",
                       "--entrypoint", "/bin/k3s", image, "server", "--disable-agent",
                       "--disable=traefik,servicelb,metrics-server,coredns,local-storage",
                       "--disable-helm-controller", "--disable-network-policy", "--flannel-backend=none",
                       "--node-ip=127.0.0.1", "--bind-address=127.0.0.1", "--advertise-address=127.0.0.1"])
        require(started.returncode == 0, "fixture container did not start")
        container, _ = identify(cidfile, owner, image)
        require(started.stdout.strip() == container, "fixture container ID mismatch")
        deadline = time.monotonic() + 60
        while run(["docker", "exec", container, "kubectl", "get", "--raw=/readyz"]).returncode:
            require(time.monotonic() < deadline, "API readiness deadline")
            time.sleep(1)
        result = run(["docker", "exec", "-e", "KODEX_ORPHAN_API_FIXTURE=1", "-e", "TZ=UTC", container,
                      "/orphan.test", "-test.run=^TestOrphanActualAPI$", "-test.v", "-test.timeout=100s"], timeout=110)
        print(result.stdout, end="")
        require(result.returncode == 0 and "--- PASS: TestOrphanActualAPI " in result.stdout,
                "actual orphan API regression failed")
    finally:
        # При отказе или потере ответа не ищем контейнер по имени и не затрагиваем чужие ресурсы.
        if cidfile.exists():
            container, volumes = identify(cidfile, owner, image)
            require(run(["docker", "rm", "-fv", container]).returncode == 0, "fixture removal failed")
            for volume in volumes:
                result = run(["docker", "volume", "inspect", volume])
                require(result.returncode != 0 and "no such volume" in result.stderr.lower(), "volume removal unconfirmed")


def main():
    image = os.environ.get("KODEX_ORPHAN_TEST_IMAGE", "")
    require(re.fullmatch("sha256:[0-9a-f]{64}", image), "KODEX_ORPHAN_TEST_IMAGE requires a local image ID")
    with tempfile.TemporaryDirectory() as tmp:
        binary = Path(tmp) / "orphan.test"
        result = run(["go", "test", "-c", "-o", str(binary), "./internal/maintenance/runtimeorphan"],
                     timeout=120, cwd=root / "services/internal/control-plane")
        require(result.returncode == 0, "fixture compilation failed")
        binary.chmod(0o555)
        exercise(binary, image)


if __name__ == "__main__":
    main()
