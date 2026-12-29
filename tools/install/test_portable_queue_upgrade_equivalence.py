"""Один переход образа шлюза под защитой очереди в CLI и в полном окне мастера."""

from contextlib import contextmanager
import json
import os
from pathlib import Path
import shutil
import sys
import time
from tkinter import ttk
import unittest
from unittest.mock import patch

import portable_desktop as desktop
import portable_wizard as wizard
import test_installation_parked_queue as native
from test_installation_parked_queue import INITIAL_ROW, SCHEMA_HEAD, SCOPE
from test_portable_gui import descendants
from test_portable_observations_equivalence import BASE, CONFIG, CONTEXT, ObservationSandbox
from test_portable_service_mode_equivalence import QUEUE
from test_portable_state import image_update
from test_portable_trust_equivalence import write

CONNECTION = "synthetic-context"
UIDS = [SCOPE["cluster_uid"], SCOPE["namespace_uid"]]
QUEUE_STATE = Path("/tmp/queue.json")
CHECKED = "Службы и очередь проверены. Ожидающих работ верхнего уровня — 1."
EXPECTED = ["queue:verify", "queue:verify", "deploy:prepare-preflight", "queue:verify", "deploy:preflight",
            "queue:verify", "deploy:upgrade", "gateway:patch", "gateway:ready", "gateway:readback",
            "deploy:readback", "queue:verify"]
READBACK = ["queue:verify", "gateway:readback", "deploy:readback", "queue:verify"]

# Точный SQL и аргументы psql сверяет тот же клиент, что и при проверке версии
# обслуживания. Перед ним проверяем выбор цели и закрытый снимок подключения.
CLIENT = r'''#!/usr/bin/python3 -IS
import json, os, sys
from pathlib import Path
a = sys.argv[1:]
expected = Path("/tmp/connection").read_bytes()
path = Path(a[1] if a[0] == "--kubeconfig" else os.environ["KUBECONFIG"])
if path.read_bytes() != expected or path.stat().st_mode & 0o777 != 0o600:
    sys.exit(2)
fixture = json.loads(Path("/tmp/queue.json").read_bytes())
def emit(value):
    print(json.dumps(value) if not isinstance(value, str) else value)
    sys.exit(0)
if a == ["config","current-context"]:
    emit("synthetic-context")
if a[0] != "--kubeconfig":
    if a[:3] != ["--context","synthetic-context","--request-timeout=15s"]:
        sys.exit(2)
    if a[3:] == ["get","namespace","kodex-system","kodex-runtime","--ignore-not-found","-o","json"]:
        emit({"items":[]})
    for name, uid in fixture["namespaces"].items():
        extra = ["--ignore-not-found"] if name=="kodex-system" else []
        if a[3:] == ["get","namespace",name,*extra,"-o","jsonpath={.metadata.uid}"]:
            emit(uid)
    sys.exit(2)
if a[2:4] != ["--context","synthetic-context"]:
    sys.exit(2)
if a[4] == "--request-timeout=12s":
    if a[5:] == ["config","view","--minify","--flatten","--raw","-o","json"]:
        sys.stdout.buffer.write(expected)
        sys.exit(0)
    if a[5:] == ["-n","kodex-system","get","deployment/control-plane","--ignore-not-found","-o","json"]:
        emit({"kind":"Deployment"})
    for name, uid in fixture["namespaces"].items():
        if a[5:] == ["get","namespace",name,"--ignore-not-found","-o","json"]:
            emit({"kind":"Namespace","metadata":{"name":name,"uid":uid}})
    if fixture.get("denied"):
        Path("/tmp/denied").touch()
        print("private-diagnostic", file=sys.stderr)
        sys.exit(1)
''' + QUEUE[QUEUE.index("for name, uid in fixture"):].replace(
    'print(json.dumps(fixture["observation"]))', '''
row = fixture["observation"]
if fixture.get("interrupt") and "QUEUE_FIXTURE_LOG" in os.environ:
    if Path(os.environ["QUEUE_FIXTURE_LOG"]).read_text().splitlines().count("queue:verify") == 5:
        row["queueSHA256"] = "e"*64
print(json.dumps(row))''')


@unittest.skipUnless(os.environ.get("DISPLAY"), "Xvfb required")
class QueueUpgrade(ObservationSandbox, unittest.TestCase):
    def test_images(self):
        mounts = ["--ro-bind", shutil.which("awk"), BASE / "awk"]
        for path in ("install.sh", "deploy/k8s/base/control-api-gateway/deployment.yaml"):
            mounts.extend(("--ro-bind", wizard.ROOT / path, Path("/src") / path))
        self.sandbox(__file__, "upgrade", CLIENT, mounts,
                     release_files=("installation-parked-queue-readback.sql",),
                     extra_files=("install/portable-release.sh", "install/deploy-platform.sh"), timeout=130)

    def setup_release(self, name):
        self.root = Path("/tmp") / name
        self.root.mkdir(mode=0o700)
        self.env = {}
        self.invoke, self.preimage, self.queue = native.InstallerTests().installer_fixture(
            self.root, interruption="image-patch-timeout", desktop_environment=self.env)
        self.queue.unlink()
        self.connection = self.root / "kubeconfig"
        self.connection.write_bytes(Path("/tmp/connection").read_bytes())
        self.render = self.root / "render.yaml"
        self.sha = wizard.checksum(self.render.read_bytes())
        self.receipt = self.root / "completion.json"
        self.digest = wizard.checksum(self.receipt.read_bytes())
        self.set_queue()

    def set_queue(self, *, version=6, **flags):
        write(QUEUE_STATE, dict(namespaces=dict(zip(("kube-system", "kodex-system"), UIDS)),
                                observation=dict(INITIAL_ROW, maintenanceVersion=version), **flags))

    def state(self):
        gateway = wizard.read_json(Path(self.env["QUEUE_FIXTURE_STATE"]))
        desired, previous = image_update()
        self.assertEqual(gateway["spec"], desired["spec"])
        self.assertEqual(gateway["metadata"]["uid"], previous["metadata"]["uid"])
        self.assertEqual(gateway["metadata"]["generation"], previous["metadata"]["generation"] + 1)
        self.assertEqual(gateway["metadata"]["resourceVersion"], "2")
        self.assertEqual((self.preimage / "parked-queue.json").read_bytes(), self.queue.read_bytes())
        self.assertEqual((self.preimage / "candidate-render.yaml").read_bytes(), self.render.read_bytes())
        self.assertEqual((self.preimage / "bootstrap-completion-input.json").read_bytes(), self.receipt.read_bytes())
        return (gateway, {path.name: path.read_bytes() for path in self.preimage.iterdir() if path.is_file()})

    @contextmanager
    def stale_gateway(self):
        path = Path(self.env["QUEUE_FIXTURE_STATE"])
        current = path.read_bytes()
        write(path, image_update()[1])
        try:
            yield
            self.assertEqual(wizard.read_json(path), image_update()[1])
        finally:
            path.write_bytes(current)

    def direct(self, interrupt):
        self.setup_release("cli-" + str(interrupt))
        capture = [sys.executable, "-B", "tools/install/installation_parked_queue.py", "capture",
                   "--context", CONNECTION, "--kubeconfig", self.connection,
                   "--cluster-uid", UIDS[0], "--namespace-uid", UIDS[1], "--receipt", self.queue,
                   "--render-sha256", self.sha, "--schema-head", str(SCHEMA_HEAD), "--maintenance-version", "6"]
        self.set_queue(denied=True)
        self.assertIn("PARKED_QUEUE_READ_FAILED", self.cli(capture, ok=False))
        Path("/tmp/denied").unlink()
        self.assertFalse(self.queue.exists())
        self.set_queue()
        captured = json.loads(self.cli(capture))
        self.assertEqual(captured["receiptSHA256"], wizard.checksum(self.queue.read_bytes()))
        self.set_queue(version=7)
        result, calls = self.invoke()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("PARKED_QUEUE_MAINTENANCE_CHANGED", result.stderr)
        self.assertEqual(calls, ["queue:verify"])
        self.assertFalse(self.preimage.exists())
        Path(self.env["QUEUE_FIXTURE_LOG"]).unlink()
        self.set_queue(interrupt=interrupt)
        result, calls = self.invoke()
        self.assertEqual(result.returncode, int(interrupt), result.stderr)
        self.assertEqual(calls, EXPECTED)
        if interrupt:
            self.assertIn("PARKED_QUEUE_CHANGED", result.stderr)
        else:
            self.assertEqual(json.loads(result.stdout)["status"], "PARKED_QUEUE_VERIFIED")
        expected = self.state()
        self.set_queue()
        if interrupt:
            with self.stale_gateway():
                result, calls = self.invoke("readback", recover=True)
                self.assertNotEqual(result.returncode, 0)
                self.assertNotIn("PARKED_QUEUE_VERIFIED", result.stdout)
                self.assertEqual(calls, ["queue:verify"])
        result, calls = self.invoke("readback", recover=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(calls, READBACK)
        self.assertEqual(self.state(), expected)
        return expected, json.loads(result.stdout)

    def gui(self, root, tabs, pages):
        work = self.root / self.step
        work.mkdir(mode=0o700)
        recover = self.step == "audit"
        render = self.preimage / "candidate-render.yaml" if recover else self.render
        config = write(work / "installation.json", dict(schema=wizard.FORMAT, identity="bundled", tls="managed",
                       context=CONNECTION, kubeconfig=str(self.connection), render=str(render), render_sha256=self.sha))
        entries = {item.grid_info()["row"]: item for item in pages["Установка"].winfo_children()
                   if isinstance(item, ttk.Entry)}
        for row, value in ((0, work), (1, config)):
            entries[row].delete(0, "end")
            entries[row].insert(0, str(value))
        controls = {item.cget("text"): item for item in descendants(root) if isinstance(item, ttk.Button)}
        buttons = {key: controls[desktop.ACTIONS[key]] for key in ("plan", "queue-plan", "queue-upgrade", "upgrade-readback")}

        def click(action, accept=True):
            button = buttons[action]
            self.assertTrue(button.instate(("!disabled",)), action)
            with patch("tkinter.simpledialog.askstring", side_effect=[*UIDS, self.digest]), \
                    patch("tkinter.simpledialog.askinteger", return_value=6), \
                    patch("tkinter.filedialog.askopenfilename", return_value=str(self.receipt)), \
                    patch("tkinter.messagebox.askokcancel", return_value=accept) as confirm:
                button.invoke()
                if action != "plan":
                    confirm.assert_called_once()
                    self.assertEqual(confirm.call_args.kwargs["default"], "cancel")
                    if action == "queue-upgrade":
                        self.assertIn(wizard.checksum(self.queue.read_bytes()), confirm.call_args.args[1])
                        self.assertIn(self.digest, confirm.call_args.args[1])
            deadline = time.monotonic() + 40
            while buttons["plan"].instate(("disabled",)):
                self.assertLess(time.monotonic(), deadline)
                root.update()
                time.sleep(.01)
            text = str(tabs.master.winfo_children()[-1].cget("text"))
            self.safe(text)
            return text

        click("plan")
        self.assertTrue(buttons["queue-upgrade"].instate(("disabled",)))
        if recover:
            if self.interrupt:
                with self.stale_gateway():
                    self.assertIn("Состояние служб или очереди не подтверждено", click("upgrade-readback"))
                click("plan")
            self.assertIn(CHECKED, click("upgrade-readback"))
            return
        attempt = work / "queue-upgrade"
        self.queue = attempt / "parked-queue.json"
        self.preimage = attempt / "preimage"
        if self.step == "drift":
            self.set_queue(denied=True)
            self.assertIn("Сверьте версию", click("queue-plan"))
            Path("/tmp/denied").unlink()
            self.assertFalse(attempt.exists())
            self.set_queue()
            click("plan")
        self.assertIn("Очередь проверена", click("queue-plan"))
        click("queue-upgrade", False)
        intent = attempt / "intent.json"
        self.assertFalse(intent.exists() or self.preimage.exists())
        if self.step == "drift":
            self.set_queue(version=7)
            self.assertIn("Сверьте версию", click("queue-upgrade"))
            self.assertFalse(intent.exists() or self.preimage.exists())
            return
        status = click("queue-upgrade")
        self.assertIn("Обновление не подтверждено" if self.interrupt else CHECKED, status)
        self.assertTrue(buttons["queue-upgrade"].instate(("disabled",)))
        self.assertEqual(wizard.read_json(intent), dict(clusterUID=UIDS[0], namespaceUID=UIDS[1],
            maintenanceVersion=6, context=CONNECTION, renderSHA256=self.sha,
            completionSHA256=self.digest, queueSHA256=wizard.checksum(self.queue.read_bytes())))
        if self.interrupt:
            self.assertFalse((attempt / "verified.json").exists())
            click("plan")
            self.assertIn("Найдена прошлая попытка", click("queue-plan"))
        else:
            self.assertEqual(wizard.read_json(attempt / "verified.json"), self.verified)

    def compare(self, interrupted):
        expected, self.verified = self.direct(interrupted)
        self.setup_release("gui-" + str(interrupted))
        self.interrupt = interrupted
        environment = wizard.connection_environment
        candidate = dict(images=["gateway"], sourceSHA="b"*40, renderSHA256=self.sha,
                         schemaHeads={"control-plane": SCHEMA_HEAD})
        # В рендере один шлюз. Подготовка полного профиля проверяется отдельно.
        with patch.object(wizard, "ROOT", self.root), patch.object(wizard, "render_options", side_effect=lambda c: c), \
                patch.object(wizard, "plan", return_value=candidate), \
                patch.object(wizard, "connection_environment", side_effect=lambda *a, **k: environment(*a, **k) | self.env):
            if not interrupted:
                self.step = "drift"
                self.in_desktop(self.gui)
            self.step = "update"
            self.set_queue(interrupt=interrupted)
            self.in_desktop(self.gui)
            log = Path(self.env["QUEUE_FIXTURE_LOG"])
            self.assertEqual(log.read_text().splitlines(), EXPECTED)
            self.assertEqual(self.state(), expected)
            self.set_queue()
            self.step = "audit"
            self.in_desktop(self.gui)
            self.assertEqual(log.read_text().splitlines(), EXPECTED + ["queue:verify"] * int(interrupted) + READBACK)
            self.assertEqual(self.state(), expected)


if __name__ == "__main__":
    if Path.cwd() != Path("/src") or not (BASE / "fixture").samefile(CONFIG):
        raise SystemExit("Isolated fixture required")
    os.environ["PATH"] = str(BASE) + ":/usr/bin"
    Path("/tmp/connection").write_bytes(CONFIG.read_bytes().replace(CONTEXT.encode(), CONNECTION.encode()))
    for interrupted in (False, True):
        QueueUpgrade().compare(interrupted)
    print("PASS")
