"""Две штатные точки входа поставки на одних и тех же временных файлах."""

import json
import os
from pathlib import Path
import subprocess
import time
import unittest
from unittest.mock import patch

import portable_desktop as desktop
import portable_release_acquisition as release
import portable_restore_targets as targets
import portable_wizard as wizard
import test_portable_restore_targets as target_fixture
import test_portable_wizard as plan_fixture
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

    def invoke(self, name, confirm=None):
        button = self.controls[name]
        self.assertTrue(button.winfo_viewable() and button.instate(("!disabled",)), name)
        with patch("tkinter.messagebox.askokcancel", return_value=bool(confirm)) as dialog:
            button.invoke()
            self.assertEqual(dialog.call_count, int(confirm is not None))
            if confirm is not None:
                self.assertEqual(dialog.call_args.kwargs["default"], "cancel")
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
