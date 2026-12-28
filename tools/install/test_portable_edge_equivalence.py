"""Два кластера, предметные макеты их API и systemd в отдельных пространствах имён."""

import json
import os
from pathlib import Path
import time
import unittest

import portable_public_edge as panel
from test_portable_observations_equivalence import BASE, CONFIG, CONTEXT, ObservationSandbox
from test_portable_release_fixture import uid


SOURCE, EDGE, INPUT = BASE / "source", BASE / "entry", BASE / "params.json"
CLIENT = r'''#!/usr/bin/python3 -BIS
import json, os, sys
from pathlib import Path
base = Path("/fixture")
mode = (base / "mode").read_text()
a = sys.argv[1:]


def respond(data):
    print(json.dumps(data), end="")
    sys.exit(0)


units = Path("/etc/systemd/system")
objects = base / "objects"


def request():
    program = Path(sys.argv[0]).name
    if program in ("sudo", "systemctl"):
        if program == "sudo":
            assert a.pop(0) == "-n"
            tool = a.pop(0)
            if tool == "/bin/sh":
                path = Path(a[-1])
                assert path.parent == units and path.name.startswith("kodex-public-edge-")
                with path.open("xb") as file:
                    file.write(sys.stdin.buffer.read())
                path.chmod(0o644)
                sys.exit(0)
            assert tool == "systemctl"
        if a[0] == "show":
            assert not (units / a[1]).exists()
            (base / "preflight").touch()
            print("not-found")
        elif a[0] == "enable":
            assert a[1] == "--now" and (units / a[2]).exists()
            (base / a[2]).touch(exist_ok=False)
        elif a[0] in ("is-active", "is-enabled"):
            assert (base / a[1]).exists()
            print(a[0][3:])
        else:
            assert a == ["daemon-reload"]
        sys.exit(0)
    if program == "docker":
        assert a[0] == "inspect" and a[1] in ("k3d-edge-agent-0", "k3d-edge-agent-1")
        index = int(a[1][-1])
        address = "172.20.0." + str(index + 2)
        respond([dict(Id=str(index + 1) * 64, State=dict(Running=True),
                      NetworkSettings=dict(Networks=dict(fixture=dict(IPAddress=address))))])
    config = Path(a[1] if a[0] == "--kubeconfig" else os.environ["KUBECONFIG"])
    context = a[a.index("--context") + 1]
    source = context == "k3d-kodex"
    original = base / ("source" if source else "entry")
    assert context in ("public", "k3d-kodex") and config.stat().st_mode & 0o777 == 0o600
    if "view" in a:
        assert config == original and a[-7:] == ["config","view","--minify","--flatten","--raw","-o","json"]
        (base / "view-called").touch()
        document = json.loads(config.read_text())
        if mode == "view" and source and (base / "nodes").exists():
            document["clusters"][0]["cluster"]["server"] = "https://127.0.0.1:7777"
        respond(document)
    if mode == "untrusted":
        (base / "unexpected").touch()
        sys.exit(1)
    if mode != "direct":
        assert config.name == "kubeconfig.json" and config.parent.name.startswith("kodex-connection-")
    assert config.read_bytes() == original.read_bytes()
    if "create" in a:
        assert not source and a[a.index("create")+1:] == ["-f", "/dev/stdin", "-o", "json"]
        item = json.load(sys.stdin)
        name = item["metadata"]["name"]
        assert name.startswith("kodex-") and "/" not in name
        item["metadata"].update(uid="uid-" + name, resourceVersion="1")
        with (objects / name).open("x") as file:
            json.dump(item, file)
        respond(item)
    i = a.index("get")
    kind = a[i + 1]
    if kind == "namespace":
        cluster = "1" if source else "2"
        if mode == "drift" and source and (base / "nodes").exists():
            cluster = "3"
        respond({"kind":"Namespace","metadata":{"name":"kube-system","uid":"10000000-0000-4000-8000-00000000000" + cluster}})
    if kind == "configmap":
        assert source and a[i+2] == "kodex-oidc-ca"
        (base / "ca-checked").touch()
        respond({"kind":"ConfigMap","metadata":{"name":"kodex-oidc-ca","namespace":"kodex-system","uid":"source-ca"},
                 "data":{"ca.pem":(base / "cert.pem").read_text()}})
    assert not source
    if "--ignore-not-found" in a:
        target = objects / a[i+2]
        if target.is_file():
            respond(json.loads(target.read_bytes()))
        sys.exit(0)
    if kind.startswith("deployments,"):
        if mode == "before-effect" and (base / "preflight").exists():
            (base / "source").write_bytes(b"{}")
        saved = [json.loads(p.read_bytes()) for p in objects.iterdir()]
        respond({"items":[*(item for item in saved if item["kind"] != "Secret"), {"kind":"Deployment","metadata":{"name":"traefik","namespace":"kube-system","uid":"traefik"},
                "spec":{"template":{"spec":{"containers":[{"args":["--certificatesresolvers.public.acme.email=a@fixture.test"]}]}}}}]})
    assert kind == "nodes"
    if mode == "deny":
        print("private-diagnostic", file=sys.stderr)
        sys.exit(1)
    if mode == "swap":
        (base / "source").write_bytes(b"{}")
    (base / "nodes").touch()
    respond({"items":[{"metadata":{"name":f"k3d-edge-agent-{i}"}} for i in range(2)]})


try:
    request()
except Exception:
    (base / "unexpected").touch()
    sys.exit(2)
'''


@unittest.skipUnless(os.environ.get("DISPLAY"), "Xvfb required")
@unittest.skipUnless(os.environ.get("DISPLAY"), "Xvfb required")
class EdgeEquivalence(ObservationSandbox, unittest.TestCase):
    actions = panel.ACTIONS | {"review": "Создать план"}

    def test_plan_and_apply(self):
        # UID 0 существует только в новом user namespace. Внешние systemd,
        # sudo и /etc/systemd недоступны. Все изменения ограничены tmpfs.
        release = "infra/public-ingress/edge-release.mjs"
        mounts = ["--uid", "0", "--gid", "0", "--symlink", BASE / "units", "/etc/systemd/system",
                  "--ro-bind", panel.wizard.ROOT / release, Path("/src") / release,
                  "--symlink", "/usr/bin/cat", BASE / "cat"]
        for name in ("docker", "systemctl", "sudo"):
            mounts.extend(["--symlink", BASE / "kubectl", BASE / name])
        self.sandbox(__file__, "plan", CLIENT, mounts)

    def prepare(self):
        self.assertEqual(os.getuid(), 0)
        self.init_release()
        (BASE / "objects").mkdir()
        (BASE / "units").mkdir()
        Path("/etc/ssl").mkdir()
        Path("/etc/ssl/openssl.cnf").write_text("[req]\ndistinguished_name=dn\n[dn]\n")
        self.cli(["/usr/bin/openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "2",
                  "-subj", "/CN=kodex-edge-fixture", "-addext", "basicConstraints=critical,CA:TRUE",
                  "-keyout", BASE / "key", "-out", BASE / "cert.pem"])
        source = json.loads(CONFIG.read_bytes())
        panel.wizard.write_json(INPUT, dict(platformHost="platform.example.test", oidcHost="sso.example.test",
            namespace="kube-system", bridgeIP="172.20.0.1", allowedPeers=["172.20.0.2", "172.20.0.3"],
            backendIP="127.0.0.2", relayPorts=[18443, 18444], upstreamServerName="upstream.example.test",
            certResolver="public"))
        SOURCE.write_text(json.dumps(source))
        SOURCE.chmod(0o600)
        source["current-context"] = source["contexts"][0]["name"] = "public"
        EDGE.write_text(json.dumps(source))
        EDGE.chmod(0o600)
        os.environ["KUBECONFIG"] = str(EDGE)
        self.folder = BASE / "desktop"
        self.folder.mkdir(mode=0o700)

    def plan(self, mode):
        self.mode(mode)
        for marker in ("nodes", "ca-checked"):
            (BASE / marker).unlink(missing_ok=True)
        button = self.button("review")
        self.assertTrue(button.winfo_viewable() and button.instate(("!disabled",)))
        button.invoke()
        self.assertTrue(button.instate(("disabled",)))
        deadline = time.monotonic() + 30
        while button.instate(("disabled",)):
            self.assertLess(time.monotonic(), deadline)
            self.window.update()
            time.sleep(0.01)
        self.assertFalse((BASE / "unexpected").exists())
        status = self.status.cget("text")
        self.safe(status)
        return status

    def invalid_connections(self, args, expected):
        # Совпадение хешей обоих файлов не разрешает внешние источники
        # учётных данных, подмену пользователя или переадресацию через прокси.
        original = SOURCE.read_bytes()
        directory = BASE / "snapshot"
        directory.mkdir(mode=0o700)
        snapshot = directory / "connection"
        marker = BASE / "view-called"
        for section, key, value in (
            ("user", "tokenFile", "/unused"),
            ("user", "as", "other"),
            ("user", "exec", {"command": "unused"}),
            ("cluster", "proxy-url", "https://proxy.invalid"),
            ("cluster", "certificate-authority", "/unused"),
            ("context", "user", "unknown"),
        ):
            material = json.loads(original)
            material[section + "s"][0][section][key] = value
            raw = json.dumps(material).encode()
            SOURCE.write_bytes(raw)
            snapshot.write_bytes(raw)
            snapshot.chmod(0o600)
            digest = panel.wizard.checksum(raw)
            pin = panel.fingerprint([str(SOURCE), CONTEXT, digest, digest])
            self.mode("direct")
            marker.unlink(missing_ok=True)
            failed = self.cli([*args, "--source-kubeconfig-snapshot", snapshot, "--source-connection-sha256", pin,
                               "--cluster-pair-sha256", panel.fingerprint([uid(2), uid(1)])], ok=False)
            self.assertEqual(json.loads(failed)["code"], "EDGE_SOURCE_CONNECTION_CHANGED")
            self.assertFalse(marker.exists() or expected.exists())
            self.assertIn("Проверьте права", self.plan("untrusted"))
            self.assertTrue(marker.exists())
        SOURCE.write_bytes(original)

    def exercise(self):
        self.fill("Этап", panel.STEPS["plan"])
        self.window.update()
        for label, value in (("Планы и журналы (0700)", self.folder), ("Контекст входа", "public"),
                             ("UID kube-system входа", uid(2)), ("Kubeconfig входа (без узла)", EDGE),
                             ("UID kube-system Kodex", uid(1)), ("Параметры входа (JSON, 0600)", INPUT)):
            self.fill(label, value)
        expected = BASE / "direct"
        actual = self.folder / "edge"
        args = ["node", "infra/public-ingress/edge-plan.mjs", "--context", "public", "--kodex-context", CONTEXT,
                "--kodex-kubeconfig", SOURCE, "--config", INPUT, "--output", expected]
        self.mode("direct")
        for extra in (["--cluster-pair-sha256", "0" * 64], ["--source-kubeconfig-snapshot", SOURCE],
                      ["--source-connection-sha256", "0" * 64]):
            self.assertEqual(json.loads(self.cli([*args, *extra], ok=False))["code"], "EDGE_SOURCE_CONNECTION_CHANGED")
            self.assertFalse(expected.exists())
        self.invalid_connections(args, expected)
        self.mode("direct")
        report = json.loads(self.cli(args))
        self.assertEqual((report["status"], report["phase"], report["resources"], report["units"]),
                         ("PASS", "PLAN_ONLY", 6, 4))
        original = SOURCE.read_bytes()
        for mode in ("deny", "swap", "view", "drift"):
            self.assertIn("Проверьте права", self.plan(mode))
            self.assertEqual((BASE / "nodes").exists(), mode != "deny")
            self.assertFalse(actual.exists() or (BASE / "ca-checked").exists())
            SOURCE.write_bytes(original)
        self.assertIn(report["planSHA256"], self.plan("ok"))
        self.assertTrue((BASE / "ca-checked").exists())
        self.assertEqual(sorted(path.name for path in actual.iterdir()), sorted(path.name for path in expected.iterdir()))
        for path in expected.iterdir():
            data = (actual / path.name).read_bytes()
            self.assertTrue(path.read_bytes() == data)
            self.assertEqual((actual / path.name).stat().st_mode & 0o777, 0o600)
            self.safe(data.decode())
            self.assertNotIn(b"kodex-connection-", data)
        self.fill("Этап", panel.STEPS["apply"])
        self.actions = panel.ACTIONS
        self.window.update()
        self.assertIn(report["planSHA256"], self.operation("review"))
        self.operation("apply", "cancel")
        journal = self.folder / "apply.jsonl"
        self.assertFalse(journal.exists())
        units = BASE / "units"
        objects = BASE / "objects"
        self.assertFalse(any(units.iterdir()) or any(objects.iterdir()))

        command = ["node", "infra/public-ingress/edge-release.mjs"]
        args = ["--context", "public", "--plan", expected / "plan.json"]
        # Дрейф после проверки всех имён, прямо перед первой записью службы.
        self.mode("before-effect")
        with panel.wizard.sealed_connection(dict(context=CONTEXT, kubeconfig=str(SOURCE))) as (pinned, hashes), \
             panel.wizard.sealed_connection(dict(context="public", kubeconfig=str(EDGE))) as (entry, _):
            pin = panel.fingerprint([str(SOURCE), CONTEXT, hashes["kubeconfigSHA256"],
                                     hashes["resolvedKubeconfigSHA256"]])
            os.environ["KUBECONFIG"] = entry["kubeconfig"]
            failed = self.cli([*command, "apply", *args, "--output", BASE / "failed.jsonl",
                               "--source-kubeconfig-snapshot", pinned["kubeconfig"], "--source-connection-sha256",
                               pin, "--approved-plan-sha", report["planSHA256"]], ok=False)
            self.assertEqual(json.loads(failed)["code"], "EDGE_SOURCE_CONNECTION_CHANGED")
            self.assertTrue((BASE / "preflight").exists())
            self.assertFalse(any(units.iterdir()) or any(objects.iterdir()))
            SOURCE.write_bytes(original)
            os.environ["KUBECONFIG"] = str(EDGE)
        self.mode("direct")
        result = json.loads(self.cli([*command, "apply", *args, "--output", BASE / "cli.jsonl",
                                      "--approved-plan-sha", report["planSHA256"]]))
        self.assertEqual(result["phase"], "EDGE_RESOURCES_ONLY")
        check = json.loads(self.cli([*command, "readback", *args, "--output", BASE / "check.jsonl",
                                     "--journal", BASE / "cli.jsonl"]))
        self.assertEqual(check, result)
        files = [*units.iterdir(), *objects.iterdir(), *BASE.glob("*.socket")]
        contents = {path: path.read_bytes() for path in files}
        self.assertEqual((len(list(units.iterdir())), len(list(objects.iterdir())), len(files)), (4, 6, 12))
        for path in files:
            path.unlink()

        self.mode("ok")
        self.assertIn("Этап завершён", self.operation("apply", "ok"))
        self.assertIn("Состояние ресурсов подтверждено", self.operation("readback"))
        self.assertFalse((BASE / "unexpected").exists())
        self.assertTrue(journal.read_bytes() == (BASE / "cli.jsonl").read_bytes())
        self.assertTrue(all(path.read_bytes() == data for path, data in contents.items()))
        self.assertEqual(len(list(objects.iterdir())), 6)


if __name__ == "__main__":
    if Path.cwd() != Path("/src") or not (BASE / "fixture").samefile(CONFIG):
        raise SystemExit("Isolated fixture required")
    case = EdgeEquivalence()
    case.prepare()
    case.open_tool("Публичный вход…", CONTEXT, SOURCE, case.exercise)
    print("PASS")
