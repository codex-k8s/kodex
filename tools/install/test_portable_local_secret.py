"""Диспетчер локального обслуживания с подменёнными исполнителем и чтением имён."""

from contextlib import contextmanager
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import portable_local_secret as panel

SOURCE = "1" * 40


@contextmanager
def target(fields):
    yield {"context": fields["context"], "kubeconfig": "snapshot"}, ({}, "cluster", SOURCE)


class LocalSecretTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.fields = dict(context="test", directory=temp.name, name="example", step=panel.STEPS["reset"])
        self.pins = {"kube-system": "cluster", "identity": "login", "kodex-system": "system:12"}
        self.current = {"kube-system": "cluster", "identity": "login"}
        self.lost = False
        self.refused = False
        self.effects = 0
        self.version = "11"
        for stub in (patch.object(panel, "target", target),
                     patch.object(panel, "invoke", side_effect=self.cli),
                     patch.object(panel.wizard, "kubectl", side_effect=self.readback)):
            stub.start()
            self.addCleanup(stub.stop)

    def cli(self, argv, timeout, *, kubeconfig, keep):
        self.assertEqual(kubeconfig, "snapshot")
        self.assertEqual(argv[:7], ["bash", "tools/dev/runtime-secret-maintenance.sh", "--context", "test",
                                    "--expected-sha", SOURCE, "--mode"])
        mode = argv[7]
        if mode == "reset":
            if "--inspect" in argv:
                self.assertEqual(argv[8:], ["--inspect"])
                return json.dumps(self.pins).encode() + b"\nRuntime secret maintenance completed\n"
            self.assertEqual(argv[8:], ["--reviewed-sha256", panel.digest(self.pins),
                                        "--confirm", "DELETE-KODEX-LOCAL-DATA"])
        else:
            path = Path(argv[-1])
            if mode == "plan":
                snapshot = {"cluster": {"clusterUID": "cluster"}, "writer": {"replicas": 1},
                            "secret": {"name": "example", "uid": "object", "resourceVersion": self.version}}
                panel.wizard.write_json(path, dict(version=1, source=SOURCE, tree="tree", snapshot=snapshot,
                                                   state="PLANNED", restored=False))
                return
            self.assertEqual(mode, "apply")
            self.assertEqual(argv[argv.index("--reviewed-sha256") + 1], panel.wizard.checksum(path.read_bytes()))
            data = panel.wizard.read_json(path)
            if "--inspect" in argv:
                if data["state"] == "PLANNED":
                    return b"Runtime secret deletion was not attempted\nRuntime secret maintenance completed\n"
                self.assertEqual(data["state"], "COMPLETE")
                return
            if self.refused:
                raise panel.wizard.Rejected("guard")
            panel.wizard.write_json(path, dict(data, state="COMPLETE", restored=True), replace=True)
        self.effects += 1
        if self.lost:
            raise TimeoutError()

    def readback(self, config, *args):
        self.assertEqual(args, ("get", "namespaces", "-o", "json"))
        return {"items": [{"metadata": {"name": key, "uid": value}} for key, value in self.current.items()]}

    def test_reset_requires_explicit_review_and_stable_uid(self):
        check = panel.execute("review", self.fields)
        self.assertIn("system:12", check.details)
        self.pins["kodex-system"] = "replacement:13"
        for review in (check, None):
            with self.assertRaises(panel.wizard.Rejected):
                panel.execute("apply", self.fields, review)
        self.assertEqual(self.effects, 0)

    def test_reset_does_not_confirm_changed_identity_or_retry(self):
        check = panel.execute("review", self.fields)
        self.lost = True
        with self.assertRaises(TimeoutError):
            panel.execute("apply", self.fields, check)
        self.current["identity"] = "other"
        self.assertIn("не завершена", panel.execute("readback", self.fields))
        with self.assertRaises(panel.wizard.Rejected):
            panel.execute("apply", self.fields, check)
        self.current["identity"] = "login"
        self.assertIn("совпадают", panel.execute("readback", self.fields))
        self.assertEqual(self.effects, 1)

    def test_orphan_requires_exact_private_plan_and_readback(self):
        self.fields["step"] = panel.STEPS["orphan"]
        review = panel.execute("review", self.fields)
        self.version = "12"
        with self.assertRaises(panel.wizard.Rejected):
            panel.execute("apply", self.fields, review)
        self.version = "11"
        self.assertIsInstance(panel.execute("apply", self.fields, review), panel.Pending)
        self.assertIn("подтверждено", panel.execute("readback", self.fields))
        self.assertEqual(self.effects, 1)

    def test_unresolved_attempt_blocks_another_plan_until_verified(self):
        self.fields["step"] = panel.STEPS["orphan"]
        review = panel.execute("review", self.fields)
        panel.execute("apply", self.fields, review)
        self.version = "12"
        other = panel.execute("review", self.fields)
        with self.assertRaises(panel.wizard.Rejected):
            panel.execute("apply", self.fields, other)
        self.assertIn("подтверждено", panel.execute("readback", self.fields))
        panel.execute("apply", self.fields, other)
        self.assertEqual(self.effects, 2)

    def test_new_review_after_verified_refusal(self):
        self.fields["step"] = panel.STEPS["orphan"]
        self.refused = True
        with self.assertRaises(panel.wizard.Rejected):
            panel.execute("apply", self.fields, panel.execute("review", self.fields))
        self.assertIn("не начиналось", panel.execute("readback", self.fields))
        self.assertEqual(self.effects, 0)
        self.refused = False
        panel.execute("apply", self.fields, panel.execute("review", self.fields))
        self.assertEqual(self.effects, 1)

    def test_partial_reset_requires_unmodified_second_target_and_new_review(self):
        self.pins["kodex-runtime"] = "work:9"
        self.lost = True
        with self.assertRaises(TimeoutError):
            panel.execute("apply", self.fields, panel.execute("review", self.fields))
        del self.pins["kodex-runtime"]
        self.current["kodex-system"] = "system"
        self.pins["kodex-system"] = "changed:13"
        self.assertIn("не завершена", panel.execute("readback", self.fields))
        self.pins["kodex-system"] = "system:12"
        self.assertIn("только kodex-runtime", panel.execute("readback", self.fields))
        self.assertEqual(self.effects, 1)
        self.lost = False
        panel.execute("apply", self.fields, panel.execute("review", self.fields))
        self.assertEqual(self.effects, 2)

    def test_permission_denied(self):
        with patch.object(panel, "invoke", side_effect=panel.wizard.Rejected("guard")):
            with self.assertRaises(panel.wizard.Rejected):
                panel.execute("review", self.fields)
        self.assertEqual(self.effects, 0)
