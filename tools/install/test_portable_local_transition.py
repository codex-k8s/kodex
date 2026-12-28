"""Проверки привязки плана и безопасной сверки после сбоя на искусственных данных."""

from contextlib import contextmanager
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest
from unittest.mock import patch

import portable_local_transition as panel

SOURCE = "1" * 40
PREVIOUS = "2" * 40
UID = "11111111-1111-4111-8111-111111111111"


@contextmanager
def target(fields):
    yield {"context": fields["context"], "kubeconfig": "snapshot"}, ({}, UID, SOURCE)


class TransitionTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.folder = Path(temp.name)
        self.fields = dict(context="k3d-kodex", uid=UID, directory=temp.name, previous=PREVIOUS)
        self.effects = []
        self.lost = False
        for stub in (patch.object(panel, "target", target),
                     patch.object(panel, "invoke", side_effect=self.cli)):
            stub.start()
            self.addCleanup(stub.stop)

    def cli(self, argv, timeout, *, kubeconfig, keep):
        self.assertEqual(kubeconfig, "snapshot")
        if "tools/dev/reconcile-local-material.sh" in argv:
            if "inspect-runtime-egress-signing" in argv:
                return json.dumps(dict(pin="a"*64, signing="absent", proxy="present")).encode()
            if "upgrade-runtime-egress-signing" in argv:
                self.assertEqual(argv[-2:], ["--reviewed-state-sha256", "a" * 64])
                self.effects.append("egress")
            return b"verified"
        if "tools/dev/reconcile-local-proxy-session-store.mjs" in argv:
            self.assertEqual(argv[-2:], ["--mode", "readback"])
            return b"ready"
        initializer = "--sealed-kubeconfig" in argv
        if initializer:
            self.assertEqual(argv[argv.index("--sealed-kubeconfig") + 1], "snapshot")
        if "plan" in argv:
            path = Path(argv[argv.index("--plan" if initializer else "--output") + 1])
            data = (dict(guards=dict(clusterUID=UID), sourceRevision=SOURCE, previousRevision=PREVIOUS,
                         beforeSHA256="1"*64, afterSHA256="2"*64, policyUID="policy") if initializer else
                    dict(clusterUID=UID, revision=SOURCE, source=str(panel.wizard.ROOT), phase="reader",
                         readerImage="sample", controller=dict(uid="controller")))
            panel.wizard.write_json(path, data)
            self.pin = panel.wizard.checksum(path.read_bytes())
        else:
            self.assertEqual(argv[argv.index("--reviewed-plan-sha256") + 1], self.pin)
            if "apply" in argv:
                self.effects.append(argv[argv.index("--confirm") + 1])
                if self.lost:
                    raise TimeoutError()
            else:
                self.assertIn("inspect" if initializer else "readback", argv)
                self.assertNotIn("--confirm", argv)
        return b"verified"

    def call(self, step, action="review", approval=None):
        return panel.execute(action, dict(self.fields, step=panel.STEPS[step]), approval)

    def test_explicit_transition_and_readback(self):
        for step in ("initializer", "reader", "egress"):
            review = self.call(step)
            self.assertIn("завершены", self.call(step, "apply", review))
            self.assertIn("подтверждено", self.call(step, "readback"))
        self.assertEqual(self.effects, ["APPLY-LOCAL-INITIALIZER-MOUNTS",
                                        "DELIVER-TRUSTED-ADMISSION-RECOVERY-READER", "egress"])

    def test_readonly_and_permission_denied(self):
        self.assertIn("подтверждены", self.call("proxy"))
        with self.assertRaises(panel.wizard.Rejected):
            self.call("proxy", "apply")
        with patch.object(panel, "invoke", side_effect=PermissionError()):
            with self.assertRaises(PermissionError):
                self.call("initializer")
        self.assertFalse(self.effects)

    def test_plan_and_cluster_replacement(self):
        approval = self.call("reader")
        with next(self.folder.glob("*.transition.json")).open("a") as stream:
            stream.write(" ")
        with self.assertRaises(panel.wizard.Rejected):
            self.call("reader", "apply", approval)
        self.fields["uid"] = "other"
        with self.assertRaises(panel.wizard.Rejected):
            self.call("reader")
        self.assertFalse(self.effects)

    def test_lost_response_requires_authoritative_read(self):
        self.lost = True
        with self.assertRaises(TimeoutError):
            self.call("initializer", "apply", self.call("initializer"))
        with self.assertRaises(panel.wizard.Rejected):
            self.call("initializer", "apply", self.call("initializer"))
        self.assertIn("подтверждено", self.call("initializer", "readback"))
        self.assertEqual(len(self.effects), 1)

    @unittest.skipUnless(shutil.which("jq") and shutil.which("openssl"), "requires jq and OpenSSL")
    def test_egress_preflight_and_postcondition_in_isolated_directory(self):
        for name in ("control-api", "material", "projections", "authorities"):
            (self.folder / "material" / name).mkdir(parents=True)
        marker = self.folder / "material-contract-revision.json"
        marker.touch()
        kube = self.folder / "kubectl"
        kube.write_text('#!/bin/sh\ncase "$*" in "config current-context") echo k3d-kodex;; "get --raw=/readyz") echo ok;; *) exit 5;; esac\n')
        kube.chmod(0o700)

        def run(mode, *extra):
            return subprocess.run(["bash", "tools/dev/reconcile-local-material.sh", "--context", "k3d-kodex",
                                   "--state-directory", str(self.folder), "--mode", mode + "-runtime-egress-signing",
                                   *extra], cwd=panel.wizard.ROOT, timeout=15, capture_output=True,
                                  env={"PATH": str(self.folder) + ":" + os.environ["PATH"], "HOME": str(self.folder.parent)})

        result = run("inspect")
        self.assertEqual(result.returncode, 0)
        plan = json.loads(result.stdout)
        self.assertEqual(plan["signing"], "absent")
        marker.write_text("changed")
        self.assertNotEqual(run("upgrade", "--reviewed-state-sha256", plan["pin"]).returncode, 0)
        self.assertFalse(list((self.folder / "material" / "control-api").iterdir()))
        fresh = json.loads(run("inspect").stdout)
        self.assertEqual(run("upgrade", "--reviewed-state-sha256", fresh["pin"]).returncode, 0)
        self.assertEqual(run("verify").returncode, 0)
        (self.folder / "material" / "projections.sha256").write_text("changed")
        self.assertNotEqual(run("verify").returncode, 0)
