"""Оба штатных входа install.sh в отдельной файловой системе. Доступно только локальное построение манифеста."""

import json
import os
from pathlib import Path
import shutil
import sys
import unittest

import portable_wizard as wizard
import test_portable_wizard as fixtures
from test_portable_observations_equivalence import BASE, CONFIG, ObservationSandbox


KUSTOMIZE = r'''#!/usr/bin/python3 -IS
from pathlib import Path
import os, sys
if sys.argv[1:] != ["kustomize", "/src/deploy/k8s/profiles/web-only"]:
    Path("/fixture/unexpected").touch()
    sys.exit(1)
os.execv("/fixture/local-render", ["kubectl", *sys.argv[1:]])
'''


# Управляем только событиями окна в дочернем процессе. Вызовы install.sh,
# построение плана и отказ на неверной контрольной сумме остаются штатными.
DRIVER = r'''
import os, time, tkinter as tk
from tkinter import ttk
from pathlib import Path
os.environ.pop("PYTHONPATH", None)
mainloop = tk.Tk.mainloop


def loop(root, *args, **kwargs):
    def drive():
        try:
            from test_portable_gui import descendants
            tabs = next(w for w in descendants(root) if isinstance(w, ttk.Notebook))
            page = next(w for w in tabs.winfo_children() if tabs.tab(w, "text") == "Установка")
            tabs.select(page)
            root.update()
            entries = {item.grid_info()["row"]: item for item in page.winfo_children() if isinstance(item, ttk.Entry)}
            buttons = {item.cget("text"): item for item in descendants(root) if isinstance(item, ttk.Button)}
            plan = buttons["Рассчитать план"]
            apply = buttons["Установить"]
            for row, value in ((0, "/fixture/gui"), (1, "/fixture/profile.json")):
                entries[row].delete(0, "end")
                entries[row].insert(0, value)
            root.update()
            assert plan.winfo_viewable() and apply.instate(("disabled",))
            for profile in ("profile", "tampered"):
                entries[1].delete(0, "end")
                entries[1].insert(0, "/fixture/" + profile + ".json")
                plan.invoke()
                assert plan.instate(("disabled",))
                deadline = time.monotonic() + 80
                while plan.instate(("disabled",)):
                    assert time.monotonic() < deadline
                    root.update()
                    time.sleep(.02)
                assert apply.instate(("disabled",))
                labels = [str(widget.cget("text")) for widget in tabs.master.winfo_children()
                          if isinstance(widget, ttk.Label)]
                Path("/fixture/" + profile + ".out").write_text("\n".join(labels))
        finally:
            root.destroy()

    root.after(100, drive)
    mainloop(root, *args, **kwargs)


tk.Tk.mainloop = loop
'''


@unittest.skipUnless(os.environ.get("DISPLAY"), "Xvfb required")
class Launcher(ObservationSandbox, unittest.TestCase):
    def test_launch(self):
        mounts = ["--ro-bind", wizard.ROOT / "install.sh", "/src/install.sh",
                  "--ro-bind", wizard.ROOT / "deploy/k8s", "/src/deploy/k8s",
                  "--ro-bind", shutil.which("kubectl"), BASE / "local-render"]
        for name in ("bash", "dirname", "python3", "mktemp", "rm", "cp", "sha256sum", "awk", "timeout"):
            mounts.extend(["--symlink", Path(shutil.which(name)).resolve(), BASE / name])
        self.sandbox(__file__, "plan", KUSTOMIZE, mounts, extra_files=("install/portable-release.sh",), timeout=190)

    def exercise(self):
        fixtures.WizardTest.setUpClass()
        fixture = fixtures.WizardTest()
        fixture.setUp()
        try:
            candidate = fixture.stage_render("bundled", "managed")
            profile = BASE / "profile.json"
            bad = BASE / "tampered.json"
            wizard.write_json(profile, candidate)
            wizard.write_json(bad, candidate | dict(render_sha256="0" * 64))
            gui = BASE / "gui"
            gui.mkdir(mode=0o700)
            launch = "/src/install.sh"
            command = [launch, "--portable-wizard", "--state-directory", fixture.state, "--phase", "plan", "--config"]
            self.assertIn("RENDER_DIGEST_MISMATCH", self.cli([*command, bad], ok=False))
            cli = json.loads(self.cli([*command, profile], timeout=80))
            self.assertEqual(cli["status"], "PLANNED")
            self.assertEqual(cli["schemaHeads"], fixtures.HEADS)
            self.assertTrue(cli["images"])
            self.assertIn("does not accept", self.cli([launch, "--desktop", "--config", profile], ok=False))
            (BASE / "sitecustomize.py").write_text(DRIVER)
            os.environ["PYTHONPATH"] = str(BASE)
            self.cli([launch, "--desktop"], timeout=90)
            summary = (BASE / "profile.out").read_text()
            denied = (BASE / "tampered.out").read_text()
            self.safe(summary + denied)
            self.assertNotIn(candidate["kubeconfig"], summary + denied)
            self.assertIn(cli["sourceSHA"], summary)
            self.assertIn(cli["renderSHA256"], summary)
            self.assertIn(f"Образы  {len(cli['images'])}", summary)
            self.assertTrue(all(f"{key} {value}" in summary for key, value in fixtures.HEADS.items()))
            self.assertNotIn(cli["sourceSHA"], denied)
            self.assertIn("SHA-256", denied)
            files = list(gui.glob("plan-*.log"))
            self.assertEqual(len(files), 1)
            rows = [json.loads(row) for row in files[0].read_text().splitlines() if row.startswith("{")]
            self.assertTrue(cli in rows)
            self.assertFalse((BASE / "unexpected").exists())
            for directory in (gui, fixture.state):
                for name in ("preimage", "preflight.json", "installation.json"):
                    self.assertFalse((directory / name).exists())
        finally:
            fixture.doCleanups()


if __name__ == "__main__":
    if Path.cwd() != Path("/src") or not (BASE / "fixture").samefile(CONFIG):
        raise SystemExit("Isolated fixture required")
    Launcher().exercise()
    print("PASS")
