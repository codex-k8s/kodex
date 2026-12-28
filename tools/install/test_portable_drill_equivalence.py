"""Проверка выходных файлов из окна мастера и двух автономных программ без доступа к кластеру."""

from datetime import datetime, timedelta, timezone
import json
import os
import shutil
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

import portable_drill as panel
from test_portable_gui import NetworkTools, descendants


@unittest.skipUnless(os.environ.get("DISPLAY"), "Xvfb required")
class DrillEquivalence(NetworkTools, unittest.TestCase):
    actions = panel.ACTIONS

    def setUp(self):
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name)
        yq = shutil.which("yq")
        self.assertIsNotNone(yq, "yq required")
        (self.root / "yq").symlink_to(yq)
        env = patch.dict(os.environ, PATH=str(self.root), HOME=str(self.root), KUBECONFIG="/dev/null")
        env.start()
        self.addCleanup(env.stop)
        self.tools = panel.wizard.ROOT / "tools/dev"
        stamp = datetime.now(timezone.utc) + timedelta(hours=1)
        self.params = {"run": "fixture", "prefix": "qa-1830-fixture",
                       "image": "registry.local.kodex/kodex/backup-controller@sha256:" + "b" * 64,
                       "backup-id": "20261010T102030Z-" + "c" * 16, "target-sha": "sha256:" + "a" * 64,
                       "expires-at": stamp.strftime("%Y-%m-%dT%H:%M:%SZ"),
                       "restore-id": "qa-restore-fixture", "approval-id": "qa-approval-fixture"}

    def compare(self, step, *keys):
        from tkinter import ttk

        out = self.root / "console"
        destination = self.root / "gui"
        destination.mkdir(mode=0o700)
        if step == "static-plan":
            script = "static_backup_identity_plan.py"
            command = "plan"
        else:
            script = "scoped_backup_drill.py"
            command = step
        args = [sys.executable, "-B", self.tools / script, command, "--output", out]
        for name in keys:
            args.extend(("--" + name, self.params[name]))
        self.assertEqual(subprocess.run(args, timeout=10, capture_output=True).returncode, 0)

        def exercise():
            self.fill("Шаг", panel.STEPS[step])
            self.fill("Личный каталог (0700)", destination)
            for name in keys:
                if name == "snapshot":
                    table = next(w for w in descendants(self.frame) if isinstance(w, ttk.Treeview))
                    button = next(w for w in descendants(self.frame)
                                  if isinstance(w, ttk.Button) and w.cget("text") == "Выбрать файл…")
                    self.assertTrue(button.winfo_viewable())
                    table.selection_set(name)
                    with patch("tkinter.filedialog.askopenfilename", return_value=self.params[name]):
                        button.invoke()
                else:
                    self.fill(panel.PARAMS[name][0], self.params[name])
                self.window.update()
            review = self.operation("review")
            self.assertEqual(review.splitlines()[:2], [panel.STEPS[step], "Только локальные файлы"])
            self.operation("apply", "cancel")
            self.assertFalse(list(destination.iterdir()))
            result = self.operation("apply", "ok")
            self.assertIn("В кластере ничего", result)
            files = list(destination.glob("*.json"))
            self.assertEqual(len(files), 1)
            self.assertIn(files[0].name, result)
            self.assertIn(panel.fingerprint(json.loads(out.read_bytes())), result)
            self.assertEqual(files[0].stat().st_mode & 0o777, 0o600)
            self.assertTrue(files[0].read_bytes() == out.read_bytes(), "GUI and CLI files differ")

        self.open_tool("Проба на отдельном стенде…", "offline", self.root / "absent", exercise, tab="Цели пробы")

    def test_pull(self):
        self.compare("render-pull", "run", "image")

    def test_backup(self):
        self.compare("render-backup", "run", "image", "prefix")

    def test_readback(self):
        self.params["operation"] = "inspect-restore-drill"
        self.compare("render-readback", "run", "image", "prefix", "operation", "backup-id",
                     "restore-id", "approval-id", "target-sha")

    def test_restore(self):
        self.compare("render-restore", "run", "image", "prefix")

    def test_approval(self):
        self.compare("render-approval", "run", "backup-id", "target-sha", "expires-at")

    def test_s3(self):
        self.params.update({"snapshot": str(self.root / "snapshot"), "owner-nonce": "a" * 32})
        fixture = self.tools / "fixtures/static-backup-s3-snapshot.json"
        panel.wizard.write_json(Path(self.params["snapshot"]), json.loads(fixture.read_bytes()))
        self.compare("static-plan", "snapshot", "run", "owner-nonce")
