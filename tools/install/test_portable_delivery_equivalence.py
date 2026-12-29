"""Две штатные точки входа поставки на одних и тех же временных файлах."""

from contextlib import nullcontext, redirect_stderr, redirect_stdout
import io
import json
import os
from pathlib import Path
import subprocess
import sys
import time
from types import SimpleNamespace
import unittest
from unittest.mock import patch

import portable_desktop as desktop
import portable_release_acquisition as release
import portable_restore_targets as targets
import portable_wizard as wizard
import test_portable_restore_targets as target_fixture
import test_portable_wizard as plan_fixture
from test_portable_session_watch import CONNECTION, PRIVATE
import test_portable_release_acquisition as signed
from test_portable_gui import NetworkTools, descendants


@unittest.skipUnless(os.environ.get("DISPLAY"), "Xvfb required")
class DeliveryEquivalence(NetworkTools, unittest.TestCase):
    def page(self, name, exercise):
        from tkinter import ttk

        def drive(root, tabs, pages):
            tabs.select(pages[name])
            root.update()
            self.window = root
            self.frame = pages[name]
            self.controls = {button.cget("text"): button for button in descendants(root)
                             if isinstance(button, ttk.Button)}
            self.summary, self.status = [w for w in tabs.master.winfo_children() if isinstance(w, ttk.Label)][-2:]
            exercise()

        self.in_desktop(drive)

    def invoke(self, name, confirm=None, expected=()):
        button = self.controls[name]
        self.assertTrue(button.winfo_viewable() and button.instate(("!disabled",)), name)
        with patch("tkinter.messagebox.askokcancel", return_value=bool(confirm)) as dialog:
            button.invoke()
            self.assertEqual(dialog.call_count, int(confirm is not None))
            if confirm is not None:
                self.assertEqual(dialog.call_args.kwargs["default"], "cancel")
                for value in expected:
                    self.assertIn(value, dialog.call_args.args[1])
                self.assertFalse(PRIVATE in dialog.call_args.args[1])
                if not confirm:
                    return
            self.assertTrue(button.instate(("disabled",)))
            deadline = time.monotonic() + 90
            # После сохранения кнопка остаётся заблокированной. Тег и поля становятся доступны.
            field = self.frame.grid_slaves(row=0, column=1)[0]
            while field.instate(("disabled",)):
                self.assertLess(time.monotonic(), deadline)
                self.window.update()
                time.sleep(0.01)
            self.assertFalse(PRIVATE in self.status.cget("text"))
            return self.status.cget("text")

    def test_plan_external(self):
        fixture = plan_fixture.WizardTest()
        fixture.setUp()
        self.addCleanup(fixture.doCleanups)
        with patch.dict(os.environ, HOME=str(fixture.state), KUBECONFIG="/dev/null"):
            fixture.setUpClass()
            self.compare_plan(fixture, "external", "external")

    def compare_plan(self, fixture, identity, tls):
        config = fixture.stage_render(identity, tls)
        filename = f"{identity}-{tls}.json"
        result = fixture.plan_cli(config, filename)
        self.assertEqual(result.returncode, 0)
        plan = json.loads(result.stdout)
        self.assertEqual((plan["identityMode"], plan["publicTLSMode"]), (identity, tls))
        self.assertTrue(plan["images"])

        def exercise():
            self.fill("Рабочий каталог (0700)", fixture.state)
            self.fill("Готовый installation.json", fixture.state / filename)
            self.assertIn("Готово", self.invoke(desktop.ACTIONS["plan"]))
            summary = self.summary.cget("text")
            for key in ("renderSHA256", "sourceSHA"):
                self.assertIn(plan[key], summary)
            for service, version in plan["schemaHeads"].items():
                self.assertIn(f"{service} {version}", summary)
            for phrase in (f"Образы  {len(plan['images'])}", wizard.IDENTITY[identity], wizard.TLS[tls]):
                self.assertIn(phrase, summary)
            self.assertNotIn(config["kubeconfig"], summary)
            self.assertTrue(self.controls[desktop.ACTIONS["apply"]].instate(("disabled",)))

        self.page("Установка", exercise)
        self.assertFalse((fixture.state / "preimage").exists())
        self.assertFalse(Path(config["kubeconfig"]).exists())

        # После реального плана обе стороны заново проходят допуск и применение
        # с одинаковыми исходными файлами и независимыми журналами попыток.
        context = config["context"]
        connection = CONNECTION | {"current-context": context, "contexts": [CONNECTION["contexts"][0] | {"name": context}]}
        wizard.write_json(Path(config["kubeconfig"]), connection)
        Path(config["oidc_ca_file"]).write_text("synthetic-ca")
        profile = fixture.state / filename
        cli = self.install_attempt(profile, config, plan, "cli")
        gui = self.install_attempt(profile, config, plan, "gui")
        self.assertEqual(cli, gui)

    def install_attempt(self, profile, config, plan, channel):
        state = profile.parent / channel
        state.mkdir(mode=0o700)
        preflight = state / "preflight.json"
        marker = state / "preimage/apply-started.sha256"
        calls = []
        denied = True
        cluster = plan_fixture.CLUSTER
        connection = Path(config["kubeconfig"]).read_bytes()

        def kubectl(pinned, *args):
            self.assertEqual(Path(pinned["kubeconfig"]).read_bytes(), connection)
            if args == ("config", "view", "--minify", "--flatten", "--raw", "-o", "json"):
                return connection
            self.assertNotEqual(pinned["kubeconfig"], config["kubeconfig"])
            if denied:
                raise wizard.Rejected("KUBERNETES_READ_FAILED")
            if args[:2] == ("get", "namespace"):
                uid = {"kube-system": cluster, "kodex-system": plan_fixture.NAMESPACE}[args[2]]
                return json.dumps(dict(kind="Namespace", metadata=dict(name=args[2], uid=uid))).encode()
            if args in (("get", "storageclasses", "-o", "json"), ("get", "nodes", "-o", "json")):
                return b'{"kind":"List","items":[]}'
            self.assertEqual(args[:3], ("-n", "kodex-system", "get"))
            return b'{}' if marker.exists() else b''

        def native(args, *, stdout, **options):
            # Граница настоящего дочернего install.sh. Даже при ошибке теста
            # вызов с неизвестным режимом не передаётся внешней программе.
            def flag(key):
                self.assertEqual(args.count(key), 1)
                return args[args.index(key)+1]
            self.assertEqual(args[:2], [str(wizard.ROOT / "install.sh"), "--portable-release"])
            self.assertEqual(flag("--render-sha256"), plan["renderSHA256"])
            self.assertFalse(PRIVATE in " ".join(args))
            mode = flag("--mode")
            if mode != "plan":
                self.assertEqual(flag("--expected-cluster-uid"), plan_fixture.CLUSTER)
                self.assertEqual(flag("--context"), config["context"])
                self.assertNotEqual(flag("--kubeconfig"), config["kubeconfig"])
                self.assertEqual(Path(flag("--kubeconfig")).read_bytes(), connection)
                calls.append(mode)
            if mode == "plan":
                stdout.write(json.dumps(plan).encode())
            elif mode == "preflight-install":
                stdout.write(json.dumps(dict(status="PREFLIGHT_PASSED", renderSHA256=plan["renderSHA256"])).encode())
            else:
                self.assertEqual(flag("--expected-installation-namespace"), plan_fixture.NAMESPACE)
                if mode == "apply":
                    self.assertEqual(Path(flag("--preimage-directory")), marker.parent)
                    marker.parent.mkdir(mode=0o700)
                    marker.touch(mode=0o600, exist_ok=False)
                    marker.write_text(plan["renderSHA256"] + "\n")
                else:
                    self.assertEqual(mode, "readback")
                    self.assertTrue(marker.exists())
            return nullcontext(SimpleNamespace(wait=lambda: int(mode == "apply")))

        def cli(phase, error=None):
            args = ["portable_wizard.py", "--state-directory", str(state), "--config", str(profile), "--phase", phase]
            out, err = io.StringIO(), io.StringIO()
            mask = os.umask(0o077)
            try:
                with patch.object(sys, "argv", args), redirect_stdout(out), redirect_stderr(err):
                    result = wizard.main()
            finally:
                os.umask(mask)
            self.assertFalse(PRIVATE in out.getvalue() + err.getvalue())
            self.assertEqual(result, int(error is not None))
            if error:
                self.assertIn(error, err.getvalue())
                self.assertFalse(out.getvalue())
                return
            return json.loads(out.getvalue())["status"]

        def desktop_attempt():
            nonlocal denied, cluster
            self.fill("Рабочий каталог (0700)", state)
            self.fill("Готовый installation.json", profile)
            check, apply = desktop.ACTIONS["preflight"], desktop.ACTIONS["apply"]
            if marker.exists():
                self.assertIn("Готово", self.invoke(check))
                self.assertIn("Состояние проверено", self.invoke(apply, True, preview))
                return
            self.assertIn("права оператора", self.invoke(check))
            self.assertFalse(preflight.exists())
            self.assertTrue(self.controls[apply].instate(("disabled",)))
            denied = False
            self.assertIn("Готово", self.invoke(check))
            self.invoke(apply, False, preview)
            self.assertFalse(marker.exists())
            cluster = plan_fixture.NAMESPACE
            self.assertIn("Сверьте целевой кластер", self.invoke(apply, True, preview))
            self.assertFalse(marker.exists())
            self.assertTrue(self.controls[apply].instate(("disabled",)))
            cluster = plan_fixture.CLUSTER
            self.assertIn("Готово", self.invoke(check))
            self.assertIn("Проверьте профиль", self.invoke(apply, True, preview))
            self.assertTrue(marker.exists())
            self.assertTrue(self.controls[apply].instate(("disabled",)))

        preview = (desktop.CONFIRM["apply"], plan_fixture.CLUSTER, plan["renderSHA256"])
        with patch.object(wizard, "kubectl_bytes", side_effect=kubectl), patch.object(subprocess, "Popen", side_effect=native):
            if channel == "cli":
                cli("preflight", "KUBERNETES_READ_FAILED")
                self.assertFalse(preflight.exists())
                denied = False
                self.assertEqual(cli("preflight"), "PREFLIGHT_PASSED")
                cluster = plan_fixture.NAMESPACE
                cli("apply", "PREFLIGHT_TARGET_MISMATCH")
                self.assertFalse(marker.exists())
                cluster = plan_fixture.CLUSTER
                cli("apply", "APPLY_FAILED")
                self.assertTrue(marker.exists())
                self.assertEqual(cli("apply"), "READ_BACK")
            else:
                self.page("Установка", desktop_attempt)
                self.page("Установка", desktop_attempt)
        self.assertEqual(calls, ["preflight-install", "apply", "readback"])
        self.assertEqual(marker.read_text().strip(), plan["renderSHA256"])
        for path in state.rglob("*"):
            if path.is_file():
                self.assertEqual(path.stat().st_mode & 0o777, 0o600)
                self.assertFalse(PRIVATE.encode() in path.read_bytes())
        return preflight.read_bytes(), marker.read_bytes()

    def test_acquire_and_stage(self):
        fixture = signed.SignedFixture(self)
        parent = fixture.root / "console"
        parent.mkdir(mode=0o700)
        snapshot = fixture.root / "installation-release.json"
        wizard.write_json(snapshot, dict(profile="web-only", tag="v0.1.0-prealpha.6", schemaHeads=signed.publisher.HEADS))
        cli = subprocess.run([wizard.ROOT / "install.sh", "--signed-release", "--tag", signed.TAG, "--bundle",
                              fixture.assets, "--output-parent", parent], capture_output=True, timeout=30, umask=0o077,
                             env={"PATH": os.environ["PATH"], "HOME": str(fixture.root)})
        self.assertEqual(cli.returncode, 0)
        receipt = json.loads(cli.stdout)
        self.assertEqual(receipt["status"], "RELEASE_ACQUIRED")
        lock = receipt["releaseLockSHA256"]
        revision = receipt["sourceSHA"]
        selected = []

        def display(row):
            return self.frame.grid_slaves(row=row, column=1)[0].get()

        def save():
            self.fill("Точный тег", signed.TAG)
            self.fill("Куда сохранить (0700)", fixture.output)
            self.fill("Местный комплект (0700)", fixture.assets)
            self.assertIn("Подпись и файл версий проверены", self.invoke(release.ACTIONS["release-review"]))
            self.assertEqual((display(6), display(7)), (revision, lock))
            self.invoke(release.ACTIONS["release-save"], False)
            self.assertEqual(list(fixture.output.iterdir()), [])
            self.assertIn("Сохранённый комплект проверен", self.invoke(release.ACTIONS["release-save"], True))
            selected.append(Path(display(5)))
            self.assertEqual(selected[0].parent, fixture.output)
            for name in release.ASSET_LIMITS:
                self.assertTrue((selected[0] / name).read_bytes() == (Path(receipt["directory"]) / name).read_bytes())

        def stage():
            self.fill("Точный тег", signed.TAG)
            with patch("tkinter.filedialog.askdirectory", return_value=str(selected[0])):
                self.assertIn("Сохранённый комплект проверен", self.invoke(release.ACTIONS["release-readback"]))
            self.assertEqual((display(6), display(7)), (revision, lock))
            with patch("tkinter.filedialog.askopenfilename", return_value=str(snapshot)):
                self.invoke(release.STAGE_TITLE, False)
                self.assertEqual(list(fixture.output.iterdir()), selected)
                self.assertIn("Квитанция и файл для рендера проверены", self.invoke(release.STAGE_TITLE, True))
            folder = Path(display(10))
            self.assertEqual(folder.parent, fixture.output)
            checked = subprocess.run(["node", release.VERIFIER, "verify-stage", "--channel", "rc", "--tag", signed.TAG,
                                      "--installed", snapshot, "--candidate-tag", signed.TAG, "--candidate-source-sha", revision,
                                      "--candidate-lock-sha256", lock, "--directory", folder, "--stage-sha256", display(11),
                                      "--output-lock", parent / "verified-lock.json"], timeout=20, capture_output=True)
            self.assertEqual(checked.returncode, 0)
            self.assertEqual(json.loads(checked.stdout)["status"], "UPDATE_STAGE_VERIFIED")
            self.assertTrue((folder / "verified-lock.json").read_bytes() == (parent / "verified-lock.json").read_bytes())

        self.page("Выпуск", save)
        self.page("Выпуск", stage)

        def history():
            self.fill("Точный тег", signed.TAG)
            self.fill("Куда сохранить (0700)", fixture.output)
            status = self.invoke(release.ACTIONS["release-review"])
            self.assertEqual(status, release.HELP["RELEASE_HISTORY_ONLY"])
            self.assertEqual((display(6), display(7)), (revision, fixture.example.lock_sha))
            for label in (release.ACTIONS["release-save"], release.STAGE_TITLE):
                self.assertTrue(self.controls[label].instate(("disabled",)))
            with patch("tkinter.messagebox.showinfo") as dialog:
                self.controls["Переход к схеме мастера"].invoke()
                self.assertIn(f"Исходная схема · {signed.publisher.HEADS['control-plane']}", dialog.call_args.kwargs["detail"])

        before = set(fixture.output.iterdir())
        fixture.example.historical_profile()
        fixture.example.signed(signed.TAG)
        self.page("Выпуск", history)
        self.assertEqual(before, set(fixture.output.iterdir()))

    def test_target_fingerprint(self):
        fixture = target_fixture.Fixture()
        fixture.setUp()
        self.addCleanup(fixture.doCleanups)
        controller = fixture.directory / "backup-controller"
        targets.build_controller(controller)

        def direct():
            return subprocess.run([controller, "fingerprint-targets"], timeout=15, capture_output=True,
                                  env={"DEPLOYMENT_ENVIRONMENT": "production",
                                       "BACKUP_CONTROLLER_RESTORE_TARGETS_FILE": str(fixture.path)})

        result = direct()
        self.assertEqual(result.returncode, 0)
        expected = json.loads(result.stdout)["targetSetSha256"]
        fixture.bind(targetSetSha256=expected)

        def exercise():
            self.fill("Среда", targets.ENVIRONMENTS["production"])
            self.fill("Цели · targets.json", fixture.path)
            self.fill("Допуск · approval.json", fixture.approval)
            self.fill("ID копии", fixture.pins["backupId"])
            self.fill("ID пробы", fixture.pins["restoreId"])
            self.fill("ID допуска", fixture.pins["approvalId"])
            self.assertIn("Сверка выполнена", self.invoke(targets.ACTIONS["targets-check"]))
            self.assertIn("Три идентификатора и отпечаток совпали", self.summary.cget("text"))
            self.assertEqual(self.frame.grid_slaves(row=8, column=1)[0].get(), expected)
            with patch("tkinter.filedialog.askdirectory", return_value=str(fixture.directory)):
                self.invoke(targets.ACTIONS["targets-save"], False)
                self.assertFalse(list(fixture.directory.glob("restore-check-*")))
                self.assertIn("Сохранён и перечитан", self.invoke(targets.ACTIONS["targets-save"], True))
            report, = fixture.directory.glob("restore-check-*/report.json")
            self.assertEqual(report.stat().st_mode & 0o777, 0o600)
            self.assertNotIn("synthetic-", report.read_text())
            record = json.loads(report.read_bytes())
            self.assertEqual(record["targetSetSha256"], expected)
            self.assertFalse(record["remoteStateChecked"] or record["restoreExecuted"] or record["approvalIssued"])
            with patch("tkinter.filedialog.askopenfilename", return_value=str(report)):
                self.assertIn("Отчёт совпал", self.invoke(targets.ACTIONS["targets-readback"]))
            modified = target_fixture.specification()
            modified["databases"][0]["database"] = "postgres"
            target_fixture.input_file(fixture.path, modified)
            self.assertNotEqual(direct().returncode, 0)
            self.assertEqual(self.invoke(targets.ACTIONS["targets-check"]), targets.HELP["TARGETS_REJECTED"])
            self.assertTrue(self.controls[targets.ACTIONS["targets-save"]].instate(("disabled",)))
            self.assertEqual(self.frame.grid_slaves(row=8, column=1)[0].get(), "")

        self.page("Цели пробы", exercise)
