"""Проверка публикации компонентов мастером и CLI с моделью CRI, без сети."""

import json
import os
import unittest
from unittest.mock import patch

import portable_change_delivery as panel
from test_portable_gui import descendants
from test_portable_trust_fixture import BASE, CLIENT, CONFIG, CONTEXT, DesktopPair
from test_portable_trust_equivalence import uid, write

TARGET = "k3d-fixture"
ROOT = BASE / "publication"
STATE = ROOT / "state.json"
SETUP = r'''
import {materializePublication} from "./tools/release/fixtures/component-publication-synthetic.mjs";
materializePublication("/fixture/publication","workspace-unbound-stop");
'''
NODE_READS = r'''
if a==["get","namespace","kube-system","-o","json"]:
    emit(fixture["cluster"])
if a==["get","nodes","-o","json"]:
    permission()
    data=json.loads((root/"publication/config.json").read_bytes())
    node=data["nodes"][0]
    conditions=[dict(type="Ready",status="True"),dict(type="DiskPressure",status="False")]
    emit(dict(items=[dict(metadata=node,status=dict(conditions=conditions))]))
fail()
'''
STUB = CLIENT.replace(CONTEXT, TARGET) + NODE_READS
CLI = ["node", "tools/release/component-publication.mjs"]


@unittest.skipUnless(os.environ.get("DISPLAY"), "Xvfb required")
class PublicationEquivalence(DesktopPair, unittest.TestCase):
    def test_components(self):
        self.sandbox(__file__, "components", STUB, release_files=(
            "fixtures/component-publication-synthetic.mjs", "fixtures/telegram-introduction-synthetic.mjs"))

    def select(self, phase, key, path):
        from tkinter import ttk
        self.fill("Шаг", panel.STEPS[phase])
        self.window.update()
        table = next(w for w in descendants(self.frame) if isinstance(w, ttk.Treeview))
        table.selection_set(key)
        table.see(key)
        self.window.update()
        with patch("tkinter.filedialog.askopenfilename", return_value=str(path)):
            self.button("choose").invoke()
        self.assertEqual(table.set(key, "file"), path.name)

    def review(self):
        message = self.invoke("review")
        self.assertIn(uid(1), message)
        name = message.split("Результат · ")[1].splitlines()[0]
        self.assertRegex(name, r"^change-components-[0-9a-f]{32}\.json$")
        return message, self.folder / name

    def exercise(self):
        self.fill("Операция", panel.TOOLS["components"][0])
        self.window.update()
        self.fill("Планы и журнал (0700)", self.folder)
        config = ROOT / "config.json"
        expected = ROOT / "prepared.json"
        args = [*CLI, "prepare", "--configuration", config, "--output", expected]
        self.select("prepare", "configuration", config)
        summary = json.loads(self.cli(args))
        self.assertEqual(summary["phase"], "PREPARED_NOT_NODE_QUALIFIED")
        _, prepared = self.review()
        self.assertIn("План подготовлен", self.invoke("apply", True))
        self.assertTrue(prepared.read_bytes() == expected.read_bytes())
        self.assertEqual(summary["planSHA256"], panel.fingerprint(json.loads(prepared.read_bytes())))
        self.assertEqual(json.loads(STATE.read_bytes())["pulls"], 0)

        self.select("qualify", "prepared", prepared)
        options = ["--prepared", expected, "--context", TARGET, "--kubeconfig", CONFIG]
        output = ROOT / "qualified.json"
        qualify = [*CLI, "qualify", *options, "--output", output, "--approved-plan-sha", summary["planSHA256"]]
        result = json.loads(self.cli(qualify))
        self.assertEqual(result["phase"], "NODE_QUALIFIED_NOT_DEPLOYED")
        state = json.loads(STATE.read_bytes())
        self.assertEqual(state["pulls"], len(json.loads(config.read_bytes())["components"]))
        self.assertGreater(state["pulls"], 0)
        write(STATE, dict(pulls=0, images=[]))
        message, path = self.review()
        self.assertIn(summary["planSHA256"], message)
        self.invoke("apply", False)
        self.assertFalse(path.exists())
        self.assertEqual(json.loads(STATE.read_bytes())["pulls"], 0)
        self.assertIn("Образ проверен на узлах", self.invoke("apply", True))
        self.assertTrue(path.read_bytes() == output.read_bytes())
        self.assertEqual(json.loads(STATE.read_bytes()), state)

        # Повторное чтение сопоставляет точные digest, загрузка образов
        # заново запрещена даже при отказе прав или расхождении на узле.
        self.select("readback", "prepared", prepared)
        readback = [*CLI, "readback", *options, "--output", ROOT / "observed.json"]
        for mode in ("deny", "wrong", "ready"):
            self.mode(mode)
            write(STATE, dict(state, wrongDigest=mode == "wrong"))
            info = json.loads(self.cli(readback, ok=mode=="ready"))
            self.assertEqual((BASE / "denied").exists(), mode=="deny")
            self.mode(mode)
            _, path = self.review()
            note = self.invoke("apply", True)
            self.assertEqual((BASE / "denied").exists(), mode=="deny")
            self.assertEqual(json.loads(STATE.read_bytes())["pulls"], state["pulls"])
            if mode != "ready":
                self.assertEqual(info["status"], "FAIL_OR_UNKNOWN")
                self.assertIn("Результат не подтверждён", note)
                self.assertFalse(path.exists() or (ROOT / "observed.json").exists())
            else:
                self.assertIn("Образ проверен на узлах", note)
                self.assertEqual(info, result)
                self.assertTrue(path.read_bytes() == output.read_bytes() == (ROOT / "observed.json").read_bytes())


if __name__ == "__main__":
    case = PublicationEquivalence()
    case.prepare()
    connection = BASE / "fixture"
    connection.write_text(connection.read_text().replace(CONTEXT, TARGET))
    ROOT.mkdir(mode=0o700)
    case.cli(["node", "--input-type=module", "-e", SETUP])
    # Для чтения закрытого снимка kubeconfig и проверки точного контекста
    # обе программы используют общий имитатор в /fixture.
    (ROOT / "bin/kubectl").unlink()
    os.environ["PATH"] = str(ROOT / "bin") + ":" + os.environ["PATH"]
    case.actions = dict(panel.ACTIONS, choose="Выбрать файл…")
    case.open_tool("Интерфейс, Telegram и образы…", TARGET, CONFIG, case.exercise, "Выпуск")
    case.assertFalse((BASE / "unexpected").exists())
    print("PASS")
