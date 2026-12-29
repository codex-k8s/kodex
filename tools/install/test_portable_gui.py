"""Запуск окон мастера в настоящем цикле событий Tk без подмены обработчиков."""

import gc
import os
from pathlib import Path
import time
from unittest.mock import patch

import portable_desktop


def descendants(widget):
    for child in widget.winfo_children():
        yield child
        yield from descendants(child)


class NetworkTools:
    def in_desktop(self, exercise):
        import tkinter as tk
        from tkinter import ttk

        # Освобождаем переменные предыдущего окна в потоке Tcl до запуска фоновых задач.
        gc.collect()
        errors = []
        completed = False
        mainloop = tk.Tk.mainloop

        def drive(root):
            nonlocal completed
            try:
                tabs = next(w for w in descendants(root) if isinstance(w, ttk.Notebook))
                pages = {tabs.tab(w, "text"): w for w in tabs.winfo_children()}
                exercise(root, tabs, pages)
                completed = True
            except Exception as error:
                errors.append(error)
            finally:
                # Один процесс открывает несколько корневых окон. Освобождаем
                # таймеры через Tcl, чтобы команды дочерних окон удаляли их владельцы.
                for callback in root.tk.call("after", "info"):
                    root.tk.call("after", "cancel", callback)
                root.destroy()

        def run(root):
            root.after(10, drive, root)
            mainloop(root)

        # Отдельный мастер устанавливает 077 до завершения процесса. При парных
        # проверках процесс общий, поэтому возвращаем маску и при отказе Tk.
        previous = os.umask(0o077)
        try:
            with patch.object(tk.Tk, "mainloop", run):
                portable_desktop.main()
        finally:
            os.umask(previous)
        if errors:
            raise errors[0]
        self.assertTrue(completed, "desktop event loop ended before the exercise")

    def open_tool(self, title, context, config, exercise, tab="Вход и сеть"):
        from tkinter import ttk

        def open_dialog(root, tabs, pages):
            entries = {w.grid_info()["row"]: w for w in pages["Установка"].winfo_children()
                       if isinstance(w, ttk.Entry)}
            for row, value in ((3, context), (4, str(config))):
                entries[row].delete(0, "end")
                entries[row].insert(0, value)
            tabs.select(pages[tab])
            root.update()
            button = next(w for w in descendants(pages[tab])
                          if isinstance(w, ttk.Button) and w.cget("text") == title)
            self.assertTrue(button.winfo_viewable())
            button.invoke()
            root.update()
            self.window = root.grab_current()
            self.assertTrue(self.window.winfo_viewable())
            self.frame = self.window.winfo_children()[0]
            self.status = self.frame.grid_slaves(row=0)[0]
            exercise()

        self.in_desktop(open_dialog)

    def fill(self, name, value):
        from tkinter import ttk

        label = next(w for w in self.frame.winfo_children() if isinstance(w, ttk.Label) and w.cget("text") == name)
        row = label.grid_info()["row"]
        field = self.frame.grid_slaves(row=row, column=1)[0]
        self.assertTrue(field.winfo_viewable() and field.instate(("!disabled",)))
        if isinstance(field, ttk.Combobox):
            field.current(field.cget("values").index(value))
        elif field.instate(("readonly",)):
            dialog = "askdirectory" if Path(value).is_dir() else "askopenfilename"
            with patch("tkinter.filedialog." + dialog, return_value=str(value)):
                self.frame.grid_slaves(row=row, column=2)[0].invoke()
        else:
            field.delete(0, "end")
            field.insert(0, str(value))
        self.assertEqual(field.get(), str(value))
        return field

    def button(self, name):
        from tkinter import ttk
        return next(w for w in descendants(self.frame) if isinstance(w, ttk.Button)
                    and w.cget("text") == self.actions[name])

    def operation(self, action, decision=None):
        """Отвечает в действительном окне подтверждения и проверяет состояние кнопки до завершения."""
        button = self.button(action)
        self.assertTrue(button.winfo_viewable() and button.instate(("!disabled",)), action)
        status = self.status.cget("text")
        confirmed = []

        def confirm():
            call = self.window.tk.call
            box = str(self.window) + ".__tk__messagebox"
            confirmed.append((str(call(box + ".cancel", "cget", "-default")),
                              str(call(box + ".msg", "cget", "-text"))))
            call(box + "." + decision, "invoke")

        if decision:
            self.window.after(80, confirm)
        button.invoke()
        if decision:
            self.assertEqual(len(confirmed), 1)
            self.assertEqual(confirmed[0][0], "active")
            self.assertTrue(confirmed[0][1] == status, "confirmation differs from review")
            if decision == "cancel":
                self.assertEqual(self.status.cget("text"), status)
                return
        self.assertTrue(button.instate(("disabled",)))
        self.assertIn(self.actions[action], self.status.cget("text"))
        deadline = time.monotonic() + 40
        while self.status.cget("text").startswith(self.actions[action]):
            self.assertLess(time.monotonic(), deadline)
            self.window.update()
            time.sleep(0.01)
        return self.status.cget("text")
