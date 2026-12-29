"""Адресные переходы мастера с синтетическим Kubernetes и изолированным каталогом оператора."""

from copy import deepcopy
import json
from pathlib import Path
import re
import sys
from unittest.mock import patch

import portable_release_steps as panel
import portable_operation as common
import test_portable_release_fixture as fixture
from test_portable_kubernetes import DesktopFixture


class ReleaseSteps(DesktopFixture):
    def setUp(self):
        super().setUp()
        self.kube = self.root / "kube"
        self.kube.touch(mode=0o600)
        self.kube.write_bytes(b"synthetic-material")
        self.plan = self.root / "plan.json"
        self.source = "a" * 40
        self.uid = "10000000-0000-4000-8000-000000000001"
        self.value = {"targets": [{"name": "control-plane", "requested": {"image": "test@sha256:" + "b" * 64}}],
                      "context": "k3d-kodex", "clusterUID": self.uid, "hidden": "do-not-show"}
        panel.wizard.write_json(self.plan, self.value)
        self.view = {"current-context": "k3d-kodex",
                     "contexts": [{"name": "k3d-kodex", "context": {"cluster": "fixture", "user": "reader"}}],
                     "clusters": [{"name": "fixture", "cluster": {"server": "https://synthetic.invalid"}}],
                     "users": [{"name": "reader", "user": {"token": "synthetic"}}]}
        self.fields = dict(context="k3d-kodex", kubeconfig=str(self.kube), directory=str(self.root),
                           plan=str(self.plan), mode=panel.MODES["apply"], tool=panel.TOOLS["stable-go-release"][0])
        for obj, name, effect in ((panel.wizard, "kubectl_bytes", lambda *_: json.dumps(self.view).encode()),
                                  (panel.wizard, "namespace_uid", lambda *_: self.uid), (panel, "invoke", self.invoke)):
            mock = patch.object(obj, name, side_effect=effect)
            mock.start()
            self.addCleanup(mock.stop)
        self.calls = []
        self.status = "PASS"
        self.reply = {}

    def invoke(self, argv, *_args, **kwargs):
        if argv[0] == "git":
            return self.source.encode() if argv[1] == "rev-parse" else b""
        self.calls.append(argv)
        self.assertEqual(argv[0], "node")
        self.assertNotIn(str(self.kube), argv)
        self.assertEqual(json.loads(Path(kwargs["kubeconfig"]).read_text()), self.view)
        self.assertNotIn("do-not-show", str(argv))
        if "--output" in argv:
            output = Path(argv[argv.index("--output") + 1])
            panel.wizard.write_json(output, self.value)
        if "--kubeconfig" in argv:
            panel.wizard.write_json(Path(argv[argv.index("--evidence") + 1]), self.value)
            self.link = Path(argv[argv.index("--kubeconfig") + 1])
            self.assertEqual(self.link.resolve(), Path(kwargs["kubeconfig"]))
            path = Path(argv[argv.index("--plan") + 1])
            self.assertNotEqual(path, self.plan)
            self.assertEqual(json.loads(path.read_text()), self.value)
            return b'{"results":[{"status":"PASS"}]}'
        return json.dumps({"status": self.status, **self.reply}).encode()

    def test_only_mutations_block_retries_and_route_readback_does_not_confirm_pull(self):
        window = panel.ReleasePanel.__new__(panel.ReleasePanel)
        for key, label in panel.MODES.items():
            message = window.apply_failure(dict(self.fields, mode=label))
            if key in panel.CHANGES:
                self.assertEqual(message, common.UNKNOWN)
            else:
                self.assertNotIn("заблокирован", message)
        data = dict(status="PASS", phase="HOST_ROUTE_ONLY", freshPull="NOT_RUN", nodes=2)
        for phase in ("apply", "readback"):
            def result(value):
                return panel.result("node-registry-host-route", phase, self.plan, json.dumps(value))
            self.assertIn("freshPull NOT_RUN", result(data))
            for invalid in (dict(nodes=0), dict(nodes=True), dict(phase="OTHER"), dict(freshPull="PASS")):
                with self.assertRaises(panel.wizard.Rejected):
                    result(data | invalid)

    def test_frontend_inspection_without_journal_is_read_only_and_revokes_review(self):
        dialog = panel.ReleasePanel(self.window(), self.fields["context"], str(self.kube))
        for key, value in self.fields.items():
            dialog.values[key].set(value)
        dialog.values["tool"].set(panel.TOOLS["stable-frontend-release"][0])
        dialog.values["mode"].set(panel.MODES["inspect"])
        dialog.values["journal"].set(str(self.root / "journal.jsonl"))
        journal = Path(dialog.fields()["journal"])
        journal.touch(mode=0o600)
        journal.write_text("{}")
        dialog.start("plan")
        self.idle(dialog)
        self.assertIsInstance(dialog.approved, panel.Review)
        self.assertTrue(dialog.clear_journal.winfo_manager())
        dialog.clear_journal.invoke()
        self.assertIsNone(dialog.approved)
        self.assertTrue(dialog.action_buttons["apply"].instate(("disabled",)))
        review = panel.execute("plan", dialog.fields())
        self.assertIn("Осмотр без журнала", review.details)
        self.assertEqual(journal.read_text(), "{}")
        for tool, mode in (("stable-frontend-release", "readback"), ("stable-frontend-release", "rollback"),
                           ("stable-admission-release", "inspect"), ("stable-registry-release", "inspect")):
            dialog.values["tool"].set(panel.TOOLS[tool][0])
            dialog.values["mode"].set(panel.MODES[mode])
            self.assertFalse(dialog.clear_journal.winfo_manager())
            with self.assertRaises(panel.wizard.Rejected):
                panel.execute("plan", dialog.fields())

    def test_frontend_observation_does_not_confirm_rollout_or_browser(self):
        def message(mode, **value):
            return panel.result("stable-frontend-release", mode, self.plan, json.dumps(value))

        for phase in ("SOURCE_UNCHANGED", "SOURCE_QUIESCED", "COMPILED", "COMPILED_QUIESCED"):
            self.assertIn("Завершение не подтверждено", message("inspect", phase=phase, complete=False, status="OBSERVED"))
            with self.assertRaises(panel.wizard.Rejected):
                message("inspect", phase=phase, complete=True, status="OBSERVED")
        with self.assertRaises(panel.wizard.Rejected):
            message("inspect", phase="private-diagnostic", complete=False, status="OBSERVED")
        for mode in ("apply", "readback", "rollback"):
            phase = "SOURCE_PROFILE_RESTORED" if mode == "rollback" else "COMPILED_FRONTEND_ROUTE_ONLY"
            self.assertIn("browser NOT_RUN", message(mode, phase=phase, browser="NOT_RUN", status="PASS"))
            with self.assertRaises(panel.wizard.Rejected):
                message(mode, phase=phase, browser="PASS", status="PASS")

    def test_closed_actions_use_only_flags_in_their_actual_executor(self):
        for tool, (_, modes, _) in panel.TOOLS.items():
            for mode in modes.split():
                with self.subTest(tool=tool, mode=mode):
                    fields = panel.fields_for(tool, mode)
                    params = {name: "value" for name in fields}
                    argv = panel.arguments(tool, mode, params, "k3d-kodex", self.plan, "b" * 64, self.source, "fixture")
                    source = Path(argv[1]).read_text()
                    if tool == "stable-public-helm":
                        source += (Path(argv[1]).parent / ("stable-system-helm-" +
                                   ("plan" if mode == "plan" else "release") + ".mjs")).read_text()
                    flags = [key for key in argv if key.startswith("--")]
                    self.assertLessEqual(set(flags), set(re.findall(r"--[a-z-]+", source)))
                    self.assertEqual(len(flags), len(set(flags)))
                    if mode in panel.CHANGES:
                        self.assertTrue("--approved-plan-sha" in flags or "--confirm" in flags)
        for args in (("x", "apply"), ("stable-go-release", "continue")):
            with self.assertRaises(panel.wizard.Rejected):
                panel.fields_for(*args)

    def test_real_js_fingerprint_and_safe_plan_summary(self):
        data = self.plan.read_bytes()
        digest, review = panel.plan_details(data)
        native = common.invoke(["node", "--input-type=module", "-e",
            'import { fingerprint } from "./tools/release/stable-inventory.mjs";'
            'import { readFileSync } from "node:fs"; console.log(fingerprint(JSON.parse(readFileSync(0))));'],
            15, payload=data)
        self.assertEqual(native.decode().strip(), digest)
        self.assertIn("control-plane", review)
        self.assertIn("b" * 64, review)
        self.assertNotIn("do-not-show", review)
        with self.assertRaises(panel.wizard.Rejected):
            panel.plan_details(json.dumps(dict(plan=self.value, planSHA256="0" * 64)))

    def test_apply_and_lost_ack_status_do_not_expose_stdout(self):
        review = panel.execute("plan", self.fields)
        self.assertIn(self.uid, review.details)
        self.assertNotIn("do-not-show", review.details)
        self.assertFalse(self.calls)
        report = panel.execute("apply", self.fields, review)
        self.assertIn("проверка шага прошла", report)
        self.assertIn(panel.fingerprint(self.value), self.calls[0])
        with patch.object(panel, "target", side_effect=AssertionError):
            self.assertIn("подтвердил завершение", panel.execute("status", self.fields))
        self.status = "UNKNOWN"
        for _ in range(2):
            with self.assertRaises(panel.wizard.Rejected):
                panel.execute("apply", self.fields, panel.execute("plan", self.fields))
        self.assertEqual(len(self.calls), 2)
        self.assertIn(common.UNKNOWN, panel.execute("status", self.fields))

    def scanner(self):
        self.fields.update(tool=panel.TOOLS["artifact-scanner-release"][0])
        deployment = fixture.application("scanner")["objects"]["deployment/control-plane"]
        before = deployment["spec"]
        before["replicas"] = 3
        before["strategy"]["rollingUpdate"]["maxSurge"] = 2
        data = {"clamd.conf": "do-not-show", "healthcheck.sh": "do-not-show"}
        digest = panel.fingerprint(data)
        name = "control-plane-antivirus-" + digest[:16]
        after = deepcopy(before)
        after["template"]["spec"]["volumes"][0]["configMap"]["name"] = name
        after["template"]["spec"]["volumes"][1]["emptyDir"]["sizeLimit"] = "2Gi"
        after["template"]["metadata"]["annotations"]["kodex.dev/artifact-scanner-configuration"] = digest
        self.value = dict(kind="ARTIFACT_SCANNER_RELEASE", version=1, context="k3d-kodex", clusterUID=self.uid,
                          source=dict(path=str(panel.wizard.ROOT), revision=self.source), deploymentUID=fixture.uid(3),
                          resourceVersion="101", beforeSpec=before, afterSpec=after,
                          previous=dict(name="previous-scanner", uid=fixture.uid(6)),
                          configMap=dict(kind="ConfigMap", metadata=dict(namespace="kodex-system", name=name),
                                         immutable=True, data=data))
        panel.wizard.write_json(self.plan, self.value, replace=True)
        self.reply = dict(planSHA256=panel.fingerprint(self.value), deploymentUID=fixture.uid(3),
                          configurationSHA256=digest, configMapUID=fixture.uid(7))

    def test_scanner_plan_scope_and_immutable_response(self):
        self.scanner()
        review = panel.execute("plan", self.fields)
        self.assertIn("Реплики · 3", review.details)
        self.assertNotIn("do-not-show", review.details)
        self.assertNotIn("Файл шага", review.details)
        with patch.object(panel, "target", side_effect=AssertionError), self.assertRaises(panel.wizard.Rejected):
            panel.execute("plan", self.fields | dict(context="another"))
        changed = deepcopy(self.value["afterSpec"])
        changed["template"]["spec"]["containers"][0]["image"] = "unreviewed"
        for update in (dict(kind="other"), dict(clusterUID=fixture.uid(999)), dict(afterSpec=changed),
                       dict(source=dict(path=str(panel.wizard.ROOT), revision="e"*40))):
            panel.wizard.write_json(self.plan, self.value | update, replace=True)
            with self.assertRaises(panel.wizard.Rejected):
                panel.execute("plan", self.fields)
        panel.wizard.write_json(self.plan, self.value, replace=True)
        self.assertFalse(self.calls)
        for change in (dict(deploymentUID=fixture.uid(9)), dict(configurationSHA256="d"*64),
                       dict(planSHA256="e"*64), dict(configMapUID="")):
            with self.assertRaises(panel.wizard.Rejected):
                panel.scanner_response("apply", self.value, json.dumps(self.reply | change | dict(status="PASS")))
        for replicas, surge, unavailable in ((1, 1, 0), (17, 1, 0), (3, 0, 0), (3, True, 0), (3, 1, False), (3, 1, 1)):
            plan = deepcopy(self.value)
            for key in ("beforeSpec", "afterSpec"):
                plan[key]["replicas"] = replicas
                plan[key]["strategy"]["rollingUpdate"].update(maxSurge=surge, maxUnavailable=unavailable)
            with self.assertRaises(panel.wizard.Rejected):
                panel.scanner_details(plan)

    def test_scanner_prepared_is_not_complete_and_another_actor_may_finish(self):
        self.scanner()
        original = panel.execute("plan", self.fields)
        self.status = "UNKNOWN"
        with self.assertRaises(panel.wizard.Rejected):
            panel.execute("apply", self.fields, original)
        readback = self.fields | dict(mode=panel.MODES["readback"])
        self.status = "PREPARED"
        self.assertIn("PREPARED", panel.execute("apply", readback, panel.execute("plan", readback)))
        self.assertIn("Продолжение", panel.execute("status", self.fields))
        with self.assertRaises(panel.wizard.Rejected):
            panel.execute("apply", self.fields, original)
        self.status = "PASS"
        self.reply["configMapUID"] = fixture.uid(999)
        with self.assertRaises(panel.wizard.Rejected):
            panel.execute("apply", readback, panel.execute("plan", readback))
        self.assertIn("Продолжение", panel.execute("status", self.fields))
        self.reply["configMapUID"] = fixture.uid(7)
        self.assertIn("прошла", panel.execute("apply", readback, panel.execute("plan", readback)))
        self.assertIn("подтвердил", panel.execute("status", self.fields))
        self.assertIn("Повторный запуск", panel.execute("apply", self.fields, panel.execute("plan", self.fields)))
        self.assertEqual([cmd[2] for cmd in self.calls], ["apply", "readback", "readback", "readback"])
        for cmd in self.calls[-2:]:
            self.assertEqual(cmd[-2:], ["--prepared-configmap-uid", fixture.uid(7)])

    def test_running_scanner_needs_independent_readback(self):
        self.scanner()
        self.status = "RUNNING"
        self.assertIsInstance(panel.execute("apply", self.fields, panel.execute("plan", self.fields)), common.Pending)
        self.assertIn("Дождитесь", panel.execute("status", self.fields))
        with self.assertRaises(panel.wizard.Rejected):
            panel.execute("apply", self.fields, panel.execute("plan", self.fields))
        self.status = "PASS"
        self.fields.update(mode=panel.MODES["readback"])
        self.assertIn("проверка шага прошла", panel.execute("apply", self.fields, panel.execute("plan", self.fields)))
        self.fields.update(mode=panel.MODES["apply"])
        self.assertIn("подтвердил", panel.execute("status", self.fields))
        self.assertIn("Повторный запуск", panel.execute("apply", self.fields, panel.execute("plan", self.fields)))
        self.assertEqual([argv[2] for argv in self.calls], ["apply", "readback"])

    def test_portable_release_passes_only_pinned_config_and_plan(self):
        self.fields.update(tool=panel.TOOLS["scoped-release"][0], profile="Переносимый Control Center")
        panel.execute("apply", self.fields, panel.execute("plan", self.fields))
        self.assertFalse(self.link.is_symlink())
        self.assertIn("portable-pwa", self.calls[0])

    def test_external_connection_rejected_before_first_namespace_read(self):
        for section, key in (("cluster", "proxy-url"), ("cluster", "certificate-authority"),
                             ("user", "client-key"), ("user", "client-certificate"), ("user", "tokenFile"),
                             ("user", "exec"), ("user", "auth-provider"), ("user", "as"), ("user", "as-groups")):
            with self.subTest(key=key), patch.object(panel.wizard, "namespace_uid") as uid:
                row = self.view[section+"s"][0][section]
                with patch.dict(row, {key: "synthetic"}), self.assertRaises(panel.wizard.Rejected):
                    panel.execute("plan", self.fields)
                uid.assert_not_called()
        self.view["users"][0]["user"] = {"client-key-data": "fixture", "client-certificate-data": "fixture"}
        with panel.target(self.fields):
            pass

    def test_changed_cluster_executor_material_or_plan_block_effect(self):
        for key in ("source", "uid", "kube", "plan"):
            with self.subTest(key=key):
                review = panel.execute("plan", self.fields)
                if key == "source":
                    self.source = "c" * 40
                elif key == "uid":
                    self.uid = "10000000-0000-4000-8000-000000000002"
                elif key == "kube":
                    self.kube.write_bytes(b"synthetic-new")
                else:
                    panel.wizard.write_json(self.plan, {}, replace=True)
                with self.assertRaises(panel.wizard.Rejected):
                    panel.execute("apply", self.fields, review)
        self.assertFalse(self.calls)
        self.view["users"][0]["user"]["exec"] = {}
        with self.assertRaises(panel.wizard.Rejected):
            panel.execute("plan", self.fields)
        for name, value in (("targets", "control-plane,--other"), ("physical-host", "x/y"), ("incident", "-9")):
            with self.assertRaises(panel.wizard.Rejected):
                panel.normalized(name, value)

    def test_pending_scope_ignores_changed_output_name_but_separates_cluster_and_plan(self):
        def execute():
            return panel.execute("apply", self.fields, panel.execute("plan", self.fields))

        self.status = "RUNNING"
        self.assertIsInstance(execute(), common.Pending)
        with self.assertRaises(panel.wizard.Rejected):
            execute()
        self.status = "PASS"
        panel.wizard.write_json(self.plan, dict(self.value, revision="b"*40), replace=True)
        self.assertIn("проверка шага", execute())
        panel.wizard.write_json(self.plan, self.value, replace=True)
        original = self.uid
        self.uid = "30000000-0000-4000-8000-000000000003"
        self.assertIn("проверка шага", execute())
        self.uid = original
        self.assertIn("Дождитесь", panel.execute("status", self.fields))
        self.fields.update(mode=panel.MODES["readback"])
        self.status = "OBSERVED"
        execute()
        self.fields.update(mode=panel.MODES["apply"])
        self.assertIn("Дождитесь", panel.execute("status", self.fields))

    def test_successful_restart_keeps_original_receipt_for_same_plan(self):
        self.fields.update(tool=panel.TOOLS["application-restart"][0])
        first = dict(schema="kodex.application-restart/v1", restartID="40000000-0000-4000-8000-000000000004",
                     context="k3d-kodex", clusterUID=self.uid,
                     target=dict(name="control-plane", uid="50000000-0000-4000-8000-000000000005"))
        panel.wizard.write_json(self.plan, first, replace=True)

        def apply():
            return panel.execute("apply", self.fields, panel.execute("plan", self.fields))

        self.assertIn("проверка шага", apply())
        receipt = panel.execute("status", self.fields)
        self.assertIn("подтвердил завершение", receipt)
        previous = {path: path.read_bytes() for path in self.root.glob("application-restart-*")}
        copy = self.root / "same-plan.json"
        panel.wizard.write_json(copy, first)
        self.fields.update(plan=str(copy))
        self.assertIn("Повторный запуск не выполнялся", apply())
        self.assertEqual(len(self.calls), 1)
        self.assertEqual(panel.execute("status", self.fields), receipt)
        self.assertEqual({path: path.read_bytes() for path in self.root.glob("application-restart-*")}, previous)

        panel.wizard.write_json(copy, dict(first, restartID="60000000-0000-4000-8000-000000000006"), replace=True)
        self.assertIn("проверка шага", apply())
        self.assertEqual(len(self.calls), 2)
        self.fields.update(plan=str(self.plan))
        self.assertEqual(panel.execute("status", self.fields), receipt)

    def test_application_restart_exact_no_intent_exit_two_and_lost_ack(self):
        restart_id = "40000000-0000-4000-8000-000000000004"
        deployment_uid = "50000000-0000-4000-8000-000000000005"
        plan = dict(schema="kodex.application-restart/v1", restartID=restart_id, context="k3d-kodex",
                    clusterUID=self.uid, target=dict(name="control-plane", uid=deployment_uid))
        panel.wizard.write_json(self.plan, plan, replace=True)
        self.fields.update(tool=panel.TOOLS["application-restart"][0])
        calls = []

        def run(argv, *args, **kwargs):
            if argv[0] == "git":
                return self.invoke(argv, *args, **kwargs)
            calls.append(argv[2])
            path = argv[argv.index("--evidence")+1]
            if argv[2] == "apply":
                self.fields.update(evidence=path)
                panel.wizard.write_json(Path(path), {"type":"HEADER"})
                if calls.count("apply") == 1:
                    raise panel.wizard.Rejected("UNKNOWN")
            result = dict(status=self.status, planSHA256=panel.fingerprint(plan), restartID=restart_id)
            output = Path(argv[argv.index("--output")+1])
            panel.wizard.write_json(output, dict(result, schema="kodex.application-restart-receipt/v1"))
            # Настоящий процесс возвращает тот же код, что application-restart.mjs.
            return common.invoke([sys.executable, "-c", "import sys;print(sys.argv[1]);sys.exit(int(sys.argv[2]))",
                                  json.dumps(result), "0" if self.status == "PASS" else "2"], 15,
                                 accept_status=kwargs.get("accept_status"))

        def attempt(mode):
            self.fields.update(mode=panel.MODES[mode])
            review = panel.execute("plan", self.fields)
            self.assertIn("control-plane", review.details)
            self.assertIn(deployment_uid, review.details)
            return panel.execute("apply", self.fields, review)

        with patch.object(panel, "invoke", side_effect=run):
            with self.assertRaises(panel.wizard.Rejected):
                attempt("apply")
            self.status = "NOT_CURRENT"
            self.assertIn("NOT_CURRENT", attempt("readback"))
            with self.assertRaises(panel.wizard.Rejected):
                attempt("apply")
            self.status = "NOT_STARTED"
            exact = self.fields["evidence"]
            self.fields["evidence"] = str(self.plan)
            self.assertNotIn("не начиналось", attempt("readback"))
            with self.assertRaises(panel.wizard.Rejected):
                attempt("apply")
            self.fields["evidence"] = exact
            self.assertIn("не начиналось", attempt("readback"))
            self.fields["mode"] = panel.MODES["apply"]
            self.assertIn("отсутствие действия", panel.execute("status", self.fields))
            self.status = "PASS"
            self.assertIn("проверка шага", attempt("apply"))
        self.assertEqual(calls, ["apply", "readback", "readback", "readback", "apply"])

    def test_nonzero_unknown_and_fake_pass_never_enter_result_projection(self):
        for status in ("UNKNOWN", "PASS"):
            with self.assertRaises(panel.wizard.Rejected):
                common.invoke([sys.executable, "-c", "import sys;print(sys.argv[1]);sys.exit(2)",
                               json.dumps(dict(status=status))], 5, accept_status={2:("NOT_STARTED","NOT_CURRENT")})

    def test_hot_go_only_confirms_spec(self):
        data = dict(status="PASS", phase="SPEC_ONLY", servingRuntime="NOT_RUN")
        for mode in ("readback", "apply"):
            message = panel.result("restore-hot-go", mode, self.plan, json.dumps(data))
            self.assertIn("SPEC_ONLY", message)
            self.assertIn("servingRuntime NOT_RUN", message)
            with self.assertRaises(panel.wizard.Rejected):
                panel.result("restore-hot-go", mode, self.plan, json.dumps(dict(data,phase="UNKNOWN")))

    def test_gui_cancel_and_revision_change_reset_approval(self):
        dialog = panel.ReleasePanel(self.window(), self.fields["context"], str(self.kube))
        for key, value in self.fields.items():
            dialog.values[key].set(value)
        dialog.start("plan")
        self.idle(dialog)
        self.assertIsInstance(dialog.approved, panel.Review)
        with patch("tkinter.messagebox.askokcancel", return_value=False):
            dialog.start("apply")
        self.assertFalse(self.calls)
        dialog.values["tool"].set(panel.TOOLS["stable-public-identity-plan"][0])
        self.assertEqual(dialog.fields()["mode"], panel.MODES["plan"])
        self.assertTrue(dialog.action_buttons["apply"].instate(("disabled",)))
        self.assertIsNone(dialog.approved)
        dialog.start("plan")
        self.idle(dialog)
        with patch("tkinter.messagebox.askokcancel", return_value=True):
            dialog.start("apply")
            self.idle(dialog)
        self.assertIn("План сохранён", dialog.status.get())
        self.assertEqual(len(self.calls), 1)
