"""Имитаторы системных утилит в изоляции теста, без доступа к настоящему узлу."""

import json
import os
from pathlib import Path
import sys

BASE = Path("/fixture")
CONFIG = Path("/home/s/.kube/config")
DIRECTORIES = ("/etc/cni/net.d", "/etc/rancher/k3s", "/run/flannel", "/run/k3s", "/srv/kodex-dev",
               "/var/lib/teleport", "/var/lib/cni", "/var/lib/kodex-dev", "/var/lib/kubelet",
               "/var/lib/rancher/k3s", "/var/log/pods", "/var/log/containers")
FILES = ("/etc/systemd/system/teleport.service", "/etc/systemd/system/multi-user.target.wants/teleport.service",
         "/etc/systemd/system/kodex-local-api-address.service", "/usr/local/libexec/kodex-local-api-address",
         "/etc/teleport.yaml", "/etc/systemd/system/k3s.service", "/etc/systemd/system/multi-user.target.wants/k3s.service")
EFFECTS = BASE / "effects"
CPU = BASE / "cpu"


def cpu(args):
    sys.path.insert(0, "/src/tools/dev")
    import test_local_postgresql_cpu as fixture

    model = fixture.M
    assert args[:2] == ["--kubeconfig=" + str(CONFIG), "--context=k3d-kodex"]
    assert args[2].startswith("--cache-dir=") and args[3:6] == ["--request-timeout=15s", "-n", model.NAMESPACE]
    args = args[6:]
    objects = json.loads(CPU.read_text())
    mode = (BASE / "mode").read_text()
    if args[:4] == ["config", "view", "--minify", "-o"]:
        print("k3d-kodex|k3d-kodex|https://127.0.0.2:6443", end="")
    elif args[0] == "get":
        if mode == "deny":
            (BASE / "denied").touch()
            print("private-diagnostic", file=sys.stderr)
            sys.exit(1)
        index = [("statefulset", model.NAME), ("pod", model.POD), ("pvc", model.PVC)].index(tuple(args[1:3]))
        assert args[3:] == ["-o", "json"]
        print(json.dumps(objects[index]))
    elif args == ["patch", "statefulset", model.NAME, "--type=json", "--patch-file=/dev/stdin", "-o", "name"]:
        client = fixture.Client(objects)
        client.command(args, sys.stdin.buffer.read())
        CPU.write_text(json.dumps(client.value))
        EFFECTS.touch(exist_ok=False)
        if mode == "lost":
            sys.exit(1)
    else:
        assert args == ["rollout", "status", "statefulset/" + model.NAME, "--timeout=180s"] and EFFECTS.exists()


def remove(args):
    # Ни одной рекурсивной операции. Только созданные тестом файлы и пустые каталоги.
    if args[:3] == ["-rf", "--one-file-system", "--"]:
        assert len(args) == 4 and args[3] in DIRECTORIES
        path = Path(args[3])
        (path / "fixture").unlink()
        path.rmdir()
    elif args[:2] == ["-rf", "--"]:
        path = Path(args[2])
        assert path.parent == Path("/tmp") and path.name.startswith("tmp.")
        path.rmdir()
        return
    else:
        assert args[:2] == ["-f", "--"]
        for item in args[2:]:
            if item not in ("/run/kodex-ipv6-ingress-bridge/80", "/run/kodex-ipv6-ingress-bridge/443"):
                assert item in FILES
                Path(item).unlink()
    with EFFECTS.open("a") as out:
        print(json.dumps(args), file=out)


def main():
    name = Path(sys.argv[0]).name
    args = sys.argv[1:]
    if name == "kubectl" and (BASE / "resources").exists():
        if args == ["config", "current-context"]:
            print("k3d-kodex")
        elif args == ["get", "--raw=/readyz"]:
            if (BASE / "mode").read_text() == "deny":
                sys.exit(1)
            print("ok")
        else:
            import test_portable_release_fixture
            test_portable_release_fixture.main()
    elif name == "kubectl":
        cpu(args)
    elif name == "rm" and args[:2] == ["-f", "--"] and Path(args[2]).name.startswith(".runtime-egress-signing."):
        assert Path(args[2]).parent in (BASE / "journal", BASE / "direct")
        Path(args[2]).unlink()
    elif name == "rm":
        remove(args)
    elif name == "systemctl" and args[0] == "show":
        if (BASE / "mode").read_text() == "deny":
            sys.exit(1)
        assert args[-1].startswith("kodex-ipv6-ingress-bridge-")
        print("LoadState=not-found\nActiveState=inactive\nFragmentPath=\nDropInPaths=")
    elif name == "apt-get":
        assert args == ["update", "-qq"]
        EFFECTS.touch(exist_ok=False)
        sys.exit(1)
    elif name == "getent":
        assert args == ["passwd", "kodex-teleport"]
        sys.exit(2)
    elif name == "systemctl" and args == ["is-active", "--quiet", "k3s"]:
        (BASE / "not-running").touch()
        sys.exit(1)
    elif name == "systemctl":
        assert args[:2] == ["disable", "--now"] or args in (["reset-failed", "k3s"], ["daemon-reload"])
    elif name == "id" and args == ["-u"]:
        print(os.getuid())
    elif name == "id":
        assert args == ["operator"]
    elif name == "ip":
        assert args[:2] == ["link", "delete"]
    else:
        assert name == "findmnt" and args == ["-rn", "-o", "TARGET"]
