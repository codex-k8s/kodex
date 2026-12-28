"""Изолированные команды K3s и k3d для проверок конфигурации реестра."""

# Полные node scripts исполняются только против этих fake commands. Host/cluster
# команды не доступны: argv/env проверяется перед каждой синтетической операцией.
NODE_WRAPPER = r'''#!/usr/bin/python3 -S
import json, os, pathlib, shutil, stat, subprocess, sys
root = pathlib.Path(os.environ["FIXTURE_ROOT"])
values = json.loads((root / "values.json").read_text())
secrets = [*values.values(), *[value.rstrip("\n") for value in values.values()]]
for secret in secrets:
    assert secret not in "\0".join(sys.argv), "credential in argv"
    assert secret not in "\0".join(os.environ.values()), "credential in environment"
name, args = pathlib.Path(sys.argv[0]).name, sys.argv[1:]
with (root / "calls.jsonl").open("a") as out:
    out.write(json.dumps([name, *args])+"\n")
configuration = root / "configuration.json"
if name == "jq":
    for option in ("--rawfile", "--slurpfile"):
        for index, argument in enumerate(args):
            if argument == option:
                path = pathlib.Path(args[index+2])
                assert path.is_file() and not path.is_symlink()
                assert stat.S_IMODE(path.stat().st_mode) == 0o600
                assert stat.S_IMODE(path.parent.stat().st_mode) == 0o700
    os.execv(os.environ["REAL_JQ"], ["jq", *args])
if name == "yq":
    path = next((pathlib.Path(arg) for arg in args if arg.startswith("/")), None)
    text = path.read_text() if path else sys.stdin.read()
    if path is None:
        temporary = pathlib.Path(os.environ["TMPDIR"])
        for directory in temporary.iterdir():
            assert stat.S_IMODE(directory.stat().st_mode) == 0o700
            for child in directory.iterdir():
                assert stat.S_IMODE(child.stat().st_mode) == 0o600
    print(text, end="")
    sys.exit(0)
if name == "kubectl":
    if args == ["config", "current-context"]:
        print(os.environ["EXPECTED_CONTEXT"])
    elif args[:2] == ["get", "--raw=/readyz"]:
        if os.environ.get("STALE_READY"):
            (root / "instance").write_text("f"*32)
        print("ok")
    else:
        assert args[0] in ("get", "wait")
    sys.exit(0)
if name == "k3d":
    assert args == ["node", "list", "-o", "json"]
    print(json.dumps([{"name":"k3d-fixture-server-0","role":"server"},
                      {"name":"k3d-fixture-agent-0","role":"agent"}]))
    sys.exit(0)
if name == "sleep":
    sys.exit(0)
def digest(path):
    import hashlib
    print(hashlib.sha256(path.read_bytes()).hexdigest()+"  "+str(path))
assert name == "docker"
if args[0] == "inspect":
    print("running" if "{{.State.Status}}" in args else "10.1.2.3")
elif args[0] in ("cp", "restart"):
    assert os.environ["MODE"] == "apply", "readback attempted node mutation"
    if args[0] == "cp" and args[-1].endswith("registries.yaml"):
        source = pathlib.Path(args[1])
        assert stat.S_IMODE(source.stat().st_mode) == 0o600
        configuration.write_text(source.read_text())
else:
    assert args[0] == "exec"
    command = args[2:]
    if command == ["true"]:
        pass
    elif command[:2] == ["test", "-f"]:
        sys.exit(0 if configuration.exists() else 1)
    elif command[0] == "cat":
        assert command[1].endswith("registries.yaml")
        print(configuration.read_text(), end="")
    elif command[0] == "sha256sum":
        digest(root / "material/node-pull" / pathlib.Path(command[1]).name)
    elif command[0] in ("sh", "install", "chmod"):
        assert os.environ["MODE"] == "apply", "readback attempted node mutation"
        if command[0] == "sh":
            (root / "alias").write_text("present")
    elif command[0] == "grep":
        sys.exit(0 if (root / "alias").exists() else 1)
    else:
        raise AssertionError("unsupported synthetic docker operation")
'''
# Вся запись идёт в каталог фикстуры. Пропускаем только известные
# команды и отдельно запрещаем любые изменения в режиме сверки.
NODE_SUDO = r'''#!/bin/bash
set -euo pipefail
root=$FIXTURE_ROOT
[[ "$1" == -n && "$*" != *SENTINEL* ]]
shift
for var in $(compgen -e); do [[ "${!var}" != *SENTINEL* ]]; done
name=$1
shift
args=()
for arg in "$@"; do
  case "$arg" in
    /etc/rancher/k3s|/etc/rancher/k3s/*|/run/kodex-k3s-registry.activation*) args+=("$root/host$arg") ;;
    /*|*..*) exit 85 ;;
    *) args+=("$arg") ;;
  esac
done
case "$name $*" in
  'systemctl show k3s '*)
    [[ -z "${STATE_ERROR:-}" ]] || exit 1
    printf 'LoadState=loaded\nActiveState=active\nSubState=running\nNeedDaemonReload=no\nInvocationID=%s\n' "$(<"$root/instance")"
    exit 0 ;;
  'systemctl restart k3s')
    [[ "$MODE" == apply ]]
    echo restart >>"$root/effects"
    [[ -z "${NO_RESTART:-}" ]] || exit 1
    [[ -z "${FALSE_SUCCESS:-}" ]] || exit 0
    tr -d '-' </proc/sys/kernel/random/uuid >"$root/instance"
    [[ -z "${LOST_RESPONSE:-}" ]] || exit 1
    exit 0 ;;
esac
case "$name" in
  flock|cat|test|cmp) "$name" "${args[@]}" ;;
  stat) stat "${args[@]}" | sed -E 's/^([0-9a-f]+):[0-9]+:/\1:0:/' ;;
  yq) cat "${args[1]}" ;;
  mktemp)
    [[ "$MODE" == apply ]]
    file=$(mktemp "${args[@]}")
    echo "${file#"$root/host"}" ;;
  mv|tee|install|rm)
    [[ "$MODE" == apply ]]
    if [[ "$name" == mv && "${FAIL_MOVE:-}" == "${args[-1]##*/}" ]]; then exit 1; fi
    echo "$name" >>"$root/effects"
    "$name" "${args[@]}" ;;
  *) exit 82 ;;
esac
'''


def registry_fixture(root):
    for name in ("jq", "yq", "kubectl", "sudo", "systemctl", "sleep"):
        path = root / name
        path.write_text(NODE_SUDO if name == "sudo" else NODE_WRAPPER)
        path.chmod(0o700)
    (root / "host/etc/rancher/k3s").mkdir(parents=True, mode=0o700)
    (root / "host/run").mkdir(mode=0o700)
    (root / "instance").write_text("1"*32)
    return root / "host/etc/rancher/k3s/registries.yaml"
