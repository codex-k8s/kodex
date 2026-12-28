"""Два независимых прогона одной заявки с потерей подтверждения первого изменения."""

from contextlib import redirect_stdout
import io
import json
from pathlib import Path
import sys
from unittest.mock import patch

import portable_manual_route as panel
import provider_catalog_rollout as rollout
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
