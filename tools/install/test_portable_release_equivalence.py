"""Пары выпусков с настоящими исполнителями, без доступа к Docker, кластеру и сети."""

from copy import deepcopy
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import time
import unittest
from unittest.mock import patch

import portable_release_steps as panel
import test_portable_release_fixture as fixture
import test_portable_release_web as web
from test_portable_observations_equivalence import BASE, CONFIG, CONTEXT, ObservationSandbox

CLIENT = '''#!/usr/bin/python3 -BIS
import sys
sys.path.insert(0, "/src/tools/install")
import test_portable_release_fixture as fixture
try:
    fixture.main()
except Exception:
    (fixture.ROOT / "unexpected").touch()
    sys.exit(2)
'''
SCANNER = "deploy/k8s/base/control-plane/skill-scanner/"
TOOLS = {"frontend": "stable-frontend-release", "public": "stable-public-identity-plan",
         "registry": "node-registry-host-route", "scanner": "artifact-scanner-release", "restart": "application-restart"}


@unittest.skipUnless(os.environ.get("DISPLAY"), "Xvfb required")
class ReleaseEquivalence(ObservationSandbox, unittest.TestCase):
    actions = panel.ACTIONS

    def isolated(self, case):
        case_name = case.removesuffix("-lost")
        mounts = ["--symlink", "/usr/bin/cat", BASE / "cat", "--symlink", BASE / "kubectl", BASE / "docker"]
        files = [SCANNER + name for name in ("clamd.conf", "healthcheck.sh")] if case_name == "scanner" else []
        if case in ("frontend", "public"):
            files = [web.DIRECTORY / name for name in web.FILES]
            if case == "frontend":
                mounts += ["--ro-bind", shutil.which("yq"), BASE / "yq"]
            else:
                files.append(web.IDENTITY)
        for name in files:
            mounts += ["--ro-bind", panel.wizard.ROOT / name, Path("/src") / name]
        self.sandbox(__file__, case, CLIENT, mounts)

    def test_restart(self):
        self.isolated("restart")

    def test_lost_restart(self):
        self.isolated("restart-lost")

    def test_route(self):
        self.isolated("registry")

    def test_public(self):
        self.isolated("public")

    def test_frontend(self):
        self.isolated("frontend")

    def test_lost_route(self):
        self.isolated("registry-lost")

    def test_lost_scanner(self):
        self.isolated("scanner-lost")

    def test_scanner(self):
        self.isolated("scanner")

    def prepare(self, case):
        self.lost = case.endswith("-lost")
        self.case = case.removesuffix("-lost")
        self.tool = TOOLS[self.case]
        self.directory = BASE / "desktop"
        self.directory.mkdir(mode=0o700)
        self.plan = BASE / "plan.json"
        self.journal = BASE / "restart.jsonl"
        self.init_release()
        self.cli(["git", "config", "remote.origin.url", "https://github.com/codex-k8s/kodex.git"])
        if self.case == "scanner":
            # Bubblewrap создаёт промежуточные каталоги tmpfs с доступом
            # 0700. Штатный inspectSource требует обхода для пользователя Pod.
            for path in (Path("infra/public-ingress"), Path(SCANNER)):
                for folder in (path, *path.parents):
                    folder.chmod(0o755)
            self.cli(["git", "add", "deploy"])
            self.cli(["git", "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid",
                      "commit", "-qm", "Макет конфигурации сканера"])
        if self.case in ("frontend", "public"):
            self.cli(["git", "add", "deploy"])
            self.cli(["git", "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid",
                      "commit", "-qm", "Параметры веб-приложения"])
            if self.case == "frontend":
                self.release = BASE / "release.json"
                self.release.touch(mode=0o600)
                self.release.write_text(json.dumps(dict(component=web.FRONT, sourceSHA="a" * 40, provenanceSHA256="b" * 64,
                    image="registry.invalid/kodex/staff-control-center@sha256:" + "c" * 64)))
                self.original = web.frontend()
            else:
                self.original = web.public()
        else:
            self.original = fixture.registry() if self.case == "registry" else fixture.application(self.case)
        if self.case == "scanner" and self.lost:
            deploy = self.original["objects"]["deployment/control-plane"]
            labels = fixture.LABELS | {"app.kubernetes.io/name": "control-plane",
                                       "app.kubernetes.io/component": "internal-service", "kodex.dev/profile": "web-only"}
            deploy["metadata"]["labels"] = labels
            deploy["spec"]["template"]["metadata"]["labels"] = labels
            deploy["spec"]["template"]["spec"]["automountServiceAccountToken"] = False
            deploy["spec"]["selector"] = {"matchLabels": {"app.kubernetes.io/name": "control-plane"}}
            deploy["spec"]["replicas"] = 3
            deploy["spec"]["strategy"]["rollingUpdate"]["maxSurge"] = 2
            deploy["status"].update(replicas=3, readyReplicas=3, updatedReplicas=3, availableReplicas=3)
        self.reset()

    def reset(self):
        fixture.STATE.write_text(json.dumps(self.original))
        self.mode("read")

    def command(self, phase):
        command = ["node", "tools/" + ("deploy/" if self.case == "scanner" else "release/") + self.tool + ".mjs",
                   phase, "--context", CONTEXT]
        if self.case == "public":
            return [command[0], command[1], "--context", CONTEXT, "--output", self.plan]
        output = BASE / (phase + ".json")
        if self.case == "frontend":
            if phase == "plan":
                return command + ["--release", self.release, "--output", self.plan]
            command += ["--plan", self.plan, "--output", output]
            if phase == "apply":
                command += ["--approved-plan-sha", self.digest]
            if phase == "readback":
                command += ["--journal", BASE / "apply.json"]
            return command
        if phase == "plan":
            if self.case == "restart":
                command += ["--target", "control-plane"]
            return command + ["--plan" if self.case == "scanner" else "--output", self.plan]
        command += ["--plan", self.plan]
        if self.case == "registry":
            command += ["--evidence", output]
            if phase == "apply":
                command += ["--confirm", "REPAIR-STAGING-REGISTRY-HOST-ROUTES"]
        else:
            command += ["--approved-plan-sha", self.digest]
            if self.case == "restart":
                command += ["--output", output, "--evidence", self.journal]
                if phase == "apply":
                    command += ["--confirm", "RESTART-STAGING-APPLICATION"]
        return command

    def invoke(self, action, confirm=None):
        button = self.button(action)
        self.assertTrue(button.winfo_viewable() and button.instate(("!disabled",)), action)
        with patch("tkinter.messagebox.askokcancel", return_value=bool(confirm)) as dialog:
            button.invoke()
            self.assertEqual(dialog.call_count, int(confirm is not None))
            if confirm is not None:
                self.assertEqual(dialog.call_args.kwargs["default"], "cancel")
                self.assertIn(fixture.uid(1), dialog.call_args.args[1])
                self.assertIn(panel.TOOLS[self.tool][0], dialog.call_args.args[1])
                if not confirm:
                    return
            self.assertTrue(button.instate(("disabled",)))
            deadline = time.monotonic() + 40
            while self.button("plan").instate(("disabled",)):
                self.assertLess(time.monotonic(), deadline)
                self.window.update()
                time.sleep(0.01)
            self.window.update()
            message = self.status.cget("text")
            self.safe(message)
            self.assertFalse((BASE / "unexpected").exists())
            return message

    def check(self, phase):
        self.fill("Шаг", panel.MODES[phase])
        self.window.update()
        if phase == "plan":
            if self.case == "restart":
                self.fill(panel.TEXT["target"], "control-plane")
            if self.case == "frontend":
                self.fill(panel.FILES["release"], self.release)
        else:
            self.fill(panel.FILES["plan"], self.plan)
            if self.case == "restart" and phase == "readback":
                self.fill(panel.FILES["evidence"], self.evidence)
            if self.case == "frontend" and phase == "readback":
                self.fill(panel.FILES["journal"], self.evidence)
        message = self.invoke("plan")
        self.assertIn(fixture.uid(1), message)
        if phase != "plan":
            self.assertIn(self.digest, message)
            if self.case == "restart":
                self.assertIn(fixture.uid(3), message)
                self.assertIn("control-plane", message)
            if self.case == "scanner":
                self.check_scanner_summary(message)
        return message

    def check_scanner_summary(self, message):
        self.assertIn("kodex-system / control-plane", message)
        self.assertIn(fixture.uid(3), message)
        self.assertIn("Реплики · 3" if self.lost else "Реплики · 2", message)
        self.assertIn("maxSurge=2" if self.lost else "maxSurge=1", message)
        self.assertIn("maxUnavailable=0", message)
        self.assertIn("128Mi → 2Gi", message)
        self.assertIn("previous-scanner → control-plane-antivirus-", message)

    def check_plan(self):
        self.fill("Операция", panel.TOOLS[self.tool][0])
        self.window.update()
        self.fill("Личный каталог (0700)", self.directory)
        self.mode("deny")
        self.cli(self.command("plan"), ok=False)
        self.assertTrue((BASE / "denied").exists())
        self.mode("deny")
        self.check("plan")
        self.invoke("apply", False)
        self.assertFalse((BASE / "denied").exists())
        self.assertIn("План выпуска не подтверждён", self.invoke("apply", True))
        self.assertTrue((BASE / "denied").exists())
        self.assertEqual(list(self.directory.glob("*.json")), [])
        self.mode("read")
        result = json.loads(self.cli(self.command("plan")))
        expected = json.loads(self.plan.read_bytes())
        self.safe(self.plan.read_text())
        self.digest = panel.fingerprint(expected.get("plan", expected))
        if self.case == "public":
            self.assertEqual(result["apply"], "NOT_RUN")
            self.assertEqual(len(expected["plan"]["deployments"]), 6)
            self.assertEqual(len(expected["plan"]["certificates"]), 2)
        elif self.case == "frontend":
            self.assertEqual(result["phase"], "PLAN_ONLY")
            self.assertEqual(len(expected["routes"]), 5)
            self.assertEqual(len(expected["references"]), 6)
        self.assertEqual(result["status"], "PASS" if self.case in ("public", "frontend") else "PLANNED")
        self.assertEqual(result.get("planSHA256", self.digest), self.digest)
        self.check("plan")
        message = self.invoke("apply", True)
        self.assertIn("План сохранён", message)
        output, = self.directory.glob(self.tool + "-plan-*.json")
        self.assertEqual(output.stat().st_mode & 0o777, 0o600)
        self.safe(output.read_text())
        actual = json.loads(output.read_bytes())
        if self.case == "scanner":
            self.check_scanner_summary(message)
        self.assertIn(panel.fingerprint(actual.get("plan", actual)), message)
        if self.case == "restart":
            self.assertNotEqual(actual["restartID"], expected["restartID"])
            for plan in (actual, expected):
                spec = deepcopy(self.original["objects"]["deployment/control-plane"]["spec"])
                spec["template"]["metadata"]["annotations"]["kodex.dev/application-restart"] = plan.pop("restartID")
                self.assertEqual(plan["target"].pop("afterSpecSHA256"), panel.fingerprint(spec))
                self.assertEqual(plan["target"].pop("afterTemplateSHA256"), panel.fingerprint(spec["template"]))
        self.assertEqual(actual, expected)
        self.assertEqual(self.state(), self.original)
        self.plan = output
        self.digest = panel.fingerprint(json.loads(output.read_bytes()))

    def state(self):
        return json.loads(fixture.STATE.read_bytes())

    def prepare_scanner_only(self):
        baseline = json.loads(self.cli(self.command("readback")))
        self.assertEqual(baseline["status"], "NOT_STARTED")
        self.mode("lost-config")
        # После проверки отсутствия целевой карты меняется исходный файл
        # подключения. Запись должна использовать ранее проверенное назначение.
        original = BASE / "operator.json"
        original.touch(mode=0o600)
        original.write_bytes(CONFIG.read_bytes())
        with patch.dict(os.environ, KUBECONFIG=str(original)):
            self.assertIn("UNKNOWN", self.cli(self.command("apply"), ok=False))
        self.assertTrue(original.read_bytes() != CONFIG.read_bytes())
        self.assertFalse((BASE / "other-target").exists())
        original.unlink()
        partial = self.state()
        self.assertEqual(partial["writes"], ["config"])
        self.mode("read")
        prepared = json.loads(self.cli(self.command("readback")))
        self.assertEqual(prepared["status"], "PREPARED")
        self.assertEqual(prepared["configMapUID"], fixture.uid(7))
        self.assertEqual(prepared["planSHA256"], self.digest)
        self.assertEqual(partial, self.state())
        self.partial = partial

    def reject_scanner_before_write(self):
        # Отказ до создания ConfigMap тоже требует отдельной сверки.
        self.mode("deny")
        self.assertIn("заблокирован", self.invoke("apply", True))
        self.assertTrue((BASE / "denied").exists())
        self.assertEqual(self.state(), self.original)
        self.mode("read")
        self.check("readback")
        self.assertIn("NOT_STARTED", self.invoke("apply", True))

    def resume_prepared_scanner(self):
        self.reject_scanner_before_write()
        self.assertIn("Продолжение", self.check("apply"))
        self.mode("lost-config")
        self.assertIn("заблокирован", self.invoke("apply", True))
        self.assertEqual(self.state(), self.partial)
        self.mode("read")
        self.check("apply")
        self.assertIn("заблокирован", self.invoke("apply", True))
        self.check("readback")
        self.assertIn("PREPARED", self.invoke("apply", True))
        self.assertEqual(self.state(), self.partial)
        confirmed = self.check("apply")
        self.assertIn("Продолжение", confirmed)
        self.assertIn(fixture.uid(7), confirmed)
        self.invoke("apply", False)
        self.assertEqual(self.state(), self.partial)
        changed = deepcopy(self.partial)
        for key, obj in changed["objects"].items():
            if key.startswith("configmap/control-plane-antivirus-"):
                obj["metadata"]["uid"] = fixture.uid(999)
        fixture.STATE.write_text(json.dumps(changed))
        self.assertNotIn("прошла", self.invoke("apply", True))
        self.assertEqual(self.state(), changed)
        fixture.STATE.write_text(json.dumps(self.partial))
        self.check("apply")

    def resume_external_config(self, outcome):
        # Новый журнал. Сначала мастер доказал отсутствие записи, затем
        # CLI подготовил ConfigMap и потерял ответ до обновления Deployment.
        self.reset()
        directory = BASE / "external"
        directory.mkdir(mode=0o700)
        self.fill("Личный каталог (0700)", directory)
        self.check("apply")
        self.reject_scanner_before_write()
        self.prepare_scanner_only()
        self.check("readback")
        self.assertIn("PREPARED", self.invoke("apply", True))
        self.assertIn(fixture.uid(7), self.check("apply"))
        self.invoke("apply", False)
        self.assertEqual(self.state(), self.partial)
        self.assertIn("прошла", self.invoke("apply", True))
        self.assertEqual(self.state(), outcome)
        self.assertEqual(panel.fingerprint(json.loads(self.plan.read_bytes())), self.digest)

    def exercise(self):
        self.check_plan()
        if self.case == "public":
            return
        if self.case == "frontend":
            observation = json.loads(self.cli(self.command("inspect")))
            self.assertEqual(observation["phase"], "SOURCE_UNCHANGED")
            self.check("inspect")
            self.assertIn("SOURCE_UNCHANGED", self.invoke("apply", True))
            report, = self.directory.glob(self.tool + "-inspect-*.json")
            self.assertEqual(json.loads(report.read_bytes()), json.loads((BASE / "inspect.json").read_bytes()))
            self.assertEqual(self.state(), self.original)
        # Повторяем обеими программами один и тот же план из исходного состояния.
        if self.case == "scanner" and self.lost:
            self.prepare_scanner_only()
        self.mode("lost" if self.lost else "read")
        if self.lost:
            process = subprocess.run(self.command("apply"), stdin=subprocess.DEVNULL, capture_output=True, timeout=25)
            self.safe((process.stdout + process.stderr).decode())
            if self.case == "restart":
                self.assertEqual(process.returncode, 2)
                self.assertEqual(json.loads(process.stdout)["status"], "UNKNOWN")
            else:
                self.assertEqual(process.returncode, 1)
                self.assertIn(b"UNKNOWN", process.stderr)
        else:
            self.assertEqual(json.loads(self.cli(self.command("apply")))["status"], "PASS")
        outcome = self.state()
        self.mode("read")
        readback = json.loads(self.cli(self.command("readback")))
        self.assertEqual(readback["status"], "PASS")
        self.assertEqual(self.state(), outcome)
        if self.case == "restart":
            self.assertEqual(outcome["writes"], ["deployment"])
            self.assertEqual(json.loads((BASE / "readback.json").read_bytes())["podUIDs"], [fixture.uid(61), fixture.uid(62)])
        elif self.case == "scanner":
            self.assertEqual(outcome["writes"], ["config", "deployment"])
            self.assertEqual(readback["configMapUID"], fixture.uid(7))
            self.assertEqual(readback["planSHA256"], self.digest)
            self.assertEqual(readback["deploymentUID"], fixture.uid(3))
            self.assertEqual(panel.fingerprint(json.loads(self.plan.read_bytes())), self.digest)
        elif self.case == "frontend":
            self.assertEqual(len(outcome["writes"]), 9)
            self.assertEqual(readback["phase"], "COMPILED_FRONTEND_ROUTE_ONLY")
            self.assertEqual(readback["pods"], [fixture.uid(31), fixture.uid(32)])
            self.assertEqual(readback["browser"], "NOT_RUN")
        else:
            self.assertEqual(outcome["writes"], ["route"])
            self.assertEqual(readback["freshPull"], "NOT_RUN")
        self.reset()
        if not self.lost:
            self.check("apply")
            changed = self.state()
            changed["objects"]["namespace/kube-system"]["metadata"]["uid"] = fixture.uid(999)
            fixture.STATE.write_text(json.dumps(changed))
            self.assertNotIn("прошла", self.invoke("apply", True))
            self.assertEqual(self.state(), changed)
            self.assertEqual(list(self.directory.glob("*-last.json")), [])
            self.reset()
        approved = self.check("apply")
        self.invoke("apply", False)
        self.assertEqual(self.state(), self.original)
        if self.case == "scanner" and self.lost:
            self.resume_prepared_scanner()
        self.mode("lost" if self.lost else "read")
        message = self.invoke("apply", True)
        if self.lost:
            self.assertIn("заблокирован", message)
            self.check("apply")
            self.assertIn("заблокирован", self.invoke("apply", True))
        else:
            self.assertIn("прошла", message)
        self.assertEqual(self.state(), outcome)
        self.mode("read")
        if self.case == "frontend":
            self.evidence = self.directory / approved.split("Файл шага · ")[1]
            self.assertEqual(self.evidence.read_bytes(), (BASE / "apply.json").read_bytes())
            self.assertIn("browser NOT_RUN", message)
        if self.case == "restart":
            self.evidence, = self.directory.glob("*.restart.jsonl")
            self.assertEqual(self.records(self.journal), self.records(self.evidence))
        if self.lost:
            self.mode("deny")
            self.check("readback")
            self.assertIn("Сверка выпуска не завершена", self.invoke("apply", True))
            self.assertTrue((BASE / "denied").exists())
            self.check("apply")
            self.assertIn("заблокирован", self.invoke("status"))
            self.assertEqual(self.state(), outcome)
            self.mode("read")
            if self.case == "scanner":
                running = deepcopy(outcome)
                running["objects"]["deployment/control-plane"]["status"]["availableReplicas"] = 2
                fixture.STATE.write_text(json.dumps(running))
                self.assertEqual(json.loads(self.cli(self.command("readback")))["status"], "RUNNING")
                self.assertIn(fixture.uid(7), self.check("readback"))
                self.assertIn("ещё идёт", self.invoke("apply", True))
                self.check("apply")
                self.assertIn("заблокирован", self.invoke("status"))
                self.assertEqual(self.state(), running)
                fixture.STATE.write_text(json.dumps(outcome))
        self.check("readback")
        message = self.invoke("apply", True)
        self.assertIn("прошла", message)
        self.assertEqual(self.state(), outcome)
        if self.case == "frontend":
            self.assertIn("browser NOT_RUN", message)
            report, = self.directory.glob(self.tool + "-readback-*.json")
            self.assertEqual(report.read_bytes(), (BASE / "readback.json").read_bytes())
        if self.case == "restart":
            receipt, = self.directory.glob("application-restart-readback-*.json")
            self.assertEqual(json.loads(receipt.read_bytes()), json.loads((BASE / "readback.json").read_bytes()))
        if self.case in ("restart", "scanner") or self.lost:
            self.check("apply")
            self.assertIn("Исполнитель подтвердил завершение", self.invoke("status"))
            self.check("apply")
            self.assertIn("Повторный запуск не выполнялся", self.invoke("apply", True))
            self.assertEqual(self.state(), outcome)
        if self.case == "scanner" and not self.lost:
            self.resume_external_config(outcome)
        if self.case == "registry":
            self.assertIn("freshPull NOT_RUN", message)
            report, = self.directory.glob("node-registry-host-route-readback-*.json")
            self.assertEqual(self.records(BASE / "readback.json"), self.records(report))

    def records(self, path):
        self.assertEqual(path.stat().st_mode & 0o777, 0o600)
        self.safe(path.read_text())
        rows = [json.loads(row) for row in path.read_text().splitlines()]
        for row in rows:
            self.assertTrue(row.pop("at"))
        return rows


if __name__ == "__main__":
    if Path.cwd() != Path("/src") or not (BASE / "fixture").samefile(CONFIG):
        raise SystemExit("Isolated fixture required")
    case = ReleaseEquivalence()
    case.prepare(sys.argv[1])
    case.open_tool("Пошаговое обновление служб…", CONTEXT, CONFIG, case.exercise, "Выпуск")
    print("PASS")
