"""Два независимых прогона одной заявки с потерей подтверждения первого изменения."""

from contextlib import redirect_stdout
import io
import json
import os
from pathlib import Path
import signal
import subprocess
import sys
import tempfile
import time
from tkinter import ttk
import unittest
from unittest.mock import patch

import portable_manual_route as panel
import portable_wizard as wizard
import provider_catalog_online as online
import provider_catalog_rollout as rollout
import provider_catalog_service as routes
from test_portable_gui import NetworkTools
import test_portable_manual_route as base


class Route(base.RouteFixture):
    def invoke(self, step):
        view = self.view
        view.values["step"].set(panel.STEPS[step])
        for slot in panel.slots(step):
            view.table.selection_set(slot)
            with patch("tkinter.filedialog.askopenfilename", return_value=self.fields[slot]):
                view.choose()
        view.action_buttons["review"].invoke()
        self.idle(view)
        self.assertIsInstance(view.approved, panel.Review, step)
        with patch("tkinter.messagebox.askokcancel", return_value=True) as confirm:
            view.action_buttons["apply"].invoke()
            self.idle(view)
            confirm.assert_called_once()
            self.assertEqual(confirm.call_args.kwargs["default"], "cancel")
        self.assertIsNone(view.approved)
        return view.status.get()

    def command(self, environment, step):
        fields = environment.fields
        digest = rollout.digest(Path(fields["plan"]).read_bytes())
        args = ["provider_catalog_rollout.py", step, "--context", fields["context"],
                "--kubeconfig", fields["kubeconfig"], "--plan", fields["plan"], "--plan-sha256", digest]
        if step in panel.CHANGES:
            args += ["--state-directory", fields["directory"], "--closed-plan", fields["closed-plan"],
                     "--closed-evidence", fields["closed-evidence"]]
        response = io.StringIO()
        with patch.object(sys, "argv", args), redirect_stdout(response):
            rollout.main()
        return json.loads(response.getvalue())

    def test_explicit_route(self):
        self.view = panel.RoutePanel(self.window(), self.fields["context"], self.fields["kubeconfig"])
        self.view.values["directory"].set(self.fields["directory"])
        self.assertIn("одобрен", self.invoke("approve"))
        self.installation.unknown = True
        first = self.invoke("apply-next")
        self.assertIn(panel.PROGRESS["RECONCILIATION_REQUIRED"], first)
        self.assertIn("подтверждено", self.invoke("reconcile"))
        for phase in rollout.PHASES[1:]:
            self.assertIn(panel.PHASES[phase], self.invoke("apply-next"))
            self.assertIn("подтверждено", self.invoke("reconcile"))
        self.assertIn("опубликован", self.invoke("apply-next"))
        self.assertIn("опубликован", self.invoke("readback"))

        # Повторно создаём исходную установку. План и журнал первого прогона
        # недоступны CLI, рабочий каталог и объекты внешних служб другие.
        cli = base.RouteFixture()
        self.addCleanup(cli.doCleanups)
        cli.setUp()
        self.assertEqual(cli.plan, self.plan)
        self.assertEqual(self.command(cli, "approve")["state"], "APPROVED")
        cli.installation.unknown = True
        self.assertEqual(self.command(cli, "apply-next")["state"], "RECONCILIATION_REQUIRED")
        self.assertEqual(self.command(cli, "reconcile")["state"], "PHASE_OBSERVED")
        for phase in rollout.PHASES[1:]:
            self.assertEqual(self.command(cli, "apply-next")["phase"], phase)
            self.assertEqual(self.command(cli, "reconcile")["state"], "PHASE_OBSERVED")
        self.assertEqual(self.command(cli, "apply-next")["state"], "PUBLISHED")
        self.assertEqual(self.command(cli, "readback")["state"], "PUBLISHED")
        self.assertEqual(cli.installation.actions, list(rollout.PHASES))
        self.assertEqual(cli.owner.actions, ["approve", "begin", "reconcile", "resume", "publish"])
        self.assertEqual(self.installation.actions, cli.installation.actions)
        self.assertEqual(self.owner.actions, cli.owner.actions)
        self.assertEqual(self.owner.item, cli.owner.item)


class Publisher(NetworkTools, unittest.TestCase):
    """Мастер запускает ту же службу, которую оператор может запустить из терминала."""

    def command(self, args):
        if args[0] == "git":
            self.assertEqual(args[-2:], ["rev-parse", "HEAD"])
            return subprocess.CompletedProcess(args, 0, stdout=base.SOURCE.encode())
        if args[0] == "systemd-run":
            self.assertFalse(self.active)
            self.assertIn("--unit=" + self.unit, args)
            self.assertIn("--property=NoNewPrivileges=yes", args)
            self.worker = args[args.index("--") + 1:]
            self.active = True
        else:
            self.assertEqual(args[:2], ["systemctl", "--user"])
            self.assertEqual(args[-1], self.unit)
            if args[2] == "show":
                value = ("LoadState=loaded\nActiveState=active\nInvocationID=" + self.token if self.active
                         else "LoadState=not-found\nActiveState=inactive")
                return subprocess.CompletedProcess(args, 0, stdout=value.encode())
            self.assertEqual(args[2], "stop")
            self.active = False
        return subprocess.CompletedProcess(args, 0, stdout=b"")

    def serve_once(self, args, folder):
        class EndOfCycle(Exception):
            pass

        with patch.object(sys, "argv", args), patch.object(signal, "signal"), patch.dict(
            os.environ, INVOCATION_ID=self.token
        ), patch.object(online.time, "sleep", side_effect=EndOfCycle) as delay, self.assertRaises(EndOfCycle):
            rollout.main()
        delay.assert_called_once_with(10)
        record = wizard.read_json(folder / "status.json")
        self.assertEqual(record.pop("invocation"), self.token)
        self.assertLessEqual(abs(record.pop("updated") - time.time()), 2)
        return record, wizard.read_json(folder / "installation.json")

    def exercise(self, root, tabs, pages):
        entries = {item.grid_info()["row"]: item for item in pages["Установка"].winfo_children()
                   if isinstance(item, ttk.Entry)}
        for row, value in ((0, self.root), (3, "synthetic"), (4, self.config)):
            entries[row].delete(0, "end")
            entries[row].insert(0, str(value))
        page = pages["Маршруты"]
        tabs.select(page)
        root.update()
        buttons = {item.cget("text"): item for item in page.winfo_children() if isinstance(item, ttk.Button)}

        def run(action, accept=True):
            button = buttons[routes.ACTIONS[action]]
            self.assertTrue(button.winfo_viewable() and button.instate(("!disabled",)))
            with patch("tkinter.messagebox.askokcancel", return_value=accept) as decision:
                button.invoke()
                if action != "routes-status":
                    decision.assert_called_once()
                    self.assertEqual(decision.call_args.kwargs["default"], "cancel")
            limit = time.monotonic() + 6
            while button.instate(("disabled",)):
                self.assertLess(time.monotonic(), limit)
                root.update()
                time.sleep(0.01)
            return str(tabs.master.winfo_children()[-1].cget("text"))

        run("routes-start", False)
        self.assertFalse(self.active)
        self.assertIn("Запуск запрошен", run("routes-start"))
        self.assertIn("первой проверки", run("routes-status"))
        self.assertEqual(self.worker[:3], [sys.executable, "-B", str(Path(rollout.__file__).resolve())])
        gui = self.serve_once(self.worker[2:], self.folder)
        self.assertIn(routes.HELP["IDLE"], run("routes-status"))
        self.token = "e" * 32
        self.assertIn("свежего подтверждения нет", run("routes-status"))
        run("routes-stop", False)
        self.assertTrue(self.active)
        self.assertIn("остановлен", run("routes-stop"))
        self.assertIn("не запущен", run("routes-status"))
        direct = self.root / "manual"
        direct.mkdir(mode=0o700)
        selection = ["--context", "synthetic", "--source-sha", base.SOURCE,
                     "--kubeconfig", str(self.config), "--state-directory", str(direct)]
        cli = self.serve_once(["provider_catalog_rollout.py", "serve", *selection], direct)
        output = io.StringIO()
        with patch.object(sys, "argv", ["provider_catalog_rollout.py", "check-next", *selection]), redirect_stdout(output):
            rollout.main()
        self.assertEqual(json.loads(output.getvalue()), dict(step=gui[0]["step"]))
        self.assertEqual(gui, cli)
        self.assertEqual(gui, (dict(step="IDLE", source=base.SOURCE), dict(context="synthetic", **base.CLUSTER)))

    def test_publisher(self):
        self.root = Path(self.enterContext(tempfile.TemporaryDirectory()))
        self.folder = self.root / ("provider-routes-" + wizard.checksum(b"synthetic")[:16])
        self.unit = routes.unit_name(self.folder, "synthetic")
        self.active = False
        self.token = "a" * 32
        self.config = self.root / "config"
        config = {"current-context": "synthetic", "contexts": [{"name": "synthetic"}],
                  "clusters": [{"cluster": {"server": "https://cluster.invalid"}}]}
        wizard.write_json(self.config, config)
        spec = dict(replicas=3, minReadySeconds=10,
                    strategy=dict(type="RollingUpdate", rollingUpdate=dict(maxUnavailable=0, maxSurge=1)))
        with patch.object(routes, "command", side_effect=self.command), patch.object(
            wizard, "kubectl_bytes", return_value=self.config.read_bytes()
        ), patch.object(rollout, "target", return_value=base.CLUSTER), patch.object(
            rollout, "snapshot", return_value=({"egress-gateway": {"spec": spec}},)
        ), patch.object(rollout, "source_identity", return_value=base.SOURCE), patch.object(
            rollout, "postgres_binding", return_value={}
        ), patch.object(online, "next_publication", return_value=None), patch.object(
            online.review, "claim", return_value=None
        ) as claim:
            self.in_desktop(self.exercise)
            self.assertEqual(claim.call_count, 3)
