"""Изолированные команды K3s и k3d для проверок конфигурации реестра."""

from pathlib import Path
import subprocess


def node_credentials(root):
    # У клиента и доверенной CA сервера разные издатели, как в установщике.
    for stem in ("ca", "client"):
        subprocess.run(["openssl", "req", "-x509", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:P-256",
                        "-nodes", "-days", "1", "-subj", "/CN=fixture-" + stem,
                        "-keyout", str(root / (stem + ".key")), "-out", str(root / (stem + ".crt"))],
                       stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, check=True, timeout=5)
    return {name: (root / name).read_text() for name in ("ca.crt", "client.crt", "client.key")}


# Полные node scripts исполняются только против этих fake commands. Host/cluster
# команды не доступны: argv/env проверяется перед каждой синтетической операцией.
NODE_WRAPPER = r'''#!/usr/bin/python3 -S
import json, os, pathlib, stat, sys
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
    elif args[:2] == ["config", "view"]:
        cluster = {"server": os.environ.get("TARGET_SERVER", "https://127.0.0.1:6443"),
                   "certificate-authority-data": os.environ.get("TARGET_CA", "Y2E=")}
        if os.environ.get("INSECURE"):
            cluster["insecure-skip-tls-verify"] = True
        print(json.dumps([{"name":"fixture", "cluster":cluster}]))
    elif args[:3] == ["get", "namespace", "kube-system"]:
        uid = os.environ.get("TARGET_UID", "11111111-1111-1111-1111-111111111111")
        if os.environ.get("STALE_UID") and (root / "ready").exists():
            uid = "22222222-2222-2222-2222-222222222222"
        print(uid)
    elif args[:2] == ["get", "--raw=/readyz"]:
        (root / "ready").touch()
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
if [[ "$name" == /usr/local/bin/kubectl ]]; then
  [[ "$1" == --kubeconfig=/etc/rancher/k3s/k3s.yaml ]]
  shift
  case "$*" in
    "config view --minify --raw -o jsonpath={.clusters}")
      echo '[{"name":"fixture","cluster":{"server":"https://127.0.0.1:6443","certificate-authority-data":"Y2E="}}]' ;;
    "get namespace kube-system -o jsonpath={.metadata.uid} --request-timeout=8s")
      echo "${LOCAL_UID:-11111111-1111-1111-1111-111111111111}" ;;
    "get --raw=/readyz --request-timeout=3s")
      [[ -z "${LOCAL_NOT_READY:-}" ]] || exit 1
      echo ok ;;
    *) exit 88 ;;
  esac
  exit 0
fi
args=()
for arg in "$@"; do
  case "$arg" in
    /etc/rancher/k3s|/etc/rancher/k3s/*|/run/kodex-k3s-registry.activation*|/etc/default/k3s|/etc/systemd/system/k3s.service|/proc/4331/environ) args+=("$root/host$arg") ;;
    /*|*..*) exit 85 ;;
    *) args+=("$arg") ;;
  esac
done
case "$name $*" in
  'systemctl show --property=Environment --value')
    echo "${MANAGER_ENV:-}"
    exit 0 ;;
  'systemctl show k3s --all '*)
    [[ -z "${STATE_ERROR:-}" ]] || exit 1
    printf 'MainPID=4331\nFragmentPath=/etc/systemd/system/k3s.service\nDropInPaths=%s\n' "${UNIT_DROP_IN:-}"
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
  grep)
    [[ -z "${DENY_PROCESS_ENV:-}" ]] || exit 1
    grep "${args[@]}" ;;
  flock|cat|test|cmp|sha256sum) "$name" "${args[@]}" ;;
  stat) stat "${args[@]}" | sed -E 's/^([0-9a-f]+):[0-9]+(:|$)/\1:0\2/' ;;
  yq) cat "${args[1]}" ;;
  mktemp)
    [[ "$MODE" == apply ]]
    file=$(mktemp "${args[@]}")
    echo "${file#"$root/host"}" ;;
  mv|tee|install|rm|mkdir)
    [[ "$MODE" == apply ]]
    if [[ "$name" == mv && "${FAIL_MOVE:-}" == "${args[-1]##*/}" ]]; then exit 1; fi
    echo "$name" >>"$root/effects"
    "$name" "${args[@]}"
    if [[ "$name" == mv && "${args[-1]}" == "$root/host/run/kodex-k3s-registry.activation" &&
          -n "${STALE_AT_INTENT:-}" ]]; then
      printf '%032d' 2 >"$root/instance"
    fi ;;
  *) exit 82 ;;
esac
'''


def registry_fixture(root):
    for name in ("jq", "yq", "kubectl", "sudo", "systemctl", "sleep"):
        path = root / name
        path.write_text({"sudo": NODE_SUDO, "sleep": "#!/bin/sh\nexit 0\n"}.get(name, NODE_WRAPPER))
        path.chmod(0o700)
    (root / "host/etc/rancher/k3s").mkdir(parents=True, mode=0o700)
    (root / "host/etc/rancher/k3s/k3s.yaml").touch(mode=0o600)
    config = root / "host/etc/rancher/k3s/config.yaml"
    config.touch(mode=0o600)
    config.write_text('{"write-kubeconfig-mode":"0600"}')
    unit = root / "host/etc/systemd/system/k3s.service"
    unit.parent.mkdir(parents=True)
    installer = (Path(__file__).resolve().parents[2] / "tools/install/prepare-host.sh").read_text()
    unit.write_text(installer.split("install -m 0644 /dev/stdin /etc/systemd/system/k3s.service <<'EOF'\n")[1].split("\nEOF\n")[0] + "\n")
    (root / "host/etc/default").mkdir()
    process = root / "host/proc/4331/environ"
    process.parent.mkdir(parents=True)
    process.write_bytes(b"LANG=C\x00")
    (root / "host/run").mkdir(mode=0o700)
    (root / "instance").write_text("1"*32)
    return root / "host/etc/rancher/k3s/registries.yaml"
