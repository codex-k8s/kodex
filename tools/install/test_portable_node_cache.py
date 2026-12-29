"""Проверка этапов кэша узлов без Docker, Kubernetes и компилятора Go."""

from contextlib import contextmanager
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import portable_node_cache as panel

UID = "11111111-1111-4111-8111-111111111111"
HASH = "1" * 64
SOURCE = "1" * 40


@contextmanager
def target(fields):
    yield {"context": fields["context"], "kubeconfig": "private-snapshot"}, ({}, UID, SOURCE)


class NodeCacheTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.folder = Path(temp.name)
        self.fields = dict(context="k3d-kodex", uid=UID, directory=temp.name)
        self.node = dict(name="k3d-kodex-agent-0", uid=UID, container="synthetic")
        self.effects = []
        self.remaining = 1
        self.lost = False
        for stub in (patch.object(panel, "target", target),
                     patch.object(panel.shutil, "which", return_value="/usr/bin/kubectl"),
                     patch.object(panel, "build_helper", return_value=HASH),
                     patch.object(panel, "cli", side_effect=self.cli)):
            stub.start()
            self.addCleanup(stub.stop)

    def cli(self, mode, args, *extra):
        self.assertIn("private-snapshot", args)
        if mode == "inspect":
            return dict(status="INSPECTED", nodes=[self.node], nodesSHA256=panel.digest([self.node]))
        if mode == "readback":
            return dict(status="OBSERVED", remaining=self.remaining, images=1)
        self.effects.append(mode)
        if mode == "plan":
            self.assertEqual(extra, ("--reviewed-nodes-sha256", panel.digest([self.node])))
            nodes = [dict(self.node, images=[dict(digest="sha256:" + HASH, aliases=[])])]
            plan = dict(nodes=nodes, clusterUID=UID, schema="kodex.node-runner-cache/v1", source=SOURCE,
                        helperSHA256=HASH)
            path = self.folder / "runner-cache.json"
            panel.wizard.write_json(path, plan)
            self.fingerprint = panel.wizard.checksum(path.read_bytes())
            panel.wizard.write_json(path.with_suffix(".pin.json"), {"sha256": self.fingerprint})
            return dict(status="PLANNED", planSHA256=self.fingerprint, images=1)
        self.assertEqual(extra, ("--plan-sha256", self.fingerprint))
        if mode == "export":
            return dict(status="ARCHIVES_VERIFIED", deletions=0)
        self.assertEqual(mode, "apply")
        self.remaining = 0
        if self.lost:
            raise TimeoutError()
        return dict(status="COMPLETE", archivesRetained=True)

    def call(self, step, action="review", approved=None):
        return panel.execute(action, dict(self.fields, step=panel.STEPS[step]), approved)

    def test_node_and_cluster_pins_before_install(self):
        approval = self.call("plan")
        self.node["container"] = "replacement"
        with self.assertRaises(panel.wizard.Rejected):
            self.call("plan", "apply", approval)
        self.fields["uid"] = "different"
        with self.assertRaises(panel.wizard.Rejected):
            self.call("plan")
        self.assertFalse(self.effects)

    def test_verified_chain_and_lost_ack(self):
        for step in ("plan", "export"):
            self.call(step, "apply", self.call(step))
            self.assertIn("проверен", self.call(step, "readback"))
        self.lost = True
        with self.assertRaises(TimeoutError):
            self.call("apply", "apply", self.call("apply"))
        self.assertIn("проверен", self.call("apply", "readback"))
        self.assertEqual(self.effects, ["plan", "export", "apply"])

    def test_refuse_plan_replacement(self):
        self.call("plan", "apply", self.call("plan"))
        with (self.folder / "runner-cache.json").open("a") as stream:
            stream.write(" ")
        with self.assertRaises(panel.wizard.Rejected):
            self.call("export")
        self.assertEqual(self.effects, ["plan"])

    def test_deny_inspection(self):
        with patch.object(panel, "cli", side_effect=PermissionError()):
            with self.assertRaises(PermissionError):
                self.call("plan")
        self.assertFalse(self.effects)
