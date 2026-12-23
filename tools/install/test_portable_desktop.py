"""Операторский мастер до запуска Control Center использует проверки существующей поставки."""

from pathlib import Path
from tempfile import TemporaryDirectory
import unittest
from unittest.mock import patch

import portable_desktop as desktop
import portable_wizard as wizard


class DesktopTest(unittest.TestCase):
    def setUp(self):
        directory = TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.state = Path(directory.name)
        self.config = dict(schema=wizard.FORMAT, identity="bundled", tls="managed",
                           context="fixture", kubeconfig="/private/kubeconfig", render="/private/render",
                           render_sha256="a"*64)
        self.fields = dict(state=str(self.state), **self.config)
        self.candidate = dict(images=["fixture"], sourceSHA="b"*40, renderSHA256="a"*64, schemaHeads={"test": 1})
        self.receipt = dict(schema=wizard.PREFLIGHT_FORMAT, configuration=self.config, plan=self.candidate,
                            target=dict(clusterUID="fixture", hasInstallation=False), preflight=dict(storageClasses=["fast"]))
        render = patch.object(wizard, "render_options", side_effect=lambda config: config)
        render.start()
        self.addCleanup(render.stop)

    def test_apply_requires_original_preview_after_restart(self):
        with patch.object(wizard, "preflight", return_value=self.receipt) as prepare:
            review = desktop.execute("preflight", self.fields)
            self.assertEqual(review.classes, ("fast",))
            self.assertNotIn("/private", review.summary)
            self.assertEqual(desktop.execute("preflight", self.fields), review)
            prepare.assert_called_once()
        with patch.object(wizard, "reconcile", return_value={"status": "READ_BACK"}) as apply:
            with self.assertRaises(wizard.Rejected):
                desktop.execute("apply", self.fields)
            self.assertEqual(desktop.execute("apply", self.fields, review), "READ_BACK")
            self.receipt["target"]["clusterUID"] = "changed"
            wizard.write_json(self.state / "preflight.json", self.receipt, replace=True)
            with self.assertRaises(wizard.Rejected):
                desktop.execute("apply", self.fields, review)
            apply.assert_called_once_with(self.config, self.state)

    def test_unknown_action_lock_and_rights(self):
        with self.assertRaises(wizard.Rejected):
            desktop.execute("exec", self.fields)
        with wizard.lock_directory(self.state), self.assertRaises(wizard.Rejected):
            desktop.execute("plan", self.fields)
        self.state.chmod(0o755)
        with self.assertRaises(wizard.Rejected):
            desktop.execute("plan", self.fields)

    def test_resume_precondition_and_probe_class(self):
        with patch.object(wizard, "preflight", return_value=self.receipt):
            review = desktop.execute("preflight", self.fields)
        with patch.object(wizard, "resume_installation", side_effect=wizard.Rejected("RESUME_PLAN_MISMATCH")) as resume:
            with self.assertRaises(wizard.Rejected):
                desktop.execute("resume", self.fields, review)
            resume.assert_called_once_with(self.config, self.state, check_only=True)
        with patch.object(wizard, "probe_storage") as probe:
            with self.assertRaises(wizard.Rejected):
                desktop.execute("probe-storage", self.fields, review, "other")
            probe.assert_not_called()

    def test_initial_resume_matches_confirmation_and_never_switches_after_rejection(self):
        with patch.object(wizard, "preflight", return_value=self.receipt):
            review = desktop.execute("preflight", self.fields)
        fields = self.fields | {"resume_stage": "initial"}
        for proof in (wizard.INITIAL_RESUME_READY, wizard.RESUME_READY, "READ_BACK"):
            with self.subTest(proof=proof), patch.object(wizard, "resume_installation",
                    side_effect=[{"status": proof}, {"status": "RESUMED_AND_READ_BACK"}]) as run:
                if proof == wizard.RESUME_READY:
                    with self.assertRaisesRegex(wizard.Rejected, "RESUME_PLAN_MISMATCH"):
                        desktop.execute("resume", fields, review)
                else:
                    expected = "READ_BACK" if proof == "READ_BACK" else "RESUMED_AND_READ_BACK"
                    self.assertEqual(desktop.execute("resume", fields, review), expected)
                self.assertEqual(run.call_args_list[0].kwargs, {"initial": True, "check_only": True})
                self.assertEqual(run.call_count, 2 if proof == wizard.INITIAL_RESUME_READY else 1)
                if run.call_count == 2:
                    run.assert_called_with(self.config, self.state, initial=True)
        with patch.object(wizard, "resume_installation") as run:
            with self.assertRaises(wizard.Rejected):
                desktop.execute("resume", fields | {"resume_stage": "invalid"}, review)
            run.assert_not_called()

    def test_concurrent_window_reports_busy_directory_without_starting_a_second_check(self):
        with patch.object(wizard, "preflight") as preflight:
            with wizard.lock_directory(self.state):
                with self.assertRaises(wizard.Rejected) as rejected:
                    desktop.execute("preflight", self.fields)
                preflight.assert_not_called()
                self.assertIn("уже выполняется операция", wizard.failure_help(str(rejected.exception)))
            preflight.return_value = self.receipt
            desktop.execute("preflight", self.fields)
            preflight.assert_called_once()

    def test_default_storage_and_failed_probe(self):
        self.receipt["preflight"] = {"storageClasses": [], "storageClassUIDs": {"standard": "uid"}}
        with patch.object(wizard, "preflight", return_value=self.receipt):
            review = desktop.execute("preflight", self.fields)
        self.assertEqual(review.classes, ("standard",))
        with patch.object(wizard, "probe_storage", return_value={"status": "STORAGE_PROBE_FAILED"}):
            with self.assertRaisesRegex(wizard.Rejected, "STORAGE_PROBE_FAILED"):
                desktop.execute("probe-storage", self.fields, review, "standard")
        self.assertIn("SHA-256", wizard.failure_help("RENDER_DIGEST_MISMATCH"))

    def test_route_service_does_not_expose_status_payload_or_stale_success(self):
        import subprocess
        import provider_catalog_service as routes

        folder = self.state / ('provider-routes-' + wizard.checksum(b'fixture')[:16])
        folder.mkdir(mode=0o700)
        response = subprocess.CompletedProcess([], 0, stdout=b'active\n')
        with patch.object(routes, 'command', return_value=response) as control, patch.object(routes.time, 'time', return_value=500):
            self.assertIn('первой проверки', routes.service('routes-status', self.fields))
            status = folder / 'status.json'
            wizard.write_json(status, dict(step='PUBLISHED', updated=100))
            self.assertIn('свежего подтверждения нет', routes.service('routes-status', self.fields))
            wizard.write_json(status, dict(step='PUBLISHED', updated=499), replace=True)
            self.assertEqual(routes.service('routes-status', self.fields), routes.HELP['PUBLISHED'])
            wizard.write_json(status, dict(step='PRIVATE', updated=499), replace=True)
            self.assertNotIn('PRIVATE', routes.service('routes-status', self.fields))
            self.assertEqual(control.call_args.args[0], ['systemctl', '--user', 'is-active', routes.unit_name(folder, 'fixture')])
            status.chmod(0o644)
            with self.assertRaises(wizard.Rejected):
                routes.service('routes-status', self.fields)
            response.returncode = 1
            with self.assertRaisesRegex(wizard.Rejected, 'ROUTE_SERVICE_STOP_UNKNOWN'):
                routes.service('routes-stop', self.fields)
            self.assertTrue(status.is_file())

    def test_route_service_refuses_untrusted_context_before_execution(self):
        import provider_catalog_service as routes

        with patch.object(routes, 'command') as command:
            for action in routes.ACTIONS:
                with self.assertRaises(wizard.Rejected):
                    routes.service(action, dict(self.fields, context='../wrong'))
            command.assert_not_called()


class RestoreTargetsDesktopTest(unittest.TestCase):
    def run_hidden(self, loop):
        import os

        try:
            import tkinter as tk
            from tkinter import filedialog, messagebox, ttk
        except ImportError:
            self.skipTest("Tk is unavailable")
        original_init = tk.Tk.__init__

        def hidden(root, *args, **kwargs):
            try:
                original_init(root, *args, **kwargs)
            except tk.TclError as error:
                if 'display' in str(error):
                    self.skipTest("Tk display is unavailable")
                raise
            root.withdraw()

            def close():
                for callback in root.tk.call("after", "info"):
                    root.after_cancel(callback)
                root.destroy()

            self.addCleanup(close)

        def children(widget):
            for item in widget.winfo_children():
                yield item
                yield from children(item)

        previous = os.umask(0o077)
        self.addCleanup(os.umask, previous)
        with patch.object(tk.Tk, '__init__', hidden), patch.object(
                tk.Tk, 'mainloop', lambda root: loop(root, children, ttk, filedialog, messagebox)):
            desktop.main()

    def test_hidden_workload_resume_requires_preview_and_cancel_preserves_selection(self):
        import time

        proof = dict(stage="workloads-api", clusterUID="fixture", namespaceUID="fixture-ns", sourceSHA="b"*40,
                     previousSHA256="a"*64, renderSHA256="b"*64, inventorySHA256="c"*64, deployments=2)
        reviewed = desktop.Review(Path("/private"), "profile", "receipt", "Контекст  fixture", ())
        checked = desktop.replace(reviewed, workload=proof)

        def loop(root, children, ttk, filedialog, messagebox):
            root.update()
            tabs = next(item for item in children(root) if isinstance(item, ttk.Notebook))
            page = next(item for item in tabs.winfo_children() if tabs.tab(item, "text") == "Установка")
            stage = next(item for item in children(page) if isinstance(item, ttk.Combobox))
            buttons = {item.cget("text"): item for item in children(root) if isinstance(item, ttk.Button)}
            choose, check, resume = (buttons[desktop.ACTIONS[name]] for name in ("preflight", "resume-plan", "resume"))

            def click(button):
                self.assertNotIn("disabled", button.state())
                button.invoke()
                deadline = time.monotonic() + 4
                while "disabled" in choose.state() and time.monotonic() < deadline:
                    root.update()
                    time.sleep(0.01)
                self.assertNotIn("disabled", choose.state())

            self.assertIn("readonly", stage.state())
            stage.set(desktop.RESUME_STAGES["workloads-api"])
            with patch.object(desktop, "execute", side_effect=[reviewed, checked, "RESUMED_AND_READ_BACK"]) as execute:
                click(choose)
                self.assertIn("disabled", resume.state())
                click(check)
                self.assertEqual(execute.call_args.args[1]["resume_stage"], "workloads-api")
                with patch.object(messagebox, "askokcancel", side_effect=[False, True]) as confirm:
                    click(resume)
                    self.assertEqual(execute.call_count, 2)
                    self.assertEqual(confirm.call_args.kwargs["default"], "cancel")
                    for text in ("резервной копии", proof["previousSHA256"], proof["renderSHA256"], proof["inventorySHA256"]):
                        self.assertIn(text, confirm.call_args.args[1])
                    click(resume)
                self.assertEqual(execute.call_args.args[2], checked)
                self.assertIn("disabled", resume.state())
                stage.set(desktop.RESUME_STAGES["workloads"])
                self.assertIn("disabled", check.state())
                self.assertIn("disabled", resume.state())
                self.assertEqual(root.state(), "withdrawn")

        self.run_hidden(loop)

    def test_hidden_release_confirmation_readback_and_stale_selection(self):
        import time
        import test_portable_release_acquisition as fixtures

        fixture = fixtures.SignedFixture(self)
        fixture.sign_schema(20261214000100)

        def loop(root, children, ttk, filedialog, messagebox):
            root.update()
            tabs = next(item for item in children(root) if isinstance(item, ttk.Notebook))
            page = next(item for item in tabs.winfo_children() if tabs.tab(item, "text") == "Выпуск")
            tabs.select(page)
            root.update()
            entries = {item.grid_info()["row"]: item for item in children(page) if isinstance(item, ttk.Entry)}
            buttons = {item.cget("text"): item for item in children(page) if isinstance(item, ttk.Button)}
            preview, save, readback = (buttons[name] for name in desktop.releases.ACTIONS.values())
            steps = buttons["Переход к схеме мастера"]
            stage = buttons[desktop.releases.STAGE_TITLE]
            self.assertIn("disabled", stage.state())

            def click(button):
                self.assertNotIn("disabled", button.state())
                button.invoke()
                if "disabled" in preview.state():
                    self.assertIn("disabled", steps.state())
                deadline = time.monotonic() + 10
                while "disabled" in preview.state() and time.monotonic() < deadline:
                    root.update()
                    time.sleep(0.01)
                self.assertNotIn("disabled", preview.state())

            self.assertIn("disabled", steps.state())
            self.assertIn("disabled", save.state())
            entries[0].insert(0, fixtures.TAG)
            entries[1].insert(0, str(fixture.output))
            click(preview)
            self.assertTrue(any(isinstance(item, ttk.Label) and "Прямой переход запрещён" in item.cget("text")
                                for item in children(root)))
            with patch.object(messagebox, "showinfo") as popup:
                click(steps)
                message = popup.call_args.kwargs["detail"]
                self.assertIn("Число промежуточных выпусков — 11", popup.call_args.args[1])
                self.assertIn("Не включайте обслуживание", popup.call_args.args[1])
                for text in ("20261214000100", "20261222000700", "Переходов по каталогу · 12",
                             "125 → 127", "127 → 128", "128 → 129", "Пробное восстановление"):
                    self.assertIn(text, message)
            for row in (5, 6, 7):
                self.assertIn("readonly", entries[row].state())
            self.assertEqual(entries[6].get(), fixtures.publisher.SOURCE)
            self.assertEqual(entries[7].get(), fixture.example.lock_sha)
            expected = Path(entries[5].get())
            self.assertEqual(expected.parent, fixture.output)
            with patch.object(messagebox, "askokcancel", return_value=False) as confirm:
                click(save)
                self.assertEqual(confirm.call_args.kwargs["default"], "cancel")
                for value in (fixtures.TAG, str(expected), fixture.example.lock_sha):
                    self.assertIn(value, confirm.call_args.args[1])
            self.assertEqual(list(fixture.output.iterdir()), [])
            entries[2].insert(0, str(fixture.assets))
            self.assertEqual(entries[5].get(), "")
            self.assertIn("disabled", steps.state())
            self.assertIn("disabled", save.state())
            click(preview)
            with patch.object(messagebox, "askokcancel", return_value=True):
                click(save)
            self.assertTrue(expected.is_dir())
            snapshot = fixture.root / "installation-release.json"
            snapshot.write_text(fixtures.json.dumps(dict(profile="web-only", tag="v0.1.0-prealpha.6",
                                                         schemaHeads=fixtures.publisher.HEADS | {"control-plane": 20261214000100})))
            snapshot.chmod(0o600)
            with patch.object(filedialog, "askopenfilename", return_value=str(snapshot)), \
                    patch.object(messagebox, "askokcancel", side_effect=[False, True]) as confirm:
                click(stage)
                self.assertEqual(list(fixture.output.iterdir()), [expected])
                self.assertEqual(confirm.call_args.kwargs["default"], "cancel")
                self.assertIn(wizard.checksum(snapshot.read_bytes()), confirm.call_args.args[1])
                click(stage)
                folder = Path(entries[10].get())
                self.assertEqual(entries[11].get(), wizard.checksum((folder / "stage-receipt.json").read_bytes()))
                self.assertEqual((folder / "verified-lock.json").read_bytes(), fixture.example.lock_path.read_bytes())
            self.assertIn("disabled", save.state())
            entries[1].delete(0, "end")
            self.assertEqual(entries[11].get(), "")
            self.assertIn("disabled", stage.state())
            with patch.object(filedialog, "askdirectory", side_effect=["", str(expected), str(expected)]):
                click(readback)
                self.assertEqual(entries[5].get(), "")
                click(readback)
                self.assertEqual(entries[5].get(), str(expected))
                with patch.object(messagebox, "showinfo") as popup:
                    click(steps)
                    self.assertEqual(popup.call_args.kwargs["detail"], message)
                (expected / "release-manifest.sig").write_bytes(b"0" * 64)
                click(readback)
                self.assertEqual(entries[5].get(), "")
                self.assertIn("disabled", save.state())
                self.assertIn("disabled", steps.state())
                self.assertFalse(any(isinstance(item, ttk.Label) and "Прямой переход запрещён" in item.cget("text")
                                     for item in children(root)))
                self.assertEqual(entries[7].get(), "")
                self.assertTrue(any(isinstance(item, ttk.Label) and "не пройдена" in item.cget("text")
                                    for item in children(root)))

        self.run_hidden(loop)

    def test_hidden_tab_cancel_save_readback_and_invalidated_input(self):
        import time
        import test_portable_restore_targets as fixtures

        def loop(root, children, ttk, filedialog, messagebox):
            self.assertEqual(root.state(), 'withdrawn')
            root.update()
            tabs = next(item for item in children(root) if isinstance(item, ttk.Notebook))
            page = next(item for item in tabs.winfo_children() if tabs.tab(item, 'text') == 'Цели пробы')
            tabs.select(page)
            root.update()
            entries = {item.grid_info()['row']: item for item in children(page) if isinstance(item, ttk.Entry)}
            buttons = {item.cget('text'): item for item in children(page) if isinstance(item, ttk.Button)}
            save = buttons['Сохранить отчёт']
            verify = buttons['Проверить цели']
            digest = entries[8]

            def click(button):
                self.assertNotIn('disabled', button.state())
                button.invoke()
                deadline = time.monotonic() + 4
                while 'disabled' in verify.state() and time.monotonic() < deadline:
                    root.update()
                    time.sleep(0.01)
                self.assertNotIn('disabled', verify.state())

            self.assertIn('disabled', save.state())
            entries[1].insert(0, str(folder / 'targets.json'))
            click(verify)
            self.assertEqual(digest.get(), fixtures.DIGEST)
            self.assertIn('readonly', digest.state())
            for row, value in enumerate((str(folder / 'approval.json'), fixtures.BACKUP, 'trial', 'approval'), start=2):
                entries[row].insert(0, value)
            self.assertEqual(digest.get(), '')
            self.assertIn('disabled', save.state())
            click(verify)
            self.assertEqual(digest.get(), fixtures.DIGEST)
            with patch.object(filedialog, 'askdirectory', return_value=str(folder)), patch.object(
                    messagebox, 'askokcancel', side_effect=[False, True]):
                click(save)
                self.assertFalse(list(folder.glob('restore-check-*')))
                click(save)
            report, = folder.glob('restore-check-*/report.json')
            with patch.object(filedialog, 'askopenfilename', return_value=str(report)):
                click(buttons['Сверить отчёт'])
            self.assertEqual(digest.get(), fixtures.DIGEST)
            labels = [str(item.cget('text')) for item in children(root) if isinstance(item, ttk.Label)]
            self.assertTrue(any('Отчёт совпал' in label for label in labels))
            self.assertTrue(any('Восстановление не запускалось' in label for label in labels))
            entries[4].insert('end', '-wrong')
            self.assertTrue(any(isinstance(item, ttk.Label) and 'Проверьте выбранные файлы заново' in item.cget('text')
                                for item in children(root)))
            click(verify)
            self.assertEqual(digest.get(), '')
            self.assertIn('disabled', save.state())
            self.assertTrue(any(isinstance(item, ttk.Label) and 'Проверьте формат approval.json' in item.cget('text')
                                for item in children(root)))
            self.assertEqual(root.state(), 'withdrawn')

        with TemporaryDirectory() as work:
            folder = Path(work).resolve()
            fixtures.input_file(folder / 'targets.json', fixtures.specification())
            fixtures.input_file(folder / 'approval.json', dict(
                schemaVersion=1, backupId=fixtures.BACKUP, restoreId='trial', approvalId='approval',
                targetSetSha256=fixtures.DIGEST, expiresAt=fixtures.instant(300)))
            with patch.object(desktop.targets, 'fingerprint', return_value=fixtures.DIGEST), patch.object(
                    desktop.backup, 'execute', side_effect=AssertionError('unexpected restore')):
                self.run_hidden(loop)
