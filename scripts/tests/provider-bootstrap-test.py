#!/usr/bin/env python3
"""Изолированная оснастка publisher: Kubernetes/SQL здесь синтетические."""
import base64
from contextlib import redirect_stdout
import copy
import importlib.util
import io
import json
from pathlib import Path
import sys
import tempfile
import unittest
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[2]
spec = importlib.util.spec_from_file_location("publisher", ROOT / "tools/install/provider-bootstrap.py")
p = importlib.util.module_from_spec(spec)
spec.loader.exec_module(p)
RAW = b'{"auth_mode":"gateway-api-key","provider_definition_key":"opencode-test-gateway","API_KEY":"synthetic-provider-material","cache_namespace_key":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}'
ACCOUNT = "pacc_bootstrap_fixture"
KEY = "default-opencode-test-gateway"


def stored(raw=RAW):
    value = p.manifest(ACCOUNT, KEY, raw)
    value["metadata"].update(uid="10000000-0000-4000-8000-000000000001", resourceVersion="7")
    return value


class Memory(p.Operator):
    def __init__(self, secret):
        super().__init__("synthetic", KEY)
        self.secrets = {secret["metadata"]["name"]: copy.deepcopy(secret)}
        self.state = dict(accountRef=ACCOUNT, definitionKey="opencode-test-gateway", version=1, state="AUTHORIZED", enabled=True,
                          credentialRef="pcr_initialfixture", credential=p.descriptor(secret))
        self.effects = []
        self.conflict = False
        self.unknown = False

    def namespace_epoch(self):
        return "30000000-0000-4000-8000-000000000001"

    def snapshot(self, key):
        return copy.deepcopy(self.state)

    def get(self, kind, name, namespace="kodex-runtime", absent=False):
        return copy.deepcopy(self.secrets.get(name))

    def call(self, argv, payload=None):
        if argv[0] != "create":
            raise AssertionError("unexpected effect")
        value = json.loads(payload)
        name = value["metadata"]["name"]
        assert name not in self.secrets
        value["metadata"].update(uid="20000000-0000-4000-8000-000000000001", resourceVersion="8")
        self.secrets[name] = value
        self.effects.append("create")
        if self.unknown:
            raise p.Rejected("unknown")
        return b""

    def sql(self, name, values):
        assert name == "reconcile-provider-account.sql"
        self.effects.append("cas")
        if self.conflict:
            raise p.Rejected("stale")
        assert values["expected_version"] == self.state["version"]
        assert values["definition_key"] == self.state["definitionKey"]
        self.state.update(version=self.state["version"] + 1, credentialRef=values["credential_ref"], credential={
            "secretName": values["secret_name"], "secretUID": values["secret_uid"],
            "secretResourceVersion": values["secret_resource_version"], "contentSHA256": values["content_sha256"]})
        return True

    def metadata(self, snapshot):
        assert snapshot["credential"] == self.state["credential"]
        self.effects.append("metadata")


class Tests(unittest.TestCase):
    def test_explicit_deferred_modes_accept_confirmed_absence_only(self):
        for mode in ("verify-metadata", "recover"):
            for case in ("absent", "read-failure", "configured"):
                args = ["provider-bootstrap.py", mode, "--context", "synthetic"]
                if case != "configured":
                    args += ["--allow-absent"]
                with self.subTest(mode=mode, case=case), patch.object(sys, "argv", args), \
                        patch.object(p, "Operator") as factory, redirect_stdout(io.StringIO()) as output:
                    operator = factory.return_value
                    operator.call.return_value = b"synthetic\n"
                    operator.get.return_value = None
                    if case == "read-failure":
                        operator.get.side_effect = p.Rejected("synthetic read failure")
                    if case == "absent":
                        self.assertEqual(p.main(), 0)
                        self.assertEqual(output.getvalue(), "DEFERRED\n")
                    else:
                        with self.assertRaises(p.Rejected):
                            p.main()
                        self.assertEqual(output.getvalue(), "")
                    operator.call.assert_called_once_with(["config", "current-context"])
                    operator.get.assert_called_once_with("configmap", p.META, "kodex-system", absent=True)
                    operator.recover.assert_not_called()

    def legacy(self):
        value = stored()
        value["metadata"]["name"] = "runtime-provider-openai-default-r1"
        value["metadata"]["labels"] = {"app.kubernetes.io/managed-by": "kodex-install"}
        value["data"]["auth.sha256"] = base64.b64encode((p.digest(RAW) + "\n").encode()).decode()
        return value

    def test_exact_canonical_and_rejections(self):
        value = stored()
        pins = p.descriptor(value)
        self.assertEqual(p.validate(value, pins, ACCOUNT, KEY), (RAW, True))
        for field, replacement in (("secretUID", "20000000-0000-4000-8000-000000000002"),
                                   ("secretResourceVersion", "9"), ("contentSHA256", "b" * 64)):
            with self.subTest(field=field), self.assertRaises(p.Rejected):
                p.validate(value, {**pins, field: replacement}, ACCOUNT, KEY)
        for edit in (lambda x: x["metadata"]["labels"].update({"app.kubernetes.io/managed-by": "unknown"}),
                     lambda x: x["metadata"]["annotations"].update({p.PREFIX + "account-ref": "pacc_foreignfixture"}),
                     lambda x: x["data"].update({"auth.sha256": base64.b64encode((p.digest(RAW) + "\n").encode()).decode()})):
            changed = copy.deepcopy(value)
            edit(changed)
            with self.assertRaises(p.Rejected):
                p.validate(changed, pins, ACCOUNT, KEY)

    def test_unowned_old_snapshot_is_rejected_without_effects(self):
        old = self.legacy()
        with self.assertRaises(p.Rejected):
            p.validate(old, p.descriptor(old), ACCOUNT, KEY)
        operator = Memory(old)
        with self.assertRaises(p.Rejected):
            operator.reconcile(KEY)
        self.assertEqual(operator.effects, [])
        self.assertEqual(operator.secrets[old["metadata"]["name"]], old)

    def seed(self):
        value = p.seed_manifest("30000000-0000-4000-8000-000000000001", RAW)
        value["metadata"].update(uid="10000000-0000-4000-8000-000000000001", resourceVersion="7")
        return value

    def test_current_selection_not_downgraded_by_old_file(self):
        operator = Memory(stored())
        operator.reconcile(KEY, "/nonexistent-stale-input", preserve_current=True)
        self.assertEqual(operator.effects, ["metadata"])

    def test_stale_cas_preserves_old_revision_and_created_object(self):
        operator = Memory(self.seed())
        before = copy.deepcopy(operator.state)
        operator.conflict = True
        with self.assertRaises(p.Rejected):
            operator.reconcile(KEY)
        self.assertEqual(operator.state, before)
        self.assertEqual(len(operator.secrets), 2)
        self.assertNotIn("metadata", operator.effects)

    def test_lost_create_ack_next_attempt_reads_existing_without_second_create(self):
        operator = Memory(self.seed())
        operator.unknown = True
        with self.assertRaises(p.Rejected):
            operator.reconcile(KEY)
        operator.unknown = False
        operator.reconcile(KEY)
        self.assertEqual(operator.effects.count("create"), 1)

    def test_explicit_import_uses_private_material(self):
        operator = Memory(stored())
        with tempfile.TemporaryDirectory() as directory:
            file = Path(directory) / "auth.json"
            file.write_bytes(RAW.replace(b"material", b"new-material"))
            file.chmod(0o644)
            with self.assertRaises(p.Rejected):
                operator.reconcile(KEY, str(file))
            file.chmod(0o600)
            operator.reconcile(KEY, str(file))
            self.assertEqual(operator.state["version"], 2)

    def test_gateway_recovery_and_import_bind_exact_definition(self):
        key = "default-opencode-test-gateway"
        raw = b'{"auth_mode":"gateway-api-key","provider_definition_key":"opencode-test-gateway","API_KEY":"synthetic-gateway-key"}'
        secret = p.seed_manifest("30000000-0000-4000-8000-000000000001", raw)
        secret["metadata"].update(uid="10000000-0000-4000-8000-000000000001", resourceVersion="7")
        operator = Memory(secret)
        operator.bootstrap_account_key = key
        operator.state["definitionKey"] = "opencode-test-gateway"
        operator.reconcile(key)
        self.assertEqual(operator.effects, ["create", "cas", "metadata"])
        operator.effects.clear()
        operator.reconcile(key)
        self.assertEqual(operator.effects, ["metadata"])
        with tempfile.TemporaryDirectory() as directory:
            file = Path(directory) / "auth.json"
            file.write_bytes(raw.replace(b"gateway-key", b"new-gateway-key"))
            file.chmod(0o600)
            operator.reconcile(key, str(file))
            self.assertEqual(operator.state["version"], 3)

    def test_cross_provider_auth_rejected_before_effects(self):
        for definition in ("opencode-other-gateway", "openai-codex"):
            operator = Memory(stored())
            operator.state["definitionKey"] = definition
            with self.assertRaises(p.Rejected):
                operator.reconcile(KEY)
            self.assertEqual(operator.effects, [])
        with self.assertRaises(p.Rejected):
            p.require_definition(b'{"auth_mode":"gateway-api-key","provider_definition_key":"opencode-test-gateway","API_KEY":"synthetic-gateway-key"}', "openai-codex")

    def test_snapshot_reads_selected_definition_and_rejects_unsupported(self):
        class Snapshot(p.Operator):
            def sql(self, name, values):
                self.last = (name, values)
                return self.rows
        operator = Snapshot("synthetic")
        operator.rows = [Memory(stored()).state]
        for definition in ("opencode-other-gateway", "opencode-test-gateway"):
            operator.rows[0]["definitionKey"] = definition
            self.assertEqual(operator.snapshot(KEY)["definitionKey"], definition)
        for rows in ([], operator.rows * 2, [{**operator.rows[0], "definitionKey": "unsupported"}], [{**operator.rows[0], "definitionKey": "openai-codex"}]):
            operator.rows = rows
            with self.assertRaises(p.Rejected):
                operator.snapshot(KEY)


class SeedMemory(p.Operator):
    def __init__(self, old):
        super().__init__("synthetic", KEY)
        self.epoch = "30000000-0000-4000-8000-000000000001"
        self.secrets = {old["metadata"]["name"]: copy.deepcopy(old)}
        self.configmap = None
        self.resources = {}
        self.status = {"owners": 0, "organizations": 0, "accounts": 0}
        self.effects = []
        self.unknown = False
        self.before_metadata = None

    def get(self, kind, name, namespace="kodex-runtime", absent=False):
        if kind == "namespace":
            return {"metadata": {"uid": self.epoch}}
        if kind == "secret":
            return copy.deepcopy(self.secrets.get(name))
        if kind == "configmap":
            return copy.deepcopy(self.configmap)
        return self.resources.get((kind, name))

    def sql(self, name, values):
        assert name == "provider-bootstrap-owner-state.sql"
        if self.status is None:
            raise p.Rejected("unavailable")
        return self.status

    def call(self, argv, payload=None):
        obj = json.loads(payload)
        name = obj["metadata"]["name"]
        self.effects.append((argv[0], obj["kind"]))
        if obj["kind"] == "Secret":
            assert argv[0] == "create" and name not in self.secrets
            obj["metadata"].update(uid="40000000-0000-4000-8000-000000000001", resourceVersion="12")
            self.secrets[name] = obj
            if self.before_metadata:
                self.before_metadata()
            if self.unknown:
                raise p.Rejected("unknown")
        else:
            if argv[0] == "replace":
                assert obj["metadata"]["resourceVersion"] == self.configmap["metadata"]["resourceVersion"]
            obj["metadata"]["resourceVersion"] = "13"
            self.configmap = obj
        return b""

    def reconcile(self, key, *args):
        assert key == KEY and not args
        self.effects.append(("recover", "CURRENT"))


class SeedTests(unittest.TestCase):
    def setUp(self):
        self.directory = tempfile.TemporaryDirectory()
        self.addCleanup(self.directory.cleanup)
        self.input = Path(self.directory.name) / "auth.json"
        self.raw = RAW.replace(b"material", b"fresh-material")
        self.input.write_bytes(self.raw)
        self.input.chmod(0o600)
        self.old = Tests().legacy()

    def test_fresh_seed_ignores_old_r1_and_partial_metadata(self):
        for partial in (False, True):
            with self.subTest(partial=partial):
                operator = SeedMemory(self.old)
                if partial:
                    operator.configmap = {"metadata": {"resourceVersion": "10"}, "data": p.descriptor(self.old)}
                operator.seed(str(self.input))
                self.assertEqual(operator.secrets[self.old["metadata"]["name"]], self.old)
                pins = operator.configmap["data"]
                selected = operator.secrets[pins["secretName"]]
                self.assertEqual(base64.b64decode(selected["data"]["auth.json"]), self.raw)
                self.assertEqual(pins["contentSHA256"], p.digest(self.raw))
                self.assertNotEqual(pins["secretName"], self.old["metadata"]["name"])
                operator.effects.clear()
                operator.seed(str(self.input))
                self.assertEqual(operator.effects, [])

    def test_changed_input_creates_new_name_without_rewrite(self):
        operator = SeedMemory(self.old)
        operator.seed(str(self.input))
        first = copy.deepcopy(operator.secrets)
        self.input.write_bytes(RAW.replace(b"material", b"second-material"))
        operator.seed(str(self.input))
        for name, secret in first.items():
            self.assertEqual(operator.secrets[name], secret)
        self.assertEqual(len(operator.secrets), 3)

    def test_current_owner_wins_without_reading_stale_file(self):
        operator = SeedMemory(self.old)
        operator.resources[("deployment", "control-plane")] = {"metadata": {}}
        operator.status = {"owners": 1, "organizations": 1, "accounts": 2}
        operator.seed("/nonexistent-old-input")
        self.assertEqual(operator.effects, [("recover", "CURRENT")])

    def test_unreadable_pvc_or_started_cp_never_becomes_fresh(self):
        for pod, status in ((False, None), (True, {"owners": 0, "organizations": 0, "accounts": 0}),
                            (False, {"owners": 0, "organizations": 1, "accounts": 0})):
            operator = SeedMemory(self.old)
            operator.resources[("pvc", "data-kodex-postgresql-0")] = {"metadata": {}}
            if pod:
                operator.resources[("deployment", "control-plane")] = {"metadata": {}}
            operator.status = status
            with self.assertRaises(p.Rejected):
                operator.seed(str(self.input))
            self.assertEqual(operator.effects, [])

    def test_namespace_or_owner_change_stops_before_metadata(self):
        for change in ("epoch", "owner"):
            operator = SeedMemory(self.old)
            def drift():
                if change == "epoch":
                    operator.epoch = "50000000-0000-4000-8000-000000000001"
                else:
                    operator.resources[("deployment", "control-plane")] = {"metadata": {}}
                    operator.status = {"owners": 1, "organizations": 1, "accounts": 1}
            operator.before_metadata = drift
            with self.assertRaises(p.Rejected):
                operator.seed(str(self.input))
            self.assertIsNone(operator.configmap)
            self.assertEqual(operator.secrets[self.old["metadata"]["name"]], self.old)

    def test_unknown_create_is_not_retried(self):
        operator = SeedMemory(self.old)
        operator.unknown = True
        with self.assertRaises(p.Rejected):
            operator.seed(str(self.input))
        self.assertEqual(operator.effects, [("create", "Secret")])
        self.assertIsNone(operator.configmap)
        operator.unknown = False
        operator.seed(str(self.input))
        self.assertEqual(operator.effects.count(("create", "Secret")), 1)

    def test_occupied_new_name_with_wrong_epoch_rejected(self):
        operator = SeedMemory(self.old)
        forged = p.seed_manifest(operator.epoch, self.raw)
        forged["metadata"].update(uid="40000000-0000-4000-8000-000000000001", resourceVersion="12")
        forged["metadata"]["annotations"][p.SEED_EPOCH] = "50000000-0000-4000-8000-000000000001"
        operator.secrets[forged["metadata"]["name"]] = forged
        with self.assertRaises(p.Rejected):
            operator.seed(str(self.input))
        self.assertEqual(operator.effects, [])


if __name__ == "__main__":
    unittest.main()
