"""Модель служб пустого узла для штатного prepare-host.sh внутри bwrap."""

import hashlib
import io
import json
import os
from pathlib import Path
import shlex
import shutil
import socket
import subprocess
import sys
import tarfile
import tempfile
import zipfile

BASE = Path("/fixture")
STATE = Path("/tmp/host-state.json")
PROFILE = Path("infra/apparmor/kodex-provider-runtime")
LOCK = Path("tools/install/components.lock.json")
SSH = Path("/etc/ssh/sshd_config.d/60-kodex-breakglass.conf")
CONFIG = Path("/etc/rancher/k3s/config.yaml")
RESOLVER = CONFIG.with_name("resolv.conf")
UNIT = Path("/etc/systemd/system/k3s.service")
APPARMOR = Path("/etc/apparmor.d/kodex-provider-runtime")
PROFILES = Path("/sys/kernel/security/apparmor/profiles")
SYSCTL = Path("/etc/sysctl.d/99-kodex-hot-reload.conf")
TOOLS = "certutil dig docker apt-mark dpkg-query apparmor_parser ufw sysctl sshd usermod iptables"
DRIVER = b'''#!/usr/bin/python3 -BIS
import sys
from pathlib import Path
sys.path.insert(0,"/src/tools/install")
import test_portable_prepare_host_fixture as fixture
try:
    fixture.invoke(Path(sys.argv[0]).name,sys.argv[1:])
except Exception:
    Path("/fixture/unexpected").write_text(Path(sys.argv[0]).name)
    sys.exit(2)
'''


def prepare(root, archives):
    # Архивы содержат только контролируемые заглушки версий программы.
    # yq настоящий, из локального набора утилит. Проверка загрузчика и распаковка штатные.
    lock = json.loads((root / LOCK).read_bytes())
    for item in lock["artifacts"]:
        name = item["name"]
        output = archives / name
        if name == "yq":
            shutil.copyfile(shutil.which("yq"), output)
            output.chmod(0o755)
            item["version"] = subprocess.check_output([output, "--version"], env={}, timeout=10).decode().split()[-1]
        elif name == "nsc":
            with zipfile.ZipFile(output, "w") as archive:
                archive.writestr("nsc", DRIVER)
        elif name in ("go","node","helm","teleport-client"):
            paths = {"go": ["go/bin/go","go/bin/gofmt"],
                     "node": ["node/bin/" + tool for tool in ("node","npm","npx","corepack")],
                     "helm": ["linux-amd64/helm"],
                     "teleport-client": ["teleport/" + tool for tool in ("teleport","tctl","tsh")]}
            with tarfile.open(output, "w:xz" if name == "node" else "w:gz") as archive:
                for path in paths[name]:
                    member = tarfile.TarInfo(path)
                    member.mode = 0o755
                    member.size = len(DRIVER)
                    archive.addfile(member, io.BytesIO(DRIVER))
        else:
            assert name in ("k3s", "cosign")
            output.write_bytes(DRIVER)
        item["sha256"] = hashlib.sha256(output.read_bytes()).hexdigest()
        item["url"] = "https://fixture.invalid/" + name
    return lock


def compare(case):
    with tempfile.TemporaryDirectory() as work:
        archives = Path(work, "archives")
        archives.mkdir()
        lock = prepare(Path(__file__).resolve().parents[2], archives)
        results = []
        for side in ("host-cli","host-gui"):
            report = Path(work, side)
            report.mkdir()
            case.isolated(side, (archives, report, lock))
            results.append(json.loads((report / "result").read_bytes()))
        case.assertEqual(results[0], results[1])


def mount(options, root, archives, report):
    options.extend(("--tmpfs", "/usr/sbin", "--tmpfs", "/var", "--tmpfs", "/sys",
                    "--ro-bind", archives, "/archives", "--bind", report, "/report",
                    "--ro-bind", root / PROFILE, "/src/" + str(PROFILE),
                    "--symlink", BASE / "kubectl", "/usr/sbin/sshd"))
    for name in "cat wc jq tar gzip xz unzip find ln install chmod sha256sum sed seq cmp".split():
        options.extend(("--symlink", "/usr/bin/" + name, BASE / name))
    for name in TOOLS.split():
        options.extend(("--symlink", BASE / "kubectl", BASE / name))


def initialize():
    assert Path.cwd() == Path("/src") and socket.if_nameindex() == [(1,"lo")]
    assert os.geteuid()==0 and Path("/fixture/fixture").samefile("/home/s/.kube/config")
    assert all(os.stat(p).st_dev != os.stat("/").st_dev for p in ("/sys","/var","/usr/local"))
    os.environ["PATH"] = "/usr/local/bin:/fixture"
    Path("/etc/passwd").write_text("root:x:0:0::/root:/bin/sh\n")
    Path("/etc/group").write_text("root:x:0:\n")
    Path("/etc/os-release").write_text("ID=ubuntu\nVERSION_ID=24.04\nVERSION_CODENAME=noble\n")
    Path("/etc/resolv.conf").write_text("search invalid\nnameserver 127.0.0.53\nnameserver 192.0.2.53\nnameserver 192.0.2.53\n")
    for folder in (APPARMOR.parent, PROFILES.parent, SYSCTL.parent):
        folder.mkdir(parents=True, exist_ok=True)
    STATE.write_text(json.dumps(dict(actions=[], services=[], firewall=[], defaults=[], rules=[], held=[], packages={})))


def invoke(name, args):
    assert Path.cwd()==Path("/src") and Path("/fixture/fixture").samefile("/home/s/.kube/config")
    assert STATE.is_file() and os.geteuid()==0
    state = json.loads(STATE.read_bytes())
    lock = json.loads(LOCK.read_bytes())
    versions = {item["name"]:item["version"] for item in lock["artifacts"]}

    def change():
        state["actions"].append([name, *args])
        STATE.write_text(json.dumps(state))

    if name=="id":
        assert args==["operator"]
    elif name=="apt-get":
        if args!=["update","-qq"]:
            assert args[:5]==["install","-y","-qq","--allow-downgrades","--allow-change-held-packages"]
            state["packages"]=dict(x.split("=",1) for x in args[5:] if "=" in x)
            assert state["packages"]==lock["host"]["packages"]
        change()
    elif name=="apt-mark":
        if args==["showhold"]:
            print(*state["held"],sep="\n")
        else:
            assert args[0]=="hold" and set(args[1:])==set(state["packages"])
            state["held"]=args[1:]
            change()
    elif name=="dpkg-query":
        assert args[:2]==["-W","-f=${Version}"]
        print(state["packages"][args[2]])
    elif name=="curl":
        assert args[:-3]==["--proto","=https","--tlsv1.2","--fail","--silent","--show-error","--location",
                           "--retry","5","--retry-all-errors","--retry-delay","2","--connect-timeout","15"]
        asset=args[-3].removeprefix("https://fixture.invalid/")
        assert asset in versions and args[-3]=="https://fixture.invalid/"+asset and args[-2]=="--output"
        destination=Path(args[-1])
        assert destination.parent.parent==Path("/tmp") and destination.parent.name.startswith("tmp.")
        shutil.copyfile(Path("/archives") / asset, destination)
        args[-1]=destination.name
        change()
    elif name=="rm":
        # Удаляем исключительно временные файлы текущей пробы внутри bwrap.
        assert args[:2] in (["-rf","--"],["-f","--"])
        for value in args[2:]:
            path=Path(value)
            if value in ("/usr/local/node","/usr/local/go"):
                assert not path.exists()
            elif value=="/usr/local/bin/kubectl":
                assert path.is_symlink() and path.readlink()==BASE/"kubectl"
                path.unlink()
            elif value in ("/run/kodex-ipv6-ingress-bridge/80","/run/kodex-ipv6-ingress-bridge/443"):
                assert not path.exists()
            else:
                assert path.parent==Path("/tmp") and path.name.startswith("tmp.") and not path.is_symlink()
                if path.is_dir():
                    shutil.rmtree(path)
                else:
                    path.unlink()
    elif name=="apparmor_parser":
        if args[0]=="-Q":
            assert Path(args[1]).resolve()==PROFILE.resolve()
        else:
            assert args==["-r",str(APPARMOR)] and APPARMOR.read_bytes()==PROFILE.read_bytes()
            PROFILES.write_text("kodex-provider-runtime (unconfined)\n")
            change()
    elif name=="sysctl":
        if args==["--load",str(SYSCTL)]:
            state["sysctl"]=dict(line.split(" = ") for line in SYSCTL.read_text().splitlines() if not line.startswith("#"))
            change()
        else:
            assert args[0]=="-n"
            print({"net.ipv4.ip_forward":"1",**state["sysctl"]}[args[1]])
    elif name=="sshd":
        assert args in (["-t"],["-T","-C","user=operator,host=localhost,addr=127.0.0.1"])
        assert SSH.exists()
        if args[0]=="-T":
            print(SSH.read_text().lower())
    elif name=="usermod":
        assert args==["-aG","docker","operator"]
        change()
    elif name=="ip":
        if args==["-4","route","show","default"]:
            print("default via 192.0.2.1 dev test0")
        else:
            assert args[:-1]==["-d","link","show","dev"]
            print("<UP> "+{"cni0":"bridge","flannel.1":"vxlan id 1 dstport 8472"}[args[-1]])
    elif name=="iptables":
        assert args==["-w","5","-S","FORWARD"]
        print("-A FORWARD -j KUBE-ROUTER-FORWARD\n-A FORWARD --mark 0x20000/0x20000 -j ACCEPT\n-A FORWARD -j ufw-before-forward")
    elif name=="systemctl":
        if args[0]=="show":
            assert args[-1].startswith("kodex-ipv6-ingress-bridge-")
            print("LoadState=not-found\nActiveState=inactive\nFragmentPath=\nDropInPaths=")
        elif args[:2]==["is-active","--quiet"]:
            sys.exit(0 if args[2] in state["services"] else 3)
        elif args[:2]==["is-enabled","--quiet"]:
            assert args[2] in ("nftables","kodex-local-api-address.service")
            sys.exit(1)
        else:
            assert args in (["daemon-reload"],["reload","ssh"],["disable","--now","nftables"],
                            ["enable","--now","docker"],["enable","k3s"],["restart","k3s"])
            if args[0] in ("restart","reload") or args[-1]=="docker":
                state["services"].append(args[-1])
            change()
    elif name=="ufw":
        if args==["show","added"]:
            for rule in state["rules"]:
                print(shlex.join(["ufw",*rule]))
            return
        if args==["status","verbose"]:
            assert state["firewall"]==["reset","enable"]
            assert state["defaults"]==[["deny","incoming"],["allow","outgoing"],["deny","routed"]]
            print("Status: active\nDefault: deny (incoming), allow (outgoing), deny (routed)")
            return
        if args[0]=="--force":
            state["firewall"].append(args[1])
        elif args[0]=="default":
            state["defaults"].append(args[1:])
        else:
            assert args[0]=="allow" or args[:2]==["route","allow"]
            state["rules"].append(args)
        change()
    elif name=="docker":
        assert args==["buildx","version"]
        assert "docker" in state["services"]
    elif name=="k3s" and args[0]=="kubectl":
        assert os.environ["K3S_CONFIG_FILE"]=="/dev/null" and "k3s" in state["services"]
        if args[1:]==["get","--raw=/readyz"]:
            print("ok")
        else:
            assert args[1:]==["get","node","-o","json"]
            print(json.dumps({"items":[{"status":{"conditions":[{"type":"Ready","status":"True"}]}}]}))
    elif name in ("tctl","teleport","tsh"):
        version=versions["teleport-client"]
        if name=="tsh":
            assert args==["version","--format=json"]
            print(json.dumps(dict(version=version)))
        else:
            assert args==["version"]
            print("Teleport v"+version)
    else:
        version=versions[name]
        expected, report={
            "go":(["version"],"go version go"+version),
            "node":(["--version"],"v"+version),
            "helm":(["version","--short"],version+"+build"),
            "cosign":(["version","--json"],json.dumps(dict(gitVersion=version))),
            "nsc":(["--version"],"nsc "+version),
            "k3s":(["--version"],"k3s version "+version),
        }[name]
        assert args==expected
        print(report)


def result(case):
    state=json.loads(STATE.read_bytes())
    case.assertEqual(state["services"],["ssh","docker","k3s"])
    case.assertEqual(len(state["rules"]),18)
    case.assertIn(["usermod","-aG","docker","operator"],state["actions"])
    case.assertEqual([x for x in state["actions"] if x[:2]==["systemctl","restart"]],[["systemctl","restart","k3s"]])
    case.assertEqual(len([x for x in state["actions"] if x[0]=="curl"]),8)
    case.assertEqual(CONFIG.stat().st_mode & 0o777,0o600)
    case.assertIn('192.0.2.9',CONFIG.read_text())
    case.assertIn('ExecStart=/usr/local/bin/k3s server --config /etc/rancher/k3s/config.yaml', UNIT.read_text())
    case.assertIn('AllowUsers operator',SSH.read_text())
    case.assertEqual([line for line in RESOLVER.read_text().splitlines() if not line.startswith("#")],
                     ["nameserver 192.0.2.53","options timeout:2 attempts:2"])
    state["files"]={}
    paths=[UNIT,SSH,APPARMOR,CONFIG,RESOLVER,SYSCTL,*Path("/usr/local/bin").iterdir()]
    for path in paths:
        state["files"][str(path)]=[hashlib.sha256(path.read_bytes()).hexdigest(),path.stat().st_mode & 0o777,
                                     str(path.resolve())]
    state["access"]={str(path):path.stat().st_mode & 0o777 for path in
                     map(Path, ("/usr/local/node", "/usr/local/go", "/usr/local/go/bin", "/usr/local/node/bin"))}
    return state
