"""Штатные окна и отдельные CLI читают одни и те же синтетические данные в изоляции Bubblewrap."""

import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
import time
import unittest
from unittest.mock import patch

import portable_image_evidence as image
import portable_runtime as runtime
import portable_session_watch as watch
from test_portable_gui import NetworkTools, descendants
from test_portable_image_evidence import fixtures
import test_portable_session_watch as session


# Оба исполнителя требуют точный путь локальной установки. Он существует только
# внутри изоляции, с синтетическим подключением и единственным клиентом kubectl.
BASE = Path("/fixture")
CONFIG = watch.CONFIG
CONTEXT = watch.CONTEXT
READER = r'''#!/usr/bin/python3 -IS
import json, os, sys
from pathlib import Path
root = Path(__file__).parent
config = Path("/home/s/.kube/config")
a = sys.argv[1:]
def check(ok):
    if not ok:
        sys.exit(2)

def emit(value):
    print(json.dumps(value))
    sys.exit(0)

def private_failure():
    (root / "denied").touch()
    print("private-diagnostic", file=sys.stderr)
    sys.exit(1)

def verify(path):
    check(path.read_bytes() == config.read_bytes())
    check(path.stat().st_mode & 0o777 == 0o600)
    if path != config:
        check(path.parent.stat().st_mode & 0o777 == 0o700)

mode = (root / "mode").read_text()
if a[0] == "--kubeconfig":
    verify(Path(a[1]))
    check(a[2:4] == ["--context", "k3d-kodex"] and a[4] in ("--request-timeout=12s", "--request-timeout=10s"))
    if a[5:] == ["config", "view", "--minify", "--flatten", "--raw", "-o", "json"]:
        sys.stdout.buffer.write(config.read_bytes())
        sys.exit(0)
    if a[5:] == ["get", "namespace", "kube-system", "--ignore-not-found", "-o", "json"]:
        emit(dict(kind="Namespace", metadata=dict(name="kube-system", uid="10000000-0000-4000-8000-000000000001")))
    check(a[5:8] == ["-n", "kodex-system", "get"])
    a = a[8:]
    data = json.loads((root / "controller").read_bytes())
    if a in (["deployment/runtime-controller", "-o", "json"], ["deployment", "runtime-controller", "-o", "json"]):
        if mode == "replace" and (root / "inventory").exists():
            data["deployment"]["metadata"]["uid"] = "10000000-0000-4000-8000-000000000002"
        emit(data["deployment"])
    if a[0] == "replicasets,pods,jobs":
        if mode == "deny":
            private_failure()
        (root / "inventory").touch()
        for kind in ("ReplicaSet", "Pod"):
            meta = data[kind]["metadata"]
            print("\t".join((kind, meta["name"], meta["uid"], "runtime-controller", meta["namespace"],
                             json.dumps(meta["ownerReferences"]))))
        sys.exit(0)
    check(a == ["pod", data["Pod"]["metadata"]["name"], "--ignore-not-found=true", "-o", "jsonpath={@}"])
    if mode == "changed":
        data["Pod"]["spec"]["containers"][0]["command"] = ["/foreign"]
    emit(data["Pod"])

verify(Path(os.environ["KUBECONFIG"]))
check(a[:5] == ["--context", "k3d-kodex", "--namespace", "kodex-system", "--request-timeout=10s"])
a = a[5:]
registry = json.loads((root / "registry").read_bytes())
if a[0] == "get":
    check(a[-2] == "-o" and a[-1].startswith("go-template="))
    if a[1] == "pods":
        emit([registry["pod"]["name"]])
    check(a[2] == registry[a[1]]["name"])
    emit(registry[a[1]])
check(a[:7] == ["exec", registry["pod"]["name"], "--container", "registry", "--", "/bin/sh", "-ec"])
check(a[8] == "evidence-readback" and len(a) == 11)
(root / "exec").touch()
if mode == "deny":
    private_failure()
# Команду из аргументов не исполняем. Возвращаем ровно выбранный слой.
path = a[9]
payload = (root / "manifest").read_bytes() if path.endswith("/link") else (root / Path(path).parent.name).read_bytes()
check(len(payload) <= int(a[10]))
sys.stdout.buffer.write(payload)
'''


class ObservationSandbox(NetworkTools):
    def sandbox(self, script, case, client_script, mounts=(), *, release_files=(), extra_files=(),
                checkout_files=(), client_lock=None, timeout=70):
        display = re.fullmatch(r":([0-9]+)(?:\.0)?", os.environ["DISPLAY"])
        self.assertIsNotNone(display, "Local Xvfb required")
        socket = "/tmp/.X11-unix/X" + display[1]
        with tempfile.TemporaryDirectory() as temp, tempfile.TemporaryDirectory() as private:
            # Внешний каталог закрыт 0700. Внутри изоляции исходники должны
            # сохранять права публичного checkout для штатного inspectSource.
            snapshot = Path(private, "tools")
            snapshot.mkdir()
            snapshot.chmod(0o755)
            # Пока проверяется чистая ревизия исполнителя, рабочее дерево может
            # измениться. В изоляцию передаём отдельную копию скриптов без кэшей.
            for group in ("install", "release", "diagnostics", "dev", "deploy", "ssh-compose"):
                target = Path(snapshot, group)
                target.mkdir()
                target.chmod(0o755)
                for path in (image.wizard.ROOT / "tools" / group).iterdir():
                    selected = path.suffix in (".mjs", ".py") or path.name.endswith("-schema-manifest.json")
                    if group == "deploy" and path.name == "kubernetes-api-egress.sh":
                        selected = True
                    if group + "/" + path.name in extra_files:
                        selected = True
                    if selected and path.is_file() and not path.is_symlink():
                        shutil.copyfile(path, target / path.name)
                        (target / path.name).chmod(0o755 if path.suffix == ".sh" else 0o644)
            for name in release_files:
                self.assertFalse(Path(name).is_absolute() or ".." in Path(name).parts)
                path = image.wizard.ROOT / "tools/release" / name
                self.assertTrue(path.is_file() and path.resolve() == path)
                target = Path(snapshot, "release", name)
                target.parent.mkdir(exist_ok=True)
                target.parent.chmod(0o755)
                shutil.copyfile(path, target)
                target.chmod(0o755 if path.stat().st_mode & 0o111 else 0o644)
            if client_lock:
                # Только тестовый выпуск клиента. Рабочая ведомость не изменяется.
                (snapshot / "install/components.lock.json").write_text(json.dumps(client_lock))
            config = Path(temp, "fixture")
            config.write_text(json.dumps(session.CONNECTION))
            config.chmod(0o600)
            client = Path(temp, "kubectl")
            client.write_text(client_script)
            client.chmod(0o700)
            # Права исходного checkout могут быть ограничены umask 077. Не меняем их
            # и не передаём внутрь его файлы напрямую при проверке доступности исходников.
            readonly = []
            for name in ("infra/public-ingress/edge-plan.mjs", "infra/public-ingress/edge-model.mjs", *checkout_files):
                relative = Path(name)
                self.assertFalse(relative.is_absolute() or ".." in relative.parts)
                source = image.wizard.ROOT / relative
                self.assertTrue(source.is_file() and source.resolve() == source)
                copy = Path(private, "checkout", relative)
                copy.parent.mkdir(parents=True, exist_ok=True)
                shutil.copyfile(source, copy)
                copy.chmod(0o755 if source.stat().st_mode & 0o111 else 0o644)
                readonly.extend(("--ro-bind", copy, Path("/src") / relative))
            args = ["bwrap", "--unshare-all", "--die-with-parent", "--ro-bind", "/usr", "/usr",
                    "--symlink", "usr/bin", "/bin", "--symlink", "usr/lib", "/lib", "--symlink", "usr/lib64", "/lib64",
                    "--ro-bind", "/etc/fonts", "/etc/fonts", "--proc", "/proc", "--dev", "/dev", "--tmpfs", "/tmp",
                    "--tmpfs", "/home", "--ro-bind", socket, socket, "--ro-bind", os.environ["XAUTHORITY"], "/xauth",
                    "--bind", temp, BASE, "--ro-bind", config, CONFIG, "--ro-bind", shutil.which("node"), BASE / "node",
                    "--ro-bind", shutil.which("git"), BASE / "git", "--tmpfs", "/src", *mounts,
                    *readonly, "--ro-bind", snapshot, "/src/tools", "--chdir", "/src", "--clearenv",
                    "--setenv", "LANG", "C.UTF-8", "--setenv", "PATH", BASE, "--setenv", "HOME", "/home/s",
                    "--setenv", "KUBECONFIG", CONFIG, "--setenv", "DISPLAY", os.environ["DISPLAY"],
                    "--setenv", "XAUTHORITY", "/xauth", sys.executable, "-B", "/src/tools/install/" + Path(script).name,
                    case]
            result = subprocess.run(args, stdin=subprocess.DEVNULL, capture_output=True, timeout=timeout)
            self.assertTrue(session.PRIVATE.encode() not in result.stderr and b"private-diagnostic" not in result.stderr)
            self.assertEqual(result.returncode, 0, result.stderr.decode(errors="replace")[-1400:])
            self.assertNotIn(b"Traceback", result.stderr)
            self.assertEqual(result.stdout.strip(), b"PASS")

    def mode(self, mode):
        (BASE / "mode").write_text(mode)
        for marker in ("inventory", "exec", "follow", "network-read", "denied"):
            (BASE / marker).unlink(missing_ok=True)

    def cli(self, command, *, ok=True, data=None, timeout=25):
        result = subprocess.run(command, input=data or b"", timeout=timeout, capture_output=True)
        self.safe((result.stdout + result.stderr).decode())
        self.assertEqual(result.returncode, 0 if ok else 1, result.stderr)
        return (result.stdout if ok else result.stderr).decode()

    def safe(self, message):
        for marker in (session.PRIVATE, "private-diagnostic", "private.invalid", "synthetic-public-key",
                       "synthetic-not-a-signature-proof", "usr_privateactor", "Private human", "/private/do-not-output"):
            self.assertTrue(marker not in message)

    def init_release(self):
        # Свой каталог Git внутри tmpfs нужен штатной проверке ревизии исполнителя.
        for args in (["init", "-q"], ["add", "tools", "infra"],
                     ["-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-qm", "Макет"]):
            self.cli(["git", *args])


@unittest.skipUnless(os.environ.get("DISPLAY"), "Xvfb required")
class Observations(ObservationSandbox, unittest.TestCase):
    def isolated(self, case):
        self.sandbox(__file__, case, session.SessionWatch.client_script() if case == "session" else READER)

    def test_scanner(self):
        self.isolated("scanner")

    def test_session(self):
        self.isolated("session")

    def test_controller(self):
        self.isolated("controller")

    def invoke(self, action, confirm=None):
        button = self.button(action)
        self.assertTrue(button.winfo_viewable() and button.instate(("!disabled",)), action)
        with patch("tkinter.messagebox.askokcancel", return_value=bool(confirm)) as dialog:
            button.invoke()
            self.assertEqual(dialog.call_count, int(confirm is not None))
            if confirm is not None:
                self.assertEqual(dialog.call_args.kwargs["default"], "cancel")
                self.assertIn(fixtures.DEP_UID, dialog.call_args.args[1])
                self.assertIn(fixtures.ARTIFACT, dialog.call_args.args[1])
                if not confirm:
                    return
            self.assertTrue(button.instate(("disabled",)))
            deadline = time.monotonic() + 28
            while button.instate(("disabled",)):
                self.assertLess(time.monotonic(), deadline)
                self.window.update()
                time.sleep(0.01)
            self.window.update()
            message = self.status.cget("text")
            self.safe(message)
            return message

    def session_case(self):
        self.actions = watch.ACTIONS

        def check():
            self.fill("Организация (org_…)", session.ORG)
            self.fill("Сессия (ses_…)", session.SESSION)
            self.fill("Наблюдение, с (1–180)", "1")
            for mode, project, summary in (
                ("normal", session.PROJECT, "TASK_READ_FAILED"),
                ("normal", "prj_foreign", watch.UNBOUND),
                ("denied", session.PROJECT, watch.ACCESS),
            ):
                self.fill("Проект (prj_…)", project)
                self.mode(mode)
                raw = self.cli(["node", watch.WATCHER, "--session-ref", session.SESSION,
                                "--organization-ref", session.ORG, "--timeout-seconds", "1",
                                "--project-ref", project], ok=mode != "denied")
                if mode == "denied":
                    self.assertIn("WATCH_FAILED", raw)
                elif project == session.PROJECT:
                    self.assertIn("WORKER_OBSERVED", raw)
                    self.assertIn("TASK_READ_FAILED", raw)
                else:
                    self.assertIn("UNKNOWN_NO_WORKER", raw)
                    self.assertNotIn("PVC_BINDING_VERIFIED", raw)
                self.mode(mode)
                message = self.invoke("watch")
                self.assertIn(summary, message)
                self.assertNotIn(session.PROJECT, message)
                self.assertEqual((BASE / "follow").exists(), mode != "denied" and project == session.PROJECT)
                self.assertEqual((BASE / "network-read").exists(), mode != "denied")
                self.assertFalse(Path((BASE / "snapshot").read_text()).exists())

        self.open_tool("Проверить архив сессии…", CONTEXT, CONFIG, check, "Доступность")

    def scanner_case(self):
        from tkinter.scrolledtext import ScrolledText

        self.actions = image.ACTIONS
        fixture = fixtures.Evidence(risk=True)
        registry = dict(zip(("pod", "replicaset", "deployment"), fixtures.chain()))
        (BASE / "registry").write_bytes(fixtures.encoded(registry))
        (BASE / "manifest").write_text(fixture.manifest_digest())
        (BASE / fixture.manifest_digest()[7:]).write_bytes(fixtures.encoded(fixture.document))
        for digest, blob in fixture.blobs.items():
            (BASE / digest[7:]).write_bytes(blob)
        values = dict(deployment_uid=fixtures.DEP_UID, artifact_ref=fixtures.ARTIFACT, image_digest=fixtures.IMAGE,
                      evidence_manifest_digest=fixture.manifest_digest(), vulnerability_sha256=fixture.sha,
                      projection_sha256=fixture.projection_sha, admission_receipt_sha256=fixture.receipt_sha,
                      risk_acceptance_sha256=fixture.risk_sha)

        def check():
            output = next(w for w in descendants(self.frame) if isinstance(w, ScrolledText))
            for key, value in values.items():
                self.fill(image.FIELDS[key][0], value)
            self.mode("normal")
            self.invoke("verify", False)
            self.assertFalse((BASE / "exec").exists())
            command = [sys.executable, "-B", image.diagnostic.__file__, "--context", CONTEXT, "--kubeconfig", CONFIG]
            for key, value in values.items():
                command += ["--" + key.replace("_", "-"), value]
            expected = json.loads(self.cli(command))
            self.assertTrue(expected["riskAcceptancePresent"])
            self.assertEqual(expected["blockingMatchCount"], 2)
            self.mode("normal")
            self.assertIn("Отпечатки совпали", self.invoke("verify", True))
            self.assertTrue((BASE / "exec").exists())
            visible = output.get("1.0", "end-1c")
            self.safe(visible)
            self.assertEqual(visible, image.details(expected))
            self.assertIn("Блокирующих · 2", visible)
            self.assertIn("GHSA-abcd-2345-vwx8", visible)
            original = registry["deployment"]["uid"]
            registry["deployment"]["uid"] = "90000000-0000-4000-8000-000000000001"
            (BASE / "registry").write_bytes(fixtures.encoded(registry))
            self.mode("normal")
            self.assertIn("REGISTRY_DEPLOYMENT_UID_MISMATCH", self.cli(command, ok=False))
            self.assertEqual(self.invoke("verify", True), image.FAILURES["REGISTRY_DEPLOYMENT_UID_MISMATCH"])
            self.assertFalse((BASE / "exec").exists())
            self.assertEqual(output.get("1.0", "end-1c"), "")
            registry["deployment"]["uid"] = original
            (BASE / "registry").write_bytes(fixtures.encoded(registry))
            self.mode("deny")
            self.assertIn("REGISTRY_READBACK_FAILED", self.cli(command, ok=False))
            self.mode("deny")
            self.assertEqual(self.invoke("verify", True), image.FAILURES["REGISTRY_READBACK_FAILED"])
            self.assertTrue((BASE / "exec").exists())
            self.assertEqual(output.get("1.0", "end-1c"), "")

        self.open_tool("Сверить отчёт сканера…", CONTEXT, CONFIG, check, "Доступность")

    def controller_case(self):
        self.init_release()
        self.actions = runtime.ACTIONS
        name, namespace = "runtime-controller", "kodex-system"
        uid = "10000000-0000-4000-8000-000000000003"
        image_id = "images.invalid/controller@sha256:" + "c" * 64
        spec = dict(containers=[dict(name="app", image=image_id, command=["/controller"])])
        deployment = dict(metadata=dict(uid=uid, generation=1), spec=dict(replicas=1, template=dict(spec=spec)),
                          status=dict(observedGeneration=1, replicas=1, updatedReplicas=1, readyReplicas=1,
                                      availableReplicas=1))
        rs = dict(name=name + "-rs", uid="rs", namespace=namespace,
                  ownerReferences=[dict(kind="Deployment", name=name, uid=uid, controller=True)])
        pod = dict(kind="Pod", metadata=dict(name=name + "-pod", uid="pod", namespace=namespace,
                   labels={"app.kubernetes.io/name": name},
                   ownerReferences=[dict(kind="ReplicaSet", name=rs["name"], uid="rs", controller=True)]),
                   spec=spec, status=dict(phase="Running", conditions=[dict(type="Ready", status="True")],
                   containerStatuses=[dict(name="app", ready=True, imageID=image_id, state=dict(running={}))]))
        (BASE / "controller").write_text(json.dumps(dict(deployment=deployment, ReplicaSet=dict(metadata=rs), Pod=pod)))
        command = ["node", runtime.RELEASE / "component-serving-readback.mjs", CONFIG, CONTEXT, uid, "ready"]
        fingerprint = runtime.fingerprint(deployment["spec"])

        def check():
            self.fill("Операция", runtime.STEPS["component"])
            self.window.update()
            self.fill("Ожидаемое состояние", "Готовы")
            self.fill("Ожидаемый SHA-256 (если известен)", fingerprint)
            for mode in ("ready", "changed", "replace", "deny"):
                ok = mode in ("ready", "changed")
                self.mode(mode)
                raw = self.cli(command, ok=ok, data=json.dumps(dict(spec=deployment["spec"])).encode())
                if ok:
                    result = json.loads(raw)
                    self.assertEqual(result["deploymentUID"], uid)
                    self.assertEqual(result["activePods"], 1)
                    self.assertIs(result["confirmed"], mode == "ready")
                else:
                    self.assertIn("Component serving readback failed", raw)
                self.assertEqual((BASE / "denied").exists(), mode == "deny")
                self.mode(mode)
                message = self.invoke("review")
                if ok:
                    self.assertIn("Состояние подтверждено." if mode == "ready" else "Состояние не подтверждено.", message)
                    for text in (uid, fingerprint, "Активных Pod · 1"):
                        self.assertIn(text, message)
                else:
                    self.assertIn("Проверьте права", message)
                    self.assertNotIn(uid, message)
                self.assertEqual((BASE / "inventory").exists(), mode != "deny")
                self.assertEqual((BASE / "denied").exists(), mode == "deny")

        self.open_tool("Контроллер и очередь…", CONTEXT, CONFIG, check, "Выпуск")


if __name__ == "__main__":
    if Path.cwd() != Path("/src") or not (BASE / "fixture").samefile(CONFIG):
        raise SystemExit("Isolated fixture required")
    case = Observations()
    {"scanner": case.scanner_case, "session": case.session_case, "controller": case.controller_case}[sys.argv[1]]()
    print("PASS")
