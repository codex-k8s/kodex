"""До запуска обновления сравниваются байты манифеста и квитанции предыдущей установки."""

import json
from pathlib import Path
import subprocess
import sys
from unittest.mock import patch

import bootstrap_upgrade as upgrade
import portable_upgrade_delivery as panel
import portable_wizard as wizard
import test_bootstrap_upgrade as native
from test_portable_kubernetes import DesktopFixture
import test_portable_upgrade_delivery as base


class Migration(DesktopFixture):
    def stage(self, **items):
        for name, value in items.items():
            path = self.root / name
            upgrade.write_new(path, value)
            self.documents[name] = str(path)

    def choose(self, step):
        self.ui.values["step"].set(panel.STEPS[step])
        for name in panel.REQUIRED[step]:
            self.ui.table.selection_set(name)
            with patch("tkinter.filedialog.askopenfilename", return_value=self.documents[name]):
                self.ui.choose()

    def click(self, action, confirm=False):
        button = self.ui.action_buttons[action]
        self.assertTrue(button.instate(("!disabled",)), action)
        with patch("tkinter.messagebox.askokcancel", return_value=confirm) as prompt:
            button.invoke()
            if action == "apply":
                prompt.assert_called_once()
                self.assertEqual(prompt.call_args.kwargs["default"], "cancel")
            self.idle(self.ui)
        return self.ui.status.get()

    def prepare(self, before, after, profile):
        self.documents = {}
        self.stage(previous=before, target=after, profile=json.dumps(profile).encode())
        self.ui = panel.UpgradeDeliveryPanel(self.window(), "synthetic", str(self.root / "kubeconfig"))
        self.ui.values["directory"].set(str(self.root))
        self.ui.values["schema"].set("С резервированием")
        self.choose("prepare")
        self.assertIn(profile["target_source_sha"], self.click("review"))
        self.click("apply")
        self.assertFalse(list(self.root.glob("upgrade-*.yaml")))
        path = Path(self.documents["target"])
        path.write_bytes(b"---\n")
        self.click("apply", True)
        self.assertFalse(list(self.root.glob("upgrade-*.yaml")))
        self.assertIsNone(self.ui.approved)
        path.write_bytes(after)
        self.click("review")
        self.assertIn("Проверен файл", self.click("apply", True))
        render, = self.root.glob("upgrade-*.yaml")
        self.documents["render"] = str(render)
        expected = self.root / "independent.yaml"
        command = [sys.executable, "-B", upgrade.__file__, "prepare", "--profile", self.documents["profile"],
                   "--previous-render", self.documents["previous"], "--target-render", self.documents["target"],
                   "--output", str(expected)]
        subprocess.run(command, capture_output=True, check=True, timeout=30)
        self.assertEqual(render.read_bytes(), expected.read_bytes())
        self.assertEqual(render.stat().st_mode & 0o777, 0o600)
        self.assertIn(wizard.checksum(expected.read_bytes()), self.click("receipt"))
        self.assertNotEqual(subprocess.run(command, capture_output=True, timeout=30).returncode, 0)
        self.assertEqual(render.read_bytes(), expected.read_bytes())

    def test_images(self):
        _, _, before, after, profile = native.fixture(upgrade.CURRENT_IMAGE_SCHEMA, upgrade.CURRENT_IMAGE_SCHEMA)
        profile.update(schema=upgrade.IMAGE_SCHEMA, upgrade_kind=upgrade.IMAGE_KIND)
        self.prepare(before, after, profile)

    def test_migration(self):
        _, ready, (before, after), original, prior = native.UpgradeTests().prepared()
        self.uid = original["cluster_uid"]
        self.prepare(before, after, native.fixture()[-1])
        self.stage(original=json.dumps(original).encode())
        digest = wizard.checksum(Path(self.documents["original"]).read_bytes())
        self.ui.values["receipt-sha"].set(digest)
        self.choose("capture")

        def capture(argv, *_args, **_kwargs):
            state = native.UpgradeState(ready, prior)
            with patch.object(sys, "argv", argv[2:]), patch.object(state, "discover", create=True), \
                 patch.object(upgrade, "State", return_value=state), patch.object(upgrade, "verify_schemas"), \
                 patch.object(upgrade, "schema_proof", return_value="f" * 64):
                upgrade.main()

        with patch.object(panel, "target", lambda fields: base.Delivery.target(self, fields)), \
                patch.object(wizard, "namespace_uid", return_value=original["namespace_uid"]), \
                patch.object(panel, "invoke", side_effect=capture) as attempts:
            self.assertIn(digest, self.click("review"))
            self.click("apply")
            attempts.assert_not_called()
            self.assertIn("после миграции", self.click("apply", True))
            receipt, = self.root.glob("completion-*.json")
            self.assertIn(wizard.checksum(receipt.read_bytes()), self.click("receipt"))
            attempts.assert_called_once()
        expected = self.root / "independent.json"
        capture([sys.executable, "-B", upgrade.__file__, "capture",
                 "--context", "synthetic", "--kubeconfig", "pinned",
                 "--previous-render", self.documents["previous"], "--target-render", self.documents["target"],
                 "--previous-receipt", self.documents["original"], "--previous-receipt-sha256", digest,
                 "--render", str(self.root / "independent.yaml"), "--output", str(expected)])
        first, second = map(wizard.read_json, (receipt, expected))
        for value in (first, second):
            self.assertTrue(value.pop("created_at"))
            self.assertEqual(value["origin"], upgrade.ORIGIN)
        self.assertEqual(first, second)
