"""Сверка файлов провайдера через окно мастера и отдельный процесс CLI."""

import json
from pathlib import Path
from unittest.mock import patch

import portable_provider as panel
import test_portable_provider as base
from test_model_provider import fixture


class Provider(base.ProviderFixture):
    def test_catalog_command_equivalence(self):
        window = panel.ProviderPanel(self.window(), "synthetic", "")
        for key in ("registration", "revision", "addresses", "api_key"):
            window.values[key].set(self.fields[key])
        route = ("--source-revision", self.fields["revision"], "--address-cidr", self.fields["addresses"])
        preset = "preset-zai-coding-plan"
        for index, (action, options, selection) in enumerate((
            ("validate", (), None),
            ("prepare-registration", (*route, "--registration", self.registration), None),
            (preset, route, panel.MODELS[0]),
            (preset, (*route, "--default-model", panel.MODELS[-1]), panel.MODELS[-1]),
            ("prepare-auth", ("--api-key-file", self.api), None),
        )):
            with self.subTest(operation=action, selection=selection):
                folder = self.root / str(index)
                folder.mkdir(mode=0o700)
                window.values["catalog"].set(str(self.catalog))
                window.values["directory"].set(str(folder))
                if selection:
                    window.values["model"].set(selection)
                with patch("tkinter.messagebox.askokcancel", return_value=True) as confirm:
                    window.actions[action].invoke()
                    self.idle(window)
                self.assertNotIn(self.api.read_text(), window.status.get() + str(confirm.call_args))
                self.assertNotEqual(window.status.get(), panel.FAILED)
                if action == "validate":
                    self.model_command(action)
                    confirm.assert_not_called()
                    self.assertIn(fixture()["default_provider"], window.status.get())
                    self.assertEqual(list(folder.iterdir()), [])
                    continue
                confirm.assert_called_once()
                self.assertEqual(confirm.call_args.kwargs["default"], "cancel")
                self.assertEqual(sorted(json.loads(log.read_bytes())["status"]
                                        for log in folder.glob("operation-*.json")), ["STARTED", "VERIFIED"])
                output = folder / "cli.json"
                self.model_command(action, *options, "--output", output)
                result = Path(window.values["auth" if action == "prepare-auth" else "catalog"].get())
                self.assertEqual(result.parent, folder)
                for path in (result, output):
                    self.assertEqual(path.stat().st_mode & 0o777, 0o600)
                if action == "prepare-auth":
                    # Случайные ключи пространства кэша обязаны различаться.
                    left, right = (json.loads(panel.bootstrap.read_private_auth(path)) for path in (result, output))
                    self.assertNotEqual(left.pop("cache_namespace_key"), right.pop("cache_namespace_key"))
                    self.assertTrue(left == right)
                else:
                    self.assertEqual(result.read_bytes(), output.read_bytes())
                    self.assertEqual(panel.model.configuration(result), panel.model.configuration(output))
        self.assertEqual(json.loads(self.catalog.read_bytes()), fixture())
        self.kubectl.assert_not_called()
