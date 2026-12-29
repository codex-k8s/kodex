"""Настоящее построение плана SSH Compose с заменой привилегированного исполнителя узла."""

import base64
import hashlib
import json
from unittest.mock import patch

import portable_ssh as panel
from test_portable_kubernetes import DesktopFixture


class ComposeTest(DesktopFixture):
    def setUp(self):
        super().setUp()
        raw = bytes([9]) * 32
        self.key = "ssh-ed25519 " + base64.b64encode(b"\0\0\0\vssh-ed25519\0\0\0 " + raw).decode()
        self.pin = hashlib.sha256(raw).hexdigest()
        self.fields = {"directory": str(self.root), "step": panel.STEPS["plan"], "digest": self.pin}
        config = dict(project_ref="prj_fixture_1838", owner="fixture", repository="demo", address="8.8.8.8",
                      user="kdx_test", host_key=self.key, published_port="8080", ssh_secret_ref="sec_fixture_1838",
                      runtime_image="registry.invalid/demo@sha256:" + self.pin)
        for key, value in (("connection", json.dumps(config).encode()), ("authorized-key", self.key.encode()),
                           ("owner-keys", json.dumps({self.pin: base64.b64encode(raw).decode()}).encode()), ("helper", raw)):
            path = self.root / key
            path.write_bytes(value)
            self.fields[key] = str(path)

    def plan(self):
        preview = panel.execute("review", self.fields)
        self.assertNotIn(self.key, str(preview))
        panel.execute("apply", self.fields, preview)
        file = next(self.root.glob("ssh-plan-*.json"))
        self.data = json.loads(file.read_bytes())
        self.fields.update(plan=str(file), digest=self.data["digest"], step=panel.STEPS["install"])

    def test_exact_policy_and_private_plan_without_network(self):
        fields = dict(self.fields, step=panel.STEPS["policy"])
        plan = panel.execute("review", fields)
        self.assertIn("8.8.8.8/32", plan.details)
        panel.execute("apply", fields, plan)
        data = json.loads(next(self.root.glob("ssh-policy-*.json")).read_bytes())
        self.assertEqual(data["spec"]["egress"][0]["ports"], [{"protocol": "TCP", "port": 22}])
        self.plan()
        self.assertEqual(self.data["helperSha256"], self.pin)
        self.assertNotIn("sec_fixture", json.dumps(self.data))

    def test_no_privileged_commands_without_local_authority(self):
        self.plan()
        with patch.object(panel.os, "geteuid", return_value=1001), patch.object(panel, "cli") as cli:
            with self.assertRaises(panel.wizard.Rejected):
                panel.execute("review", self.fields)
            cli.assert_not_called()

    def test_host_install_drift_lost_reply_and_revoke(self):
        self.plan()
        states = {"rollback-preflight": "ROLLBACK_READY", "rollback": "ROLLED_BACK",
                  "rollback-readback": "ROLLED_BACK", "readback": "INSTALLED"}
        calls = []

        def fake(_, mode, *args):
            calls.append(mode)
            if mode == "preflight":
                return b"SSH Compose bootstrap preflight passed"
            if mode == "apply":
                raise OSError("synthetic dropped reply")
            if mode == "rollback":
                self.assertEqual(args[-2:], ("--reviewed-uid", 1001))
            return json.dumps(dict(state=states[mode], uid=1001, targetRef=self.data["target"]["ref"], planDigest=self.data["digest"]))

        with patch.object(panel.os, "geteuid", return_value=0), patch.object(panel, "cli", side_effect=fake):
            review = panel.execute("review", self.fields)
            with self.assertRaises(panel.wizard.Rejected):
                panel.execute("apply", dict(self.fields, digest=self.pin), review)
            with self.assertRaises(OSError):
                panel.execute("apply", self.fields, review)
            self.assertIn("подтвердил завершение", panel.execute("readback", self.fields))
            self.fields["step"] = panel.STEPS["revoke"]
            review = panel.execute("review", self.fields)
            self.assertIn("сохранены", panel.execute("apply", self.fields, review))
            self.assertEqual(calls.count("apply"), 1)
            self.assertEqual(calls.count("rollback"), 1)

    def test_cancel_before_saving_and_invalidate_digest(self):
        panel_ui = panel.ComposePanel(self.window())
        panel_ui.values["step"].set(panel.STEPS["plan"])
        panel_ui.values["directory"].set(str(self.root))
        panel_ui.values["digest"].set(self.pin)
        panel_ui.documents.update({key: self.fields[key] for key in panel.INPUTS["plan"]})
        panel_ui.start("review")
        self.idle(panel_ui)
        self.assertIsNotNone(panel_ui.approved)
        with patch("tkinter.messagebox.askokcancel", return_value=False):
            panel_ui.start("apply")
        self.assertFalse(list(self.root.glob("ssh-plan*.json")))
        panel_ui.values["digest"].set("1"*64)
        self.assertIsNone(panel_ui.approved)
