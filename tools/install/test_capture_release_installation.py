"""Проверки readback установки для периодического обнаружения релизов."""
import json
from pathlib import Path
import tempfile
import unittest

from capture_release_installation import WORKLOADS, capture, save_snapshot
from deployment_profile import Rejected

TARGET = {"cluster_uid": "10000000-0000-0000-0000-000000000001",
          "namespace_uid": "10000000-0000-0000-0000-000000000002"}
HEADS = {"control-plane": 20261210000200, "internal-rpc-authority": 20261115000200,
         "email-bridge": 20260905000200}
NAMES = {"control_plane": "control-plane", "internal_rpc_authority": "internal-rpc-authority",
         "email_bridge": "email-bridge"}


class InstallationState:
    """Отвечает только на допустимые запросы чтения тестовой установки."""
    def __init__(self):
        self.workload_calls = 0
        self.schema_calls = []
        self.changed_profile = False
        self.profile = "web-only"
        self.changed_resource_version = False
        self.changed_schema = False
        self.empty_schema = False
        self.invalid_schema = False
        self.namespace_calls = 0
        self.changed_namespace = False
        self.zero_replicas = False
        self.wrong_namespace = False

    def call(self, args):
        if args[:2] == ["get", "namespace"]:
            name = args[2]
            uid = TARGET["cluster_uid"] if name == "kube-system" else TARGET["namespace_uid"]
            if name == "kodex-system":
                self.namespace_calls += 1
                if self.wrong_namespace or (self.changed_namespace and self.namespace_calls == 2):
                    uid = TARGET["cluster_uid"]
            return json.dumps({"metadata": {"name": name, "uid": uid}}).encode()
        if args[:4] == ["-n", "kodex-system", "get", "deployments"]:
            assert tuple(args[4:-2]) == WORKLOADS
            self.workload_calls += 1
            rows = []
            for ordinal, name in enumerate(WORKLOADS, start=1):
                profile = "web-with-mattermost" if self.changed_profile and ordinal == 1 else self.profile
                replicas = 0 if self.zero_replicas and ordinal == 1 else 2
                rv = "opaque-new" if self.changed_resource_version and self.workload_calls == 2 else "opaque-old"
                labels = {"app.kubernetes.io/part-of": "kodex", "kodex.dev/profile": profile}
                status = {field: replicas for field in ("replicas", "updatedReplicas", "readyReplicas", "availableReplicas")}
                rows.append({"kind": "Deployment", "apiVersion": "apps/v1",
                             "metadata": {"namespace": "kodex-system", "name": name, "generation": 2,
                                          "resourceVersion": rv, "labels": labels,
                                          "uid": f"10000000-0000-0000-0000-{ordinal:012d}"},
                             "spec": {"replicas": replicas, "template": {"metadata": {"labels": labels}}},
                             "status": status | {"observedGeneration": 2}})
            return json.dumps({"kind": "List", "items": list(reversed(rows))}).encode()
        assert args[:3] == ["-n", "kodex-system", "exec"]
        assert args[-1] == "SELECT max(version_id) FROM public.goose_db_version WHERE is_applied"
        database = args[args.index("-d") + 1]
        assert args[3] == ("email-bridge-postgresql-0" if database == "email_bridge" else "kodex-postgresql-0")
        component = NAMES[database]
        found = HEADS[component]
        if self.changed_schema and self.schema_calls.count(component):
            found += 1
        self.schema_calls.append(component)
        if self.empty_schema:
            return b"\n"
        if self.invalid_schema:
            return b"9007199254740992\n"
        return f"{found}\n".encode()


class CaptureReleaseInstallationTest(unittest.TestCase):
    def test_reads_actual_schema_versions_and_does_not_infer_a_release_tag(self):
        state = InstallationState()
        self.assertEqual(capture(state, TARGET), {"profile": "web-only", "schemaHeads": HEADS, "tag": None})
        self.assertEqual(state.schema_calls, list(HEADS) * 2)
        self.assertEqual(state.workload_calls, 2)

    def test_rejects_retired_profile_even_if_all_workloads_match(self):
        state = InstallationState()
        state.profile = "web-with-mattermost"
        with self.assertRaisesRegex(Rejected, "^RELEASE_SNAPSHOT_PROFILE_REJECTED$"):
            capture(state, TARGET)
        self.assertEqual(state.schema_calls, [])

    def test_mismatch_refuses_the_snapshot(self):
        for section, diagnostic in (
            ("wrong_namespace", "RELEASE_SNAPSHOT_TARGET_MISMATCH"),
            ("changed_namespace", "RELEASE_SNAPSHOT_TARGET_MISMATCH"),
            ("changed_profile", "RELEASE_SNAPSHOT_PROFILE_REJECTED"),
            ("zero_replicas", "RELEASE_SNAPSHOT_PROFILE_REJECTED"),
            ("changed_resource_version", "RELEASE_SNAPSHOT_CHANGED"),
            ("changed_schema", "RELEASE_SNAPSHOT_CHANGED"),
            ("empty_schema", "LIVE_SCHEMA_DRIFT"),
            ("invalid_schema", "LIVE_SCHEMA_DRIFT"),
        ):
            with self.subTest(section=section):
                state = InstallationState()
                setattr(state, section, True)
                with self.assertRaisesRegex(Rejected, f"^{diagnostic}$"):
                    capture(state, TARGET)
                if section == "wrong_namespace":
                    self.assertEqual(state.schema_calls, [])

    def test_same_file_is_idempotent_and_existing_file_is_preserved(self):
        snapshot = capture(InstallationState(), TARGET)
        with tempfile.TemporaryDirectory() as temporary:
            output = Path(temporary) / "installation-release.json"
            first_digest = save_snapshot(output, snapshot)
            original = output.stat()
            self.assertEqual(original.st_mode & 0o777, 0o600)
            self.assertEqual(save_snapshot(output, snapshot), first_digest)
            self.assertEqual(output.stat().st_ino, original.st_ino)
            with self.assertRaisesRegex(Rejected, "^RELEASE_SNAPSHOT_OUTPUT_CONFLICT$"):
                save_snapshot(output, snapshot | {"profile": "web-with-mattermost"})
            self.assertEqual(json.loads(output.read_text()), snapshot)
            alias = output.with_name("alias.json")
            alias.symlink_to(output)
            with self.assertRaises(OSError):
                save_snapshot(alias, snapshot)


if __name__ == "__main__":
    unittest.main()
