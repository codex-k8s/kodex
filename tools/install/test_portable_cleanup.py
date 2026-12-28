"""Диспетчеры инвентаризации и очистки с изолированной заменой Kubernetes, Docker и среды узла."""

from contextlib import contextmanager, redirect_stdout
from copy import deepcopy
import io
import json
import sys
import uuid
from unittest.mock import patch

import portable_cleanup as panel
from test_portable_kubernetes import DesktopFixture

with patch.object(sys, "path", [str(panel.DEV), *sys.path]):
    import installation_apply as native
    import installation_images as images
    from installation_inventory import write_private
    from test_installation_apply import FakeClient
    from test_installation_cleanup import fixture, item


class CleanupTest(DesktopFixture):
    def setUp(self):
        super().setUp()
        self.snapshot = fixture()
        self.uid = str(uuid.uuid4())
        self.snapshot.update(context="k3d-fixture", clusterUID=self.uid, physicalStorage=dict(
            schema="kodex.k3d-local-storage/v1", containers={"node": "e" * 64}, volumes=[]))
        self.client = FakeClient(item("deployments", "app", managers=["kodex-install"]))
        self.commit = panel.invoke(["git", "rev-parse", "HEAD"], 5).decode().strip()
        self.fields = dict(context="k3d-fixture", kubeconfig="synthetic", directory=str(self.root),
                           preserve="", executor="", uid=self.uid, step=panel.STEPS["inventory"])
        self.commands = []

        @contextmanager
        def target(fields):
            yield fields, ({"test": "test"}, self.uid, self.commit)

        self.original = panel.call
        for mock in (patch.object(panel, "target", target), patch.object(panel.shutil, "which", return_value="/synthetic"),
                     patch.object(panel, "call", self.call), patch.object(panel, "build_helper", return_value="b" * 64)):
            mock.start()
            self.addCleanup(mock.stop)

    def state(self):
        return dict(self.snapshot, objects=[deepcopy(self.client.row)] if self.client.row else [])

    def call(self, name, *args):
        self.commands.append((name, args))
        if name == "inventory":
            write_private(args[-1], self.state())
            return {"status": "COMPLETE"}
        if name == "cleanup":
            return self.original(name, *args)
        if name == "images":
            return self.images(args)
        self.assertEqual(name, "apply")
        with patch.object(native, "Client", return_value=self.client), patch.object(native, "inventory", side_effect=lambda *_: self.state()), \
                patch.object(native.subprocess, "check_output", return_value=self.commit), patch.object(native.subprocess, "run"), \
                patch.object(sys, "argv", ["installation_apply.py", *map(str, args)]), redirect_stdout(io.StringIO()) as out:
            native.main()
            return json.loads(out.getvalue())

    def stage(self):
        self.assertIn("Принадлежность подтверждена", panel.execute("review", self.fields))
        self.fields["step"] = panel.STEPS["workloads"]
        return panel.execute("review", self.fields)

    def test_uid_version_and_executor_are_checked_before_effect(self):
        plan = self.stage()
        self.assertIn("app-uid", plan.rows[0])
        self.assertFalse(self.client.requests)
        for override in (dict(uid=str(uuid.uuid4())), dict(executor="0"*40), dict(preserve="kodex-system")):
            with self.assertRaises(panel.wizard.Rejected):
                panel.execute("apply", dict(self.fields, **override), plan)
        self.client.row["resourceVersion"] = "23"
        with self.assertRaises(panel.wizard.Rejected):
            panel.execute("apply", self.fields, plan)
        self.assertFalse(self.client.requests)
        with self.assertRaises(ValueError):
            native.delete_one(self.client, dict(self.client.row, resourceVersion="17"), type("Journal", (), {"entries": []})(),
                              reviewed=True)
        self.assertFalse(self.client.requests)

    def test_dropped_ack_is_resolved_without_second_delete(self):
        plan = self.stage()
        self.client.lost_ack = True
        with self.assertRaises(OSError):
            panel.execute("apply", self.fields, plan)
        self.assertIn("подтвердил завершение", panel.execute("readback", self.fields))
        self.assertEqual(len(self.client.requests), 1)
        self.assertEqual(json.loads(self.client.requests[0].data)["preconditions"], {"uid": "app-uid", "resourceVersion": "17"})
        self.assertIn("--observe", self.commands[-1][1])
        self.assertNotIn("--execute", self.commands[-1][1])

    def test_readback_and_phase_drift_do_not_mutate(self):
        self.stage()
        with self.assertRaises(ValueError):
            panel.execute("readback", self.fields)
        self.client.row["uid"] = "replacement-uid"
        with self.assertRaises(ValueError):
            panel.execute("review", self.fields)
        self.assertFalse(self.client.requests)

    def test_cancel_and_confirm_one_phase(self):
        self.stage()
        window = panel.CleanupPanel(self.window(), "k3d-fixture", "synthetic")
        for key, value in self.fields.items():
            window.values[key].set(value)
        window.start("review")
        self.idle(window)
        self.assertIn("app-uid", window.preview.get("1.0", "end"))
        with patch("tkinter.messagebox.askokcancel", return_value=False):
            window.start("apply")
        self.assertFalse(self.client.requests)
        with patch("tkinter.messagebox.askokcancel", return_value=True):
            window.start("apply")
        self.idle(window)
        self.assertIn("Этап завершён", window.status.get())
        self.assertEqual(len(self.client.requests), 1)

    def images(self, args):
        def command(argv, *rest):
            if argv[0] == "git":
                return self.commit.encode()
            if argv[-1] == "inspect":
                return json.dumps(self.records).encode()
            self.assertEqual(argv[-3], "delete")
            self.records = []
            return b'{"status":"ABSENT"}'

        with patch.object(images, "Path", side_effect=lambda path: panel.wizard.ROOT / path), \
                patch.object(images, "command", side_effect=command), patch.object(images, "inventory", side_effect=lambda *_: self.state()), \
                patch.object(images, "Client"), patch.object(images, "helper_file"), patch.object(images, "verify_local_writers"), \
                patch.object(images, "install_helper", return_value="synthetic"), patch.object(images, "verify_helper"), \
                patch.object(images, "registry_authorities", return_value=[]), \
                patch.object(sys, "argv", ["installation_images.py", *map(str, args)]), redirect_stdout(io.StringIO()) as out:
            images.main()
            return json.loads(out.getvalue())

    def test_image_plan_requires_separate_confirm_and_checked_absence(self):
        self.client.row = None
        panel.execute("review", self.fields)
        self.fields["step"] = panel.STEPS["image-plan"]
        self.records = [{"name": "registry.local.kodex/kodex/control-plane:synthetic", "digest": "sha256:" + "1"*64}]
        plan = panel.execute("review", self.fields)
        self.assertFalse(any(name == "images" for name, _ in self.commands))
        self.assertIn("загружена", panel.execute("apply", self.fields, plan))
        self.assertIn("совпадает", panel.execute("readback", self.fields))
        self.fields["step"] = panel.STEPS["images"]
        delete = panel.execute("review", self.fields)
        self.assertIn("control-plane:synthetic", delete.rows[0])
        with self.assertRaises(ValueError):
            panel.execute("readback", self.fields)
        self.assertEqual(len(self.records), 1)
        self.assertIn("подтверждены", panel.execute("apply", self.fields, delete))
        self.assertIn("подтверждено", panel.execute("readback", self.fields))
        self.assertFalse(self.records)
