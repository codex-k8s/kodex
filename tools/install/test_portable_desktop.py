"""Операторский мастер до запуска Control Center использует проверки существующей поставки."""

import os
from pathlib import Path
from tempfile import TemporaryDirectory
import unittest
from unittest.mock import patch

import portable_desktop as desktop
import portable_wizard as wizard
from test_portable_gui import NetworkTools


class DesktopTest(unittest.TestCase):
    def test_base_desktop_without_kubernetes_panel(self):
        import subprocess
        import sys
        # Панель передачи ключей не входит в изолированное окружение каталога резервных копий.
        subprocess.run([sys.executable, "-B", "-c",
                        "import sys; sys.modules['portable_kubernetes'] = None; import portable_desktop"],
                       cwd=Path(__file__).parent, check=True, timeout=15)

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

    def test_readback_of_interrupted_upgrade_pins_scope_and_never_reapplies(self):
        attempt = self.state / "attempt"
        attempt.mkdir(mode=0o700)
        render = attempt / "candidate-render.yaml"
        render.touch(mode=0o600)
        render.write_bytes(b"fixture")
        fields = self.fields | dict(render=str(render), render_sha256=wizard.checksum(b"fixture"),
                                    clusterUID="11111111-1111-1111-1111-111111111111",
                                    namespaceUID="22222222-2222-2222-2222-222222222222")
        target = {key: fields[key] for key in ("clusterUID", "namespaceUID")}
        target["hasInstallation"] = True
        receipt = {"status": "PARKED_QUEUE_VERIFIED", "parkedRoots": 2}
        with patch.object(wizard, "plan", return_value=self.candidate), patch.object(
                wizard, "target_state", return_value=target), patch.object(wizard, "installer", return_value=receipt) as run:
            review = desktop.execute("plan", fields)
            with self.assertRaises(wizard.Rejected):
                desktop.execute("upgrade-readback", fields)
            for changed in (dict(clusterUID=""), dict(namespaceUID=fields["clusterUID"]), dict(render="/wrong")):
                with self.assertRaises(wizard.Rejected):
                    desktop.execute("upgrade-readback", fields | changed, review)
            run.assert_not_called()
            self.assertEqual(desktop.execute("upgrade-readback", fields, review), receipt)
            args = wizard.installation_command(*run.call_args.args, **run.call_args.kwargs)
            for key, value in (("--mode", "readback"), ("--readback-upgrade-from", str(attempt)),
                               ("--expected-cluster-uid", fields["clusterUID"]),
                               ("--expected-installation-namespace", fields["namespaceUID"]),
                               ("--render-sha256", fields["render_sha256"])):
                self.assertEqual(args[args.index(key)+1], value)
            self.assertNotIn("--render", args)
            self.assertNotIn("--preimage-directory", args)
            render.write_bytes(b"changed")
            with self.assertRaises(wizard.Rejected):
                desktop.execute("upgrade-readback", fields, review)
            run.assert_called_once()

    def test_queue_upgrade_binds_approval_to_observation_and_never_retries(self):
        from contextlib import nullcontext
        from test_installation_parked_queue import SCOPE, SCHEMA_HEAD, INITIAL_ROW
        from portable_queue_upgrade import completion, parked
        inputs = self.state / "evidence"
        inputs.mkdir(mode=0o700)
        render = inputs / "render.yaml"
        render.touch(mode=0o600)
        digest = wizard.checksum(b"")
        fields = self.fields | dict(render=str(render), render_sha256=digest, clusterUID=SCOPE["cluster_uid"],
                                    namespaceUID=SCOPE["namespace_uid"], maintenance_version=6,
                                    completion_path=str(inputs / "receipt.json"), completion_digest="e"*64)
        candidate = self.candidate | dict(schemaHeads={"control-plane": SCHEMA_HEAD}, renderSHA256=digest)
        target = dict(hasInstallation=True, clusterUID=fields["clusterUID"], namespaceUID=fields["namespaceUID"],
                      kubeconfigSHA256="d"*64)
        proof = SCOPE | dict(origin="SAME_SCHEMA_IMAGE_UPGRADE", evidence={"prepared_render_sha256": digest})
        snapshot = SCOPE | dict(observation=INITIAL_ROW, schema=parked.SCHEMA, context="fixture", queueSQLSHA256="b"*64)
        with patch.object(wizard, "plan", return_value=candidate), patch.object(
                wizard, "target_state", return_value=target), patch.object(
                wizard, "sealed_connection", side_effect=lambda config: nullcontext((config, {"kubeconfigSHA256":"d"*64}))), patch.object(
                completion, "load", return_value=proof), patch.object(parked, "State"), patch.object(
                parked, "observe", side_effect=lambda *_: snapshot.copy()), patch.object(
                wizard, "installer", side_effect=wizard.Rejected("QUEUE_UPGRADE_FAILED")) as run:
            review = desktop.execute("plan", fields)
            with self.assertRaises(wizard.Rejected):
                desktop.execute("queue-upgrade", fields, review)
            for changed in (dict(origin="FORWARD_MIGRATION_UPGRADE"), dict(namespace_uid=fields["clusterUID"]),
                            dict(evidence={"prepared_render_sha256": "a"*64})):
                with self.subTest(changed=changed), patch.object(completion, "load", return_value=proof | changed), \
                        self.assertRaisesRegex(wizard.Rejected, "UPGRADE_EVIDENCE_REQUIRED"):
                    desktop.execute("queue-plan", fields, review)
            prepared = desktop.execute("queue-plan", fields, review)
            self.assertIn("Ожидающих работ  1", prepared.details())
            self.assertEqual(prepared.upgrade.queue_digest, wizard.checksum(prepared.upgrade.queue.read_bytes()))
            with self.assertRaisesRegex(wizard.Rejected, "UPGRADE_ATTEMPT_EXISTS"):
                desktop.execute("queue-plan", fields, review)
            snapshot["observation"] = INITIAL_ROW | {"parkedRoots": 2}
            with self.assertRaisesRegex(wizard.Rejected, "UPGRADE_QUEUE_CHANGED"):
                desktop.execute("queue-upgrade", fields, prepared)
            run.assert_not_called()
            snapshot["observation"] = INITIAL_ROW
            with self.assertRaisesRegex(wizard.Rejected, "QUEUE_UPGRADE_FAILED"):
                desktop.execute("queue-upgrade", fields, prepared)
            attempt = self.state / "queue-upgrade"
            self.assertTrue((attempt / "intent.json").is_file())
            self.assertFalse((attempt / "verified.json").exists())
            with self.assertRaisesRegex(wizard.Rejected, "UPGRADE_ATTEMPT_EXISTS"):
                desktop.execute("queue-upgrade", fields, prepared)
            run.assert_called_once()

    def test_upgrade_requires_positive_final_queue_proof(self):
        import json
        import sys
        for response, ok in ((None, False), (True, False), (-1, False), (0, True), (2, True)):
            proof = json.dumps(dict(status="PARKED_QUEUE_VERIFIED", parkedRoots=response))
            with patch.object(wizard, "installation_command", return_value=[sys.executable, "-c", f"print({proof!r})"]):
                if ok:
                    result = wizard.invoke_installer(self.config, "upgrade-readback", self.state, target={})
                    self.assertEqual(result["parkedRoots"], response)
                else:
                    with self.assertRaisesRegex(wizard.Rejected, "UPGRADE_READBACK_FAILED"):
                        wizard.invoke_installer(self.config, "upgrade-readback", self.state, target={})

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
        token = 'a' * 32
        source = 'b' * 40
        response = subprocess.CompletedProcess([], 0, stdout=(
            'LoadState=loaded\nActiveState=active\nInvocationID=' + token + '\n').encode())
        def reply(args):
            if args[0] == 'git':
                return subprocess.CompletedProcess(args, 0, stdout=source.encode())
            return response

        with patch.object(routes, 'command', side_effect=reply) as control, patch.object(
            routes.time, 'time', return_value=500
        ), patch('provider_catalog_rollout.source_identity', return_value=source):
            self.assertIn('первой проверки', routes.service('routes-status', self.fields))
            status = folder / 'status.json'
            record = dict(step='PUBLISHED', updated=499, invocation=token, source=source)
            wizard.write_json(status, record)
            self.assertEqual(routes.service('routes-status', self.fields), routes.HELP['PUBLISHED'])
            for change in (dict(updated=100), dict(updated=501), dict(updated=True), dict(invocation='c'*32),
                           dict(source='c'*40), dict(invocation=None), dict(updated='PRIVATE')):
                wizard.write_json(status, record | change, replace=True)
                self.assertIn('свежего подтверждения нет', routes.service('routes-status', self.fields))
            wizard.write_json(status, record | dict(step='PRIVATE'), replace=True)
            self.assertNotIn('PRIVATE', routes.service('routes-status', self.fields))
            self.assertIn('--property=InvocationID', control.call_args.args[0])
            self.assertEqual(control.call_args.args[0][-1], routes.unit_name(folder, 'fixture'))
            wizard.write_json(status, record, replace=True)
            changed = subprocess.CompletedProcess([], 0, stdout=response.stdout.replace(token.encode(), b'c'*32))
            with patch.object(routes, 'command', side_effect=[response, reply(['git']), changed]):
                with self.assertRaisesRegex(wizard.Rejected, 'ROUTE_SERVICE_UNAVAILABLE'):
                    routes.service('routes-status', self.fields)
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
    @unittest.skipUnless(os.environ.get("DISPLAY"), "Xvfb required")
    def test_equivalence_restores_umask(self):
        previous = os.umask(0o077)
        self.addCleanup(os.umask, previous)
        with TemporaryDirectory() as directory:
            root = Path(directory)
            for mask, failure in ((0o022, False), (0o077, False), (0o027, True)):
                with self.subTest(mask=oct(mask), failure=failure):
                    def exercise(*_):
                        private = root / str(mask)
                        private.touch()
                        self.assertEqual(private.stat().st_mode & 0o777, 0o600)
                        if failure:
                            raise RuntimeError("Synthetic GUI failure")

                    os.umask(mask)
                    if failure:
                        with self.assertRaisesRegex(RuntimeError, "Synthetic GUI failure"):
                            NetworkTools.in_desktop(self, exercise)
                    else:
                        NetworkTools.in_desktop(self, exercise)
                    self.assertEqual(os.umask(0o077), mask)
                    self.assertEqual(root.stat().st_mode & 0o777, 0o700)

    def run_hidden(self, loop):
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

    def test_notebook_reserves_each_page_height_including_initial_tab(self):
        def loop(root, children, ttk, filedialog, messagebox):
            tabs = next(item for item in children(root) if isinstance(item, ttk.Notebook))
            root.update()
            for page in tabs.winfo_children():
                tabs.select(page)
                root.update()
                self.assertGreater(page.winfo_reqheight(), 1)
                self.assertEqual(int(tabs.cget("height")), page.winfo_reqheight(), tabs.tab(page, "text"))

        self.run_hidden(loop)

    def test_operator_diagnostics_use_current_target_and_only_the_selected_panel(self):
        def loop(root, children, ttk, filedialog, messagebox):
            tabs = next(item for item in children(root) if isinstance(item, ttk.Notebook))
            pages = {tabs.tab(item, "text"): item for item in tabs.winfo_children()}
            entries = {item.grid_info()["row"]: item for item in pages["Установка"].winfo_children()
                       if isinstance(item, ttk.Entry)}
            for row, value in ((3, "k3d-kodex"), (4, "/private/config")):
                entries[row].delete(0, "end")
                entries[row].insert(0, value)
            page = pages["Доступность"]
            tabs.select(page)
            root.update()
            buttons = {item.cget("text"): item for item in children(page) if isinstance(item, ttk.Button)}
            with patch("portable_session_watch.SessionWatchPanel") as archive, patch(
                    "portable_image_evidence.ImageEvidencePanel") as scanner:
                buttons["Проверить архив сессии…"].invoke()
                archive.assert_called_once_with(root, "k3d-kodex", "/private/config")
                scanner.assert_not_called()
                entries[3].delete(0, "end")
                entries[3].insert(0, "unrelated")
                buttons["Сверить отчёт сканера…"].invoke()
                scanner.assert_called_once_with(root, "unrelated", "/private/config")
                archive.assert_called_once()

        self.run_hidden(loop)

    def test_local_deployment_editor_validates_before_comparison(self):
        import time
        import tkinter as tk

        def loop(root, children, ttk, filedialog, messagebox):
            root.update()
            launch = next(item for item in children(root) if isinstance(item, ttk.Button)
                          and item.cget("text") == "Профиль развёртывания…")
            launch.invoke()
            window = next(item for item in root.winfo_children() if isinstance(item, tk.Toplevel))
            window.withdraw()
            controls = {item.cget('text'): item for item in children(window) if isinstance(item, ttk.Button)}
            save = controls["Сохранить комплект…"]
            self.assertIn("disabled", save.state())
            check = controls["Проверить профиль"]
            check.invoke()
            deadline = time.monotonic() + 3
            while "disabled" in check.state() and time.monotonic() < deadline:
                root.update()
                time.sleep(0.01)
            outputs = [item.get("1.0", "end") for item in children(window) if isinstance(item, tk.Text)]
            self.assertTrue(any("SHA-256 профиля" in text for text in outputs))
            self.assertIn("disabled", save.state())
            window.destroy()

        self.run_hidden(loop)

    def test_hidden_upgrade_requires_fresh_plan_and_default_cancel(self):
        import time
        from tkinter import simpledialog

        def loop(root, children, ttk, filedialog, messagebox):
            root.update()
            controls = {item.cget("text"): item for item in children(root) if isinstance(item, ttk.Button)}
            plan, check, apply = [controls[desktop.ACTIONS[k]] for k in ("plan", "queue-plan", "queue-upgrade")]
            self.assertIn("disabled", apply.state())

            def click(button):
                button.invoke()
                deadline = time.monotonic() + 4
                while "disabled" in plan.state() and time.monotonic() < deadline:
                    root.update()
                    time.sleep(0.01)
                self.assertNotIn("disabled", plan.state())

            review = desktop.Review(Path("/private"), "", "", "Контекст  fixture", ())
            ids = ["11111111-1111-1111-1111-111111111111", "22222222-2222-2222-2222-222222222222"]
            proof = desktop.queue_upgrade.Approval(*ids, 6, Path("/private/proof"), "a"*64, Path("/private/queue"),
                                                   "b"*64, 2, (), "c"*64)
            prepared = desktop.replace(review, upgrade=proof)
            with patch.object(desktop, "execute", side_effect=[review, prepared, {"parkedRoots": 2}]) as execute, \
                    patch.object(simpledialog, "askstring", side_effect=[*ids, proof.digest]), \
                    patch.object(simpledialog, "askinteger", return_value=6), \
                    patch.object(filedialog, "askopenfilename", return_value=str(proof.receipt)), \
                    patch.object(messagebox, "askokcancel", side_effect=[True, False, True]) as confirm:
                click(plan)
                self.assertIn("disabled", apply.state())
                click(check)
                self.assertNotIn("disabled", apply.state())
                click(apply)
                self.assertEqual(execute.call_count, 2)
                self.assertEqual(confirm.call_args.kwargs["default"], "cancel")
                self.assertIn(proof.queue_digest, confirm.call_args.args[1])
                click(apply)
                self.assertEqual(execute.call_args.args[0], "queue-upgrade")
                self.assertEqual(execute.call_args.args[2], prepared)
                self.assertIn("disabled", apply.state())
        self.run_hidden(loop)

    def test_hidden_upgrade_readback_waits_for_plan_and_exact_confirmation(self):
        import time
        from tkinter import simpledialog

        def loop(root, children, ttk, filedialog, messagebox):
            root.update()
            controls = {item.cget("text"): item for item in children(root) if isinstance(item, ttk.Button)}
            plan = controls[desktop.ACTIONS["plan"]]
            check = controls[desktop.ACTIONS["upgrade-readback"]]
            self.assertIn("disabled", check.state())
            def click(button):
                button.invoke()
                deadline = time.monotonic() + 4
                while "disabled" in plan.state() and time.monotonic() < deadline:
                    root.update()
                    time.sleep(0.01)
                self.assertNotIn("disabled", plan.state())
            review = desktop.Review(Path("/private"), "", "", "Контекст  fixture", ())
            ids = ["11111111-1111-1111-1111-111111111111", "22222222-2222-2222-2222-222222222222"]
            with patch.object(desktop, "execute", side_effect=[review, {"parkedRoots": 1}]) as execute, patch.object(
                    simpledialog, "askstring", side_effect=[None, "invalid", *ids, *ids]), patch.object(
                    messagebox, "askokcancel", side_effect=[False, True]) as confirm:
                click(plan)
                self.assertNotIn("disabled", check.state())
                for _ in range(3):
                    click(check)
                    execute.assert_called_once()
                self.assertEqual(confirm.call_args.kwargs["default"], "cancel")
                for uid in ids:
                    self.assertIn(uid, confirm.call_args.args[1])
                click(check)
                self.assertEqual(execute.call_count, 2)
                self.assertEqual(execute.call_args.args[0], "upgrade-readback")
                self.assertEqual(execute.call_args.args[1]["namespaceUID"], ids[1])
                self.assertEqual(root.state(), "withdrawn")
        self.run_hidden(loop)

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
            confirmed = dict(status="RESUMED_AND_READ_BACK", receipt=wizard.READBACK_FILENAME, imageCount=9,
                             schemaHeads={"control-plane": 5}, sourceSHA=proof["sourceSHA"],
                             renderSHA256=proof["renderSHA256"], releaseLockSHA256="d"*64)
            with patch.object(desktop, "execute", side_effect=[reviewed, checked, confirmed]) as execute:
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
                self.assertTrue(execute.call_args.kwargs["include_result"])
                labels = "\n".join(item.cget("text") for item in children(root) if isinstance(item, ttk.Label))
                for text in (proof["renderSHA256"], confirmed["releaseLockSHA256"], "control-plane=5", wizard.READBACK_FILENAME):
                    self.assertIn(text, labels)
                self.assertNotIn(proof["previousSHA256"], labels)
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
                self.assertIn("Число промежуточных выпусков — 15", popup.call_args.args[1])
                self.assertIn("Не включайте обслуживание", popup.call_args.args[1])
                for text in ("20261214000100", "20261230000400", "Переходов по каталогу · 16",
                             "125 → 127", "127 → 128", "128 → 129", "129 → 130", "Пробное восстановление"):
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
