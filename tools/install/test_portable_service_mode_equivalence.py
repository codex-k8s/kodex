"""Две границы обслуживания. Версия режима PWA и номер операции закрытия API независимы."""

from datetime import datetime, timezone
import hashlib
import json
import os
from pathlib import Path
import sys
import tempfile
import unittest

import test_portable_control_equivalence as control
import test_portable_release_web_equivalence as web
from test_installation_parked_queue import INITIAL_ROW
from test_portable_observations_equivalence import BASE, CONFIG, CONTEXT, ObservationSandbox
from test_portable_trust_equivalence import uid, write


# Прогоняем компонент из рабочей копии без создания файлов в Control Center.
# В CLI передаётся текст, показанный пользователю у действия копирования.
VERSION_TEST = "e2e/service-mode.test.ts"
RENDER = r"""
import { readFileSync, writeFileSync } from 'node:fs';
import { renderToString } from '@vue/server-renderer';
import { createI18n } from 'vue-i18n';
import { createSSRApp, h } from 'vue';
import { it, vi } from 'vitest';
import MaintenancePanel from '@/features/administration/MaintenancePanel.vue';

vi.mock('@/features/platform/store', () => ({ usePlatformStore: () => ({}) }));
vi.mock('@/features/realtime/store', () => ({
  useRealtimeStore: () => ({ platformState: { state: 'live' } }),
}));

it('Считывает доступную версию обслуживания', async () => {
  const values = [];
  for (const state of JSON.parse(readFileSync('/tmp/states.json', 'utf8'))) {
    const app = createSSRApp({ render: () => h(MaintenancePanel, { state }) });
    app.use(createI18n({ legacy: false, locale: 'ru', missingWarn: false }));
    const html = await renderToString(app);
    values.push({
      version: html.match(/<code\b[^>]*>(\d+)<\/code>/)?.[1] ?? null,
      available: html.includes('aria-label="administration.maintenance.copyVersion"'),
    });
  }
  writeFileSync('/tmp/versions.json', JSON.stringify(values));
});
"""


# Только согласованная read-only команда, без запуска psql и обращения к БД.
QUEUE = r'''#!/usr/bin/python3 -IS
import json, sys
from pathlib import Path

a = sys.argv[1:]
if a[:4] != ["--kubeconfig", "/home/s/.kube/config", "--context", "k3d-kodex"]:
    sys.exit(2)
fixture = json.loads(Path("/tmp/queue.json").read_bytes())
for name, uid in fixture["namespaces"].items():
    if a[4:] == ["--request-timeout=15s", "get", "namespace", name, "-o", "json"]:
        print(json.dumps({"metadata": {"name": name, "uid": uid}}))
        sys.exit(0)
if a[4:] != ["--request-timeout=12s", "-n", "kodex-system", "exec", "-i", "kodex-postgresql-0",
             "-c", "postgresql", "--", "psql", "-XqAt", "-U", "postgres", "-d", "control_plane",
             "-v", "ON_ERROR_STOP=1"]:
    sys.exit(2)
sql = Path("/src/tools/release/installation-parked-queue-readback.sql").read_bytes()
if sys.stdin.buffer.read() != (b"BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;\n"
    b"SET LOCAL search_path=pg_catalog;\nSET LOCAL statement_timeout='5s';\n" + sql + b"\nROLLBACK;\n"):
    sys.exit(2)
print(json.dumps(fixture["observation"]))
'''


@unittest.skipUnless(os.environ.get("DISPLAY"), "Xvfb required")
class ServiceModeEquivalence(ObservationSandbox, unittest.TestCase):
    def test_version(self):
        with tempfile.TemporaryDirectory() as folder:
            source = Path(folder) / "service-mode.test.ts"
            source.write_text(RENDER)
            mounts = [*web.app_mounts(folder), "--ro-bind", source, web.APP / VERSION_TEST]
            self.sandbox(__file__, "version", QUEUE, mounts, release_files=("installation-parked-queue-readback.sql",))

    def test_close(self):
        self.sandbox(__file__, "close", control.CLIENT, ["--tmpfs", "/srv"], release_files=control.RELEASE_FILES)

    def verify_version(self):
        version = (1 << 53) - 2
        states = [(True, version), (False, version), (True, version + 2), (True, 0),
                  (True, version + 1), (True, version - 1)]
        write(Path("/tmp/states.json"), [dict(enabled=on, version=value, changedAt="2026-12-05T00:00:00Z")
                                        for on, value in states])
        tests = web.run_suite(self, VERSION_TEST)
        self.assertEqual([test["status"] for test in tests], ["passed"])
        values = json.loads(Path("/tmp/versions.json").read_bytes())
        self.assertEqual(values, [dict(available=True, version=str(version)),
                                  *[dict(available=False, version=None)] * 3,
                                  dict(available=True, version=str(version + 1)),
                                  dict(available=True, version=str(version - 1))])
        receipt = BASE / "queue.json"
        cli = [sys.executable, "-B", "tools/install/installation_parked_queue.py"]
        scope = ["--context", CONTEXT, "--kubeconfig", CONFIG, "--cluster-uid", uid(1),
                 "--namespace-uid", uid(2), "--render-sha256", "a" * 64, "--receipt", receipt]
        row = dict(INITIAL_ROW, maintenanceVersion=version)
        fixture = dict(namespaces={"kube-system": uid(1), "kodex-system": uid(2)}, observation=row)
        write(Path("/tmp/queue.json"), fixture)
        capture = [*cli, "capture", *scope, "--schema-head", str(row["schemaHead"]), "--maintenance-version"]
        rejection = "PARKED_QUEUE_MAINTENANCE_CHANGED"
        self.assertEqual(self.cli([*capture, values[-1]["version"]], ok=False).strip(), rejection)
        self.assertFalse(receipt.exists())
        captured = json.loads(self.cli([*capture, values[0]["version"]]))
        self.assertEqual(captured["status"], "PARKED_QUEUE_CAPTURED")
        original = receipt.read_bytes()
        self.assertEqual(json.loads(original)["observation"], row)
        self.assertEqual(captured["receiptSHA256"], hashlib.sha256(original).hexdigest())
        verify = [*cli, "verify", *scope, "--receipt-sha256", captured["receiptSHA256"]]
        self.assertEqual(json.loads(self.cli(verify))["status"], "PARKED_QUEUE_VERIFIED")
        for enabled, current in ((False, version + 1), (True, version + 1)):
            row.update(maintenanceEnabled=enabled, maintenanceVersion=current)
            write(Path("/tmp/queue.json"), fixture)
            self.assertEqual(self.cli(verify, ok=False).strip(), rejection)
            self.assertEqual(receipt.read_bytes(), original)


    def verify_close(self):
        # Одна и та же синтетическая цель закрытия и отмены. Для создания плана
        # обеим сторонам предъявляется состояние до изменения Deployment.
        gui = control.ControlEquivalence()
        gui.init_release()
        revision = gui.cli(["git", "rev-parse", "HEAD"]).strip()
        api = json.loads(gui.cli(["node", "--input-type=module", "-e", control.CLOSED_API, revision, CONTEXT, uid(1)]))
        baseline = api.pop("plan")
        deployment = api["deployment"]
        deployment["spec"] = baseline["beforeSpec"]
        deployment["metadata"]["annotations"] = baseline["beforeAnnotations"]
        counts = ("replicas", "updatedReplicas", "readyReplicas", "availableReplicas")
        deployment["status"].update(dict.fromkeys(counts, baseline["beforeSpec"]["replicas"]))
        responses = dict(control.responses(), cancel=api)
        write(BASE / "responses", responses)
        gui.mode("read")
        gui.tool, gui.profile, gui.phase = "api-close", control.FILES, "plan"
        gui.directory = BASE / "desktop"
        gui.directory.mkdir(mode=0o700)
        target = write(BASE / "target", api["target"])
        gui.inputs = {"target": target}
        cli = ["node", "tools/release/component-api-maintenance.mjs"]
        scope = ["--context", CONTEXT, "--kubeconfig", CONFIG]
        planned = BASE / "plan.json"
        plan = [*cli, "plan", *scope, "--target", target, "--action", "close",
                "--workflow-file-provenance", "true", "--plan", planned]

        def compare():
            gui.choose()
            gui.mode("deny")
            self.assertEqual(json.loads(gui.cli(plan, ok=False))["status"], "FAIL_OR_UNKNOWN")
            self.assertIn(uid(1), gui.invoke("review"))
            self.assertIn("План не подтверждён", gui.invoke("apply", True))
            self.assertFalse(planned.exists())
            self.assertEqual(list(gui.directory.glob("*.json")), [])
            gui.mode("read")
            direct = json.loads(gui.cli(plan))
            self.assertEqual(direct["status"], "PLAN_ONLY")
            expected = json.loads(planned.read_bytes())
            self.assertEqual(direct["planSHA256"], control.panel.fingerprint(expected))
            self.assertIn(uid(1), gui.invoke("review"))
            gui.invoke("apply", False)
            self.assertEqual(list(gui.directory.glob("*.json")), [])
            summary = gui.invoke("apply", True)
            self.assertIn("План сохранён", summary)
            output, = gui.directory.glob("*.json")
            self.assertEqual(output.stat().st_mode & 0o777, 0o600)
            actual = json.loads(output.read_bytes())
            self.assertIn(control.panel.fingerprint(actual), summary)
            self.assertNotEqual(actual["maintenanceID"], expected["maintenanceID"])
            self.assertEqual(self.stable_plan(actual), self.stable_plan(expected))
            self.assertEqual(self.stable_plan(actual), self.stable_plan(baseline))
            gui.phase = "status"
            gui.inputs = {"plan": output}
            gui.choose()
            # Статус можно сверять по одному плану с двумя отдельными журналами.
            # Состояния Kubernetes моделируются явно, команда apply запрещена.
            journal = BASE / "cli.jsonl"
            status = [*cli, "status", *scope, "--plan", output, "--evidence", journal]
            for state in ("BEFORE", "CONVERGING", "CLOSED"):
                if state == "CONVERGING":
                    deployment["metadata"].update(resourceVersion="2", generation=2)
                    deployment["spec"] = actual["afterSpec"]
                    deployment["metadata"]["annotations"] = actual["afterAnnotations"]
                elif state == "CLOSED":
                    deployment["metadata"]["resourceVersion"] = "3"
                    deployment["status"].update(dict.fromkeys(counts, 0), observedGeneration=2)
                write(BASE / "responses", responses)
                observation = json.loads(gui.cli(status))
                self.assertEqual(observation["state"], state)
                self.assertEqual(observation["resourceVersion"], deployment["metadata"]["resourceVersion"])
                self.assertEqual(observation["maintenanceID"], actual["maintenanceID"])
                self.assertIn(actual["deploymentUID"], gui.invoke("review"))
                self.assertIn("Состояние шага · " + state, gui.invoke("apply", True))
                recorded = Path(str(output) + ".jsonl")
                desktop = self.events(recorded)
                self.assertEqual(desktop[-1], observation)
                self.assertEqual(desktop, self.events(journal))
            self.assertEqual([row["state"] for row in desktop[1:]], ["BEFORE", "CONVERGING", "CLOSED"])

            # Подмена цели после успешной сверки не должна продлить прежнее подтверждение.
            deployment["metadata"]["uid"] = uid(99)
            write(BASE / "responses", responses)
            self.assertEqual(json.loads(gui.cli(status, ok=False))["status"], "FAIL_OR_UNKNOWN")
            self.assertIn(actual["deploymentUID"], gui.invoke("review"))
            self.assertIn("Результат не подтверждён", gui.invoke("apply", True))
            self.assertEqual(desktop, self.events(recorded))
            self.assertEqual(desktop, self.events(journal))

        gui.open_tool("Миграции и остановка служб…", CONTEXT, CONFIG, compare, "Выпуск")

    def events(self, path):
        # CLI и мастер наблюдают цель в разное время.
        rows = [json.loads(line) for line in path.read_text().splitlines()]
        self.assertEqual(rows[0]["type"], "HEADER")
        for row in rows:
            self.assertEqual(datetime.fromisoformat(row.pop("at")).tzinfo, timezone.utc)
        return rows

    def stable_plan(self, value):
        # Исключаем только случайный идентификатор и его производные, предварительно
        # проверив привязку каждого из них к цели и к исходному числу реплик.
        fingerprint = control.panel.fingerprint
        digest = fingerprint(dict(maintenanceID=value["maintenanceID"], targetSHA256=fingerprint(value["target"])))
        self.assertEqual(digest, value["maintenanceSHA256"])
        annotations = value["afterAnnotations"].copy()
        marker = json.loads(annotations.pop("kodex.dev/component-maintenance"))
        self.assertEqual(marker, dict(bundleSHA256=digest, replicas=value["beforeSpec"]["replicas"]))
        self.assertEqual(value["afterSpec"]["replicas"], 0)
        stable = {key: item for key, item in value.items() if key not in ("maintenanceID", "maintenanceSHA256")}
        return dict(stable, afterAnnotations=annotations)


if __name__ == "__main__":
    if Path.cwd() != Path("/src") or not (BASE / "fixture").samefile(CONFIG):
        raise SystemExit("Isolated fixture required")
    if sys.argv[1] == "version":
        ServiceModeEquivalence().verify_version()
    elif sys.argv[1] == "close":
        ServiceModeEquivalence().verify_close()
    else:
        raise SystemExit("Unexpected case")
    print("PASS")
