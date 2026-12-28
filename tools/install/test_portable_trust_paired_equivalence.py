"""Парная проверка служб с закрытым допуском и теми же портами, что в тестах CLI."""

import json
import os
from pathlib import Path
import time
import unittest
from unittest.mock import patch

import portable_paired_release as panel
from portable_keys import run
from test_portable_trust_fixture import BASE, CLIENT, CONFIG, CONTEXT, DesktopPair


CONNECTION = "k3d-fixture"
STUB = CLIENT.replace(CONTEXT, CONNECTION) + "\nfail()\n"
DOCS = BASE / "documents"
INPUT = DOCS / "input.json"
MARK = BASE / "last"
FILES = tuple("fixtures/" + name + "-synthetic.mjs" for name in (
    "paired-token-cli", "paired-token-release", "component-cohort", "telegram-introduction"))

# Запускаем штатный разбор аргументов pairedTokenReleaseCLI, передавая ему
# вместо внешних источников те же синтетические наблюдения в обоих процессах.
ENTRY = r'''
import {readFileSync, writeFileSync} from "node:fs";
import {pairedTokenReleaseCLI} from "./tools/release/paired-token-release-cli.mjs";
import {pairedTokenInput,pairedTokenPorts} from "./tools/release/fixtures/paired-token-cli-synthetic.mjs";
import {pairedTokenReleaseFixture} from "./tools/release/fixtures/paired-token-release-synthetic.mjs";

const f = pairedTokenReleaseFixture(), args = process.argv.slice(1);
if (args.length === 0) {
    pairedTokenInput(f, "/fixture/documents");
    const {api, observed, authority, now} = f;
    writeFileSync("/fixture/snapshot", JSON.stringify({api, observed, authority, now}), {mode:0o600});
} else {
    Object.assign(f, JSON.parse(readFileSync("/fixture/snapshot","utf8")));
    f.ports.readAuthority = () => f.authority;
    f.ports.now = () => f.now;
    const mode = readFileSync("/fixture/mode","utf8");
    const config = JSON.parse(readFileSync("/fixture/documents/input.json","utf8"));
    const {io,trace} = pairedTokenPorts(f, config, args[args.indexOf("--kubeconfig")+1]);
    const readOwner = io.readOwner, kube = io.kube;
    let count = 0;
    io.kube = args => {
        if (mode === "deny") {
            writeFileSync("/fixture/last","deny");
            throw Error("READ_DENIED");
        }
        return kube(args);
    };
    io.readOwner = manifest => {
        if (++count === 3 && mode === "drift") {
            f.controlPlane.backend.databaseOID="20009";
            writeFileSync("/fixture/last","drift");
        }
        return readOwner(manifest);
    };
    try {
        const result = await pairedTokenReleaseCLI(args,io);
        if (count !== 3 || !trace.some(e => e.operation === "node")) throw Error("MISSING_READBACK");
        writeFileSync("/fixture/last","checked");
        console.log(JSON.stringify(result));
    } catch (error) {
        console.error(/^[A-Z_]{1,100}$/.test(error.message) ? error.message : "READ_FAILED");
        process.exitCode = 1;
    }
}
'''
NODE = ["node", "--input-type=module", "-e", ENTRY, "--"]


@unittest.skipUnless(os.environ.get("DISPLAY"), "Xvfb required")
class PairedEquivalence(DesktopPair, unittest.TestCase):
    def test_tokens(self):
        self.sandbox(__file__, "tokens", STUB, release_files=(*FILES, "workflow-file-provenance-backup-migration.sql"))

    def cli_adapter(self, argv, timeout):
        self.assertEqual(argv[:2], ["node", str(panel.CLI)])
        self.assertEqual(timeout, 210)
        pinned = Path(argv[argv.index("--kubeconfig") + 1])
        self.assertNotEqual(pinned, CONFIG)
        self.assertTrue(pinned.read_bytes() == CONFIG.read_bytes())
        return run([*NODE, *argv[2:]], timeout=25)

    def click(self, action, confirm=True):
        button = self.button(action)
        self.assertTrue(button.winfo_viewable() and button.instate(("!disabled",)))
        with patch("tkinter.messagebox.askokcancel", return_value=confirm) as dialog:
            button.invoke()
            deadline = time.monotonic() + 30
            self.assertTrue(button.instate(("disabled",)))
            while button.instate(("disabled",)):
                self.assertLess(time.monotonic(), deadline)
                self.window.update()
                time.sleep(0.01)
            self.assertEqual(dialog.call_count, 1)
            self.assertEqual(dialog.call_args.kwargs["default"], "cancel")
            details = dialog.call_args.args[1]
            self.safe(details)
            for item in self.manifest["components"]:
                self.assertIn(item["uid"], details)
            result = self.status.cget("text")
            self.safe(result)
            return result

    def exercise(self):
        self.cli(NODE)
        self.manifest = json.loads(INPUT.read_bytes())["manifest"]
        self.fill("Каталог отчётов (0700)", self.folder)
        self.fill("Описание поставки (JSON)", INPUT)
        self.assertIn("Проверка отменена", self.click("plan", False))
        self.assertFalse(MARK.exists())
        self.assertFalse(list(self.folder.iterdir()))
        for phase in ("plan", "status"):
            output = DOCS / (phase + ".json")
            command = [*NODE, phase, "--input", INPUT, "--kubeconfig", CONFIG, "--output", output]
            if phase == "status":
                command += ["--plan", DOCS / "plan.json"]
            mode = "deny" if phase == "plan" else "drift"
            before = list(self.folder.iterdir())
            self.mode(mode)
            reason = self.cli(command, ok=False)
            self.assertTrue(MARK.exists(), reason)
            self.assertEqual(MARK.read_text(), mode)
            MARK.unlink()
            self.assertFalse(output.exists())
            self.assertEqual(self.click(phase), panel.FAILED)
            self.assertEqual(MARK.read_text(), mode)
            MARK.unlink()
            self.assertEqual(list(self.folder.iterdir()), before)
            self.mode("ready")
            summary = json.loads(self.cli(command))
            self.assertEqual(MARK.read_text(), "checked")
            MARK.unlink()
            self.assertEqual(summary["state"], "PLAN_ONLY")
            self.assertEqual(summary["releaseReadiness"], "BLOCKED_LIFECYCLE_NOT_IMPLEMENTED")
            message = self.click(phase)
            self.assertIn("Обновление служб заблокировано", message)
            self.assertEqual(MARK.read_text(), "checked")
            MARK.unlink()
            report, = self.folder.glob("paired-" + phase + "-*.json")
            self.assertEqual(report.stat().st_mode & 0o777, 0o600)
            self.assertTrue(report.read_bytes() == output.read_bytes(), "Reports differ")
            record = json.loads(output.read_bytes())
            self.assertEqual(panel.fingerprint(record["plan"]), summary["planSHA256"])
            for component in summary["components"]:
                self.assertIn(component["uid"], message)
                self.assertIn(component["imageRef"].split("@sha256:")[1], message)
        original, = self.folder.glob("paired-plan-*.json")
        self.assertTrue(original.read_bytes() == (DOCS / "plan.json").read_bytes())


if __name__ == "__main__":
    case = PairedEquivalence()
    case.prepare()
    DOCS.mkdir(mode=0o700)
    # Экземпляр соединения принадлежит этому тесту, доступен только в bwrap.
    source = BASE / "fixture"
    source.write_text(source.read_text().replace(CONTEXT, CONNECTION))
    case.actions = panel.ACTIONS
    with patch.object(panel, "run", case.cli_adapter):
        case.open_tool("Сверить парное обновление служб…", CONNECTION, CONFIG, case.exercise, "Политика RPC")
    case.assertFalse((BASE / "unexpected").exists())
    print("PASS")
