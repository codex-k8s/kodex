"""Проверка начальной настройки на синтетических объектах CLI без сети и реального ключа."""

import copy
import importlib.util
import json
import os
import subprocess
import sys
from pathlib import Path
from unittest.mock import patch

import portable_provider as panel
from test_model_provider import fixture, registration_fixture
from test_portable_kubernetes import DesktopFixture

spec = importlib.util.spec_from_file_location("provider_fixtures",
    panel.wizard.ROOT / "scripts/tests/provider-bootstrap-test.py")
cli = importlib.util.module_from_spec(spec)
spec.loader.exec_module(cli)


class Context:
    def call(self, argv, payload=None):
        if argv == ["config", "current-context"]:
            return b"synthetic\n"
        return super().call(argv, payload)


class Fresh(Context, cli.SeedMemory):
    pass


class Current(Context, cli.Memory):
    """Модель штатных Secret и CAS дополняет прежнюю оснастку записью метаданных."""

    def __init__(self):
        super().__init__(cli.stored())
        self.configmap = None

    def owner_state(self):
        return "CURRENT"

    def get(self, kind, name, namespace="kodex-runtime", absent=False):
        if kind == "configmap":
            return copy.deepcopy(self.configmap)
        return super().get(kind, name, namespace, absent)

    def call(self, argv, payload=None):
        if payload and json.loads(payload)["kind"] == "ConfigMap":
            self.effects.append("metadata")
            self.configmap = json.loads(payload)
            self.configmap["metadata"]["resourceVersion"] = "12"
            return b""
        return super().call(argv, payload)

    metadata = cli.p.Operator.metadata


class ProviderFixture(DesktopFixture):
    def setUp(self):
        super().setUp()
        self.catalog = self.root / "base.json"
        self.catalog.write_text(json.dumps(fixture()))
        self.registration = self.root / "registration.json"
        self.registration.write_text(json.dumps(registration_fixture()))
        self.api = panel.temporary_file(self.root, "api", b"synthetic-provider-material")
        self.auth = panel.temporary_file(self.root, "auth", cli.RAW.replace(b"material", b"replacement"))
        self.kube = panel.temporary_file(self.root, "connection", b"synthetic")
        self.fields = dict(catalog=str(self.catalog), registration=str(self.registration), directory=str(self.root),
                           context="synthetic", kubeconfig=str(self.kube), revision="b" * 40, addresses="8.8.8.8/32",
                           model=panel.MODELS[0], api_key=str(self.api), account=cli.KEY, auth=str(self.auth),
                           policy=panel.POLICIES[0])
        view = dict(contexts=[dict(name="synthetic")], clusters=[dict(cluster=dict(server="https://synthetic.invalid"))],
                    users=[dict(user={})])
        view["current-context"] = "synthetic"
        kubectl = patch.object(panel.wizard, "kubectl_bytes", return_value=json.dumps(view).encode())
        self.kubectl = kubectl.start()
        self.addCleanup(kubectl.stop)

    def model_command(self, action, *options, accepted=True):
        command = [sys.executable, "-B", panel.model.__file__, action, "--configuration", self.catalog, *options]
        result = subprocess.run(command, cwd=self.root, timeout=10, capture_output=True, check=False)
        self.assertNotIn(self.api.read_bytes(), result.stdout + result.stderr)
        self.assertEqual(result.returncode, 0 if accepted else 1)


class Provider(ProviderFixture):
    def test_validate_auth_rejects_replaced_key_and_private_permissions(self):
        message, _ = panel.catalog("validate", self.fields)
        self.assertIn(fixture()["default_model"], message)
        review = panel.catalog("prepare-auth", self.fields)
        self.assertNotIn("synthetic-provider-material", review.details)
        self.api.write_bytes(b"synthetic-replacement")
        with self.assertRaises(panel.wizard.Rejected):
            panel.catalog("prepare-auth", self.fields, review)
        self.api.chmod(0o644)
        with self.assertRaises(panel.wizard.Rejected):
            panel.catalog("prepare-auth", self.fields)
        self.api.chmod(0o600)
        _, path = panel.catalog("prepare-auth", self.fields, panel.catalog("prepare-auth", self.fields))
        raw = panel.bootstrap.read_private_auth(path)
        self.assertEqual(panel.bootstrap.bootstrap_key(raw), cli.KEY)
        self.assertEqual(json.loads(raw)["API_KEY"], self.api.read_text())
        self.assertEqual(Path(path).stat().st_mode & 0o777, 0o600)
        with self.assertRaises(panel.wizard.Rejected):
            panel.catalog("prepare-auth", self.fields)
        self.kubectl.assert_not_called()

    def test_preset_keeps_routes_and_registration_uses_cli_validator(self):
        for mode, provider in (("preset-zai-coding-plan", "zai-coding-plan"),
                               ("prepare-registration", "candidate-gateway")):
            folder = self.root / mode
            folder.mkdir(mode=0o700)
            fields = dict(self.fields, directory=str(folder))
            review = panel.catalog(mode, fields)
            self.assertIn(provider, review.details)
            _, target = panel.catalog(mode, fields, review)
            result = panel.model.configuration(target)
            self.assertEqual(result["providers"][:-1], fixture()["providers"])
            self.assertEqual(result["providers"][-1]["provider_id"], provider)
            self.assertEqual(result["default_provider"], fixture()["default_provider"])
            self.assertEqual(json.loads(self.catalog.read_bytes()), fixture())
        self.kubectl.assert_not_called()

    def test_fresh_seed_lost_response_and_authoritative_retry(self):
        operator = Fresh(cli.stored())
        fields = dict(self.fields, account="")
        with patch.object(panel, "Operator", return_value=operator):
            self.assertIn("отложено", panel.connection("verify-metadata", fields)[0])
            review = panel.connection("seed", fields)
            self.assertIn(cli.KEY, review.details)
            self.assertNotIn("replacement", review.details)
            operator.unknown = True
            with self.assertRaises(cli.p.Rejected):
                panel.connection("seed", fields, review)
            self.assertEqual(operator.effects, [("create", "Secret")])
            operator.unknown = False
            message, _ = panel.connection("seed", fields, panel.connection("seed", fields))
            self.assertEqual(operator.effects, [("create", "Secret"), ("create", "ConfigMap")])
            self.assertEqual(message + " Выбранный файл совпадает.", panel.connection("verify-metadata", fields)[0])
            self.assertEqual(operator.configmap["data"]["contentSHA256"], cli.p.digest(self.auth.read_bytes()))
            self.assertNotIn("replacement", message)
            for record in self.root.glob("operation-*.json"):
                self.assertEqual(set(json.loads(record.read_bytes())), {"action", "revision", "status"})

    def test_seed_cannot_become_recovery_or_select_another_namespace(self):
        operator = Fresh(cli.stored())
        with patch.object(panel, "Operator", return_value=operator):
            review = panel.connection("seed", self.fields)
            operator.epoch = operator.epoch[:-1] + "2"
            with self.assertRaises(panel.wizard.Rejected):
                panel.connection("seed", self.fields, review)
            with patch.object(operator, "owner_state", return_value="CURRENT"):
                with self.assertRaises(cli.p.Rejected):
                    operator.seed(self.auth, expected_epoch=operator.epoch)
        self.assertFalse(operator.effects)

    def test_current_recovery_preserves_key_until_explicit_import_and_rejects_drift(self):
        operator = Current()
        with patch.object(panel, "Operator", return_value=operator):
            self.assertIn("Сохранить", panel.connection("recover", self.fields).details)
            safe = dict(self.fields, auth="/nonexistent")
            panel.connection("import", safe, panel.connection("import", safe))
            self.assertEqual(operator.effects, ["metadata"])
            self.assertIn("отличается", panel.connection("verify-metadata", self.fields)[0])
            self.assertIn("версией 1", panel.connection("verify-metadata", dict(self.fields, auth=""))[0])
            fields = dict(self.fields, policy=panel.POLICIES[1])
            approved = panel.connection("import", fields)
            initial = copy.deepcopy(operator.state)
            operator.state["version"] += 1
            with self.assertRaises(panel.wizard.Rejected):
                panel.connection("import", fields, approved)
            with self.assertRaises(cli.p.Rejected):
                operator.reconcile(cli.KEY, self.auth, expected=initial)
            self.assertEqual(operator.effects, ["metadata"])
            message, _ = panel.connection("import", fields, panel.connection("import", fields))
            self.assertIn("версией 3", message)
            self.assertEqual(operator.effects, ["metadata", "create", "cas", "metadata"])
            self.assertEqual(operator.state["credential"], operator.configmap["data"])
            self.assertEqual(operator.state["credential"]["contentSHA256"], cli.p.digest(self.auth.read_bytes()))
            panel.connection("import", fields, panel.connection("import", fields))
            self.assertEqual(operator.state["version"], 3)
            operator.state["credential"]["contentSHA256"] = "c" * 64
            with self.assertRaises(panel.bootstrap.Rejected):
                panel.connection("verify-metadata", fields)

    def test_metadata_change_after_creation_is_not_overwritten(self):
        operator = Fresh(cli.stored())
        def changed():
            operator.configmap = {"metadata": {"resourceVersion": "23"}, "data": {}}
        operator.before_metadata = changed
        with patch.object(panel, "Operator", return_value=operator):
            review = panel.connection("seed", self.fields)
            with self.assertRaises(panel.bootstrap.Rejected):
                panel.connection("seed", self.fields, review)
        self.assertEqual(operator.effects, [("create", "Secret")])
        self.assertEqual(operator.configmap["metadata"]["resourceVersion"], "23")

    def test_authority_denial_and_wrong_provider_do_not_trigger_fallback(self):
        with patch.object(panel, "run", side_effect=PermissionError("denied")) as command:
            with self.assertRaises(PermissionError):
                panel.connection("verify-metadata", dict(self.fields, account=""))
            argv = command.call_args.args[0]
            self.assertEqual(argv[:2], ["kubectl", "--kubeconfig"])
            self.assertNotEqual(argv[2], str(self.kube))
            self.assertNotIn("replacement", repr(command.call_args))
        operator = Current()
        with patch.object(panel, "Operator", return_value=operator):
            operator.state["definitionKey"] = "opencode-other"
            with self.assertRaises(panel.bootstrap.Rejected):
                panel.connection("import", dict(self.fields, policy=panel.POLICIES[1]))
        self.assertFalse(operator.effects)

    def test_cancel_before_write_and_safe_error(self):
        window = panel.ProviderPanel(self.window(), "synthetic", str(self.kube))
        for key in ("directory", "catalog", "api_key"):
            window.values[key].set(self.fields[key])
        with patch("tkinter.messagebox.askokcancel", return_value=False) as confirm:
            window.actions["prepare-auth"].invoke()
            self.idle(window)
            self.assertEqual(confirm.call_args.kwargs["default"], "cancel")
            self.assertNotIn("synthetic-provider-material", str(confirm.call_args))
            self.assertFalse((self.root / "model-provider-auth.json").exists())
            self.assertFalse(list(self.root.glob("operation-*.json")))
        window.values["mode"].set(panel.SECTIONS[1])
        with patch.object(panel, "run", side_effect=PermissionError("synthetic-private-diagnostic")):
            window.actions["verify-metadata"].invoke()
            self.idle(window)
            self.assertEqual(window.status.get(), panel.FAILED)

    def test_catalog_rejects_pipe_without_writer(self):
        fifo = self.root / "pipe"
        os.mkfifo(fifo, 0o600)
        # Ни одна проверка формата файла не должна ожидать отправителя.
        with self.assertRaises((ValueError, panel.wizard.Rejected)):
            panel.catalog("validate", dict(self.fields, catalog=str(fifo)))
        self.model_command("prepare-auth", "--api-key-file", fifo, "--output", self.root / "absent", accepted=False)
        self.assertFalse((self.root / "absent").exists())
        self.model_command("prepare-auth", "--api-key-file", self.api, "--output", fifo, accepted=False)
        with self.assertRaises(panel.bootstrap.Rejected):
            panel.bootstrap.read_private_auth(fifo)
        self.catalog = fifo
        self.model_command("validate", accepted=False)
