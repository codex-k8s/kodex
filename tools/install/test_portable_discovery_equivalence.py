"""Поиск и локальный отчёт об обновлении через Tk и штатный check-update."""

import json
import os
import time
import unittest
from unittest.mock import patch

import portable_release_discovery as panel
from test_portable_trust_fixture import BASE, CLIENT, DesktopPair
from test_portable_trust_equivalence import write


TAGS = r'''#!/usr/bin/python3 -IS
import os, sys
from pathlib import Path
root = Path("/fixture")
args = ["-c","http.sslVerify=true","-c","http.followRedirects=false","-c","protocol.allow=never",
        "-c","protocol.https.allow=always","ls-remote","--tags","https://github.com/codex-k8s/kodex.git"]
if (sys.argv[1:] != args or os.environ.get("GIT_CONFIG_GLOBAL") != "/dev/null" or
        os.environ.get("GIT_TERMINAL_PROMPT") != "0" or os.environ.get("GIT_CONFIG_NOSYSTEM") != "1"):
    (root/"unexpected").touch()
    sys.exit(2)
mode = (root/"mode").read_text()
if mode == "deny":
    (root/"denied").touch()
    print("private-diagnostic", file=sys.stderr)
    sys.exit(23)
if mode == "ready":
    for number, tag in enumerate(["v1.7.0", "v1.8.0-rc.2", "v1.8.0-rc.10", "v1.8.0-rc.10^{}", "v1.6.10"],1):
        print(str(number)*40 + "\trefs/tags/" + tag)
'''
CLI = ["node", "tools/release/check-update.mjs"]


@unittest.skipUnless(os.environ.get("DISPLAY"), "Xvfb required")
class DiscoveryEquivalence(DesktopPair, unittest.TestCase):
    def test_discovery(self):
        self.sandbox(__file__, "discovery", CLIENT + "fail()\n", release_files=("publisher-key.pem",))

    def click(self, action, confirm=None):
        button = self.button(action)
        self.assertTrue(button.winfo_viewable() and button.instate(("!disabled",)))
        with patch("tkinter.messagebox.askokcancel", return_value=bool(confirm)) as dialog:
            button.invoke()
            self.assertEqual(dialog.call_count, int(confirm is not None))
            if confirm is not None:
                self.assertEqual(dialog.call_args.kwargs["default"], "cancel")
                self.assertIn(str(self.folder), dialog.call_args.args[1])
                if not confirm:
                    return
            self.assertTrue(button.instate(("disabled",)))
            deadline = time.monotonic() + 20
            while button.instate(("disabled",)):
                self.assertLess(time.monotonic(), deadline)
                self.window.update()
                time.sleep(0.01)
            result = self.status.cget("text")
            self.safe(result)
            return result

    def exercise(self):
        self.actions = dict(panel.ACTIONS, use="Перенести тег в раздел «Выпуск»")
        for channel, tag, digest in (("stable", "v1.7.0", "1"*40), ("rc", "v1.8.0-rc.10", "4"*40)):
            self.fill("Канал", panel.CHANNELS[channel])
            self.assertTrue(self.button("use").instate(("disabled",)))
            result = json.loads(self.cli([*CLI, "discover", "--channel", channel]))
            self.assertEqual((result["status"], result["tag"], result["sourceSHA"]), ("TAG_DISCOVERED", tag, digest))
            message = self.click("discover")
            self.assertIn(tag + " · " + digest, message)
            self.assertTrue(self.button("use").instate(("!disabled",)))

        self.mode("empty")
        snapshot = write(BASE / "installation-release.json", dict(tag="v1.2.0", profile="web-only",
            schemaHeads={"control-plane":11, "internal-rpc-authority":12, "email-bridge":13}))
        self.fill("Снимок установки", snapshot)
        self.fill("Папка локального отчёта (0700)", self.folder)
        self.fill("Канал", panel.CHANNELS["stable"])
        options = ["--installed", snapshot, "--channel", "stable"]
        state = BASE / "console"
        state.mkdir(mode=0o700)
        self.assertEqual(json.loads(self.cli([*CLI, "poll", *options]))["status"], "NO_RELEASE_TAGS")
        self.assertEqual(self.click("poll"), panel.MESSAGES["NO_RELEASE_TAGS"])
        self.assertTrue(self.button("use").instate(("disabled",)))
        options += ["--state-dir", state]
        self.click("record", False)
        self.assertFalse(list(self.folder.iterdir()))
        self.assertEqual(self.click("status"), panel.MESSAGES["NOT_CHECKED"])
        for mode, status in (("empty", "NO_RELEASE_TAGS"), ("deny", "CHECK_FAILED")):
            self.mode(mode)
            self.cli([*CLI, "record", *options], ok=mode == "empty")
            report = json.loads(self.cli([*CLI, "status", *options]))
            self.assertEqual(report["status"], status)
            self.assertEqual((BASE / "denied").exists(), mode == "deny")
            self.mode(mode)
            self.assertEqual(self.click("record", True), panel.FAILED if mode == "deny" else panel.MESSAGES[status])
            self.assertEqual((BASE / "denied").exists(), mode == "deny")
            self.assertEqual(self.click("status"), panel.MESSAGES[status])
            local = json.loads(self.cli([*CLI, "status", *options[:-1], self.folder / "desktop-release-check"]))
            self.assertEqual(local.keys(), report.keys())
            for key in ("currentTag", "status", "candidate", "errorCode"):
                self.assertEqual(local.get(key), report.get(key))
        self.fill("Канал", panel.CHANNELS["rc"])
        self.assertEqual(self.click("status"), panel.MESSAGES["CONFIGURATION_CHANGED"])
        self.assertTrue(self.button("use").instate(("disabled",)))


if __name__ == "__main__":
    case = DiscoveryEquivalence()
    case.prepare()
    directory = BASE / "local"
    directory.mkdir(mode=0o700)
    git = directory / "git"
    git.write_text(TAGS)
    git.chmod(0o700)
    (directory / "flock").symlink_to("/usr/bin/flock")
    os.environ["PATH"] = str(directory) + ":" + os.environ["PATH"]
    case.open("Найти выпуск…", "Выпуск", panel, case.exercise)
    print("PASS")
