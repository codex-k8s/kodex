"""Общий выбор документов и шагов обновления через настоящий мастер."""

import re
from unittest.mock import patch

import portable_change_delivery as panel
from test_portable_gui import descendants
from test_portable_trust_fixture import DesktopPair


class ChangePair(DesktopPair):
    def open_change(self, tool):
        self.tool = tool
        self.open("Интерфейс, Telegram и образы…", "Выпуск", panel, self.configure)

    def configure(self):
        self.actions = dict(panel.ACTIONS, choose="Выбрать файл…")
        self.fill("Операция", panel.TOOLS[self.tool][0])
        self.window.update()
        self.fill("Планы и журнал (0700)", self.folder)
        self.exercise()

    def select(self, phase, **files):
        from tkinter import ttk
        self.fill("Шаг", panel.STEPS[phase])
        self.window.update()
        for key, path in files.items():
            table = next(w for w in descendants(self.frame) if isinstance(w, ttk.Treeview))
            table.selection_set(key)
            table.see(key)
            self.window.update()
            with patch("tkinter.filedialog.askopenfilename", return_value=str(path)):
                self.button("choose").invoke()
            self.assertEqual(table.set(key, "file"), path.name)

    def review(self, plan=None):
        message = self.invoke("review")
        self.assertIn(panel.TOOLS[self.tool][0], message)
        if plan:
            self.assertIn(panel.fingerprint(panel.document(plan)), message)
        if "Результат · " in message:
            name = message.split("Результат · ")[1].splitlines()[0]
            self.assertRegex(name, r"^change-" + re.escape(self.tool) + r"-[0-9a-f]{32}\.json$")
            return self.folder / name
        return None
