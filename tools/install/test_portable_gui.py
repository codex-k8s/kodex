"""Запуск окна «Вход и сеть» в настоящем цикле событий Tk без подмены обработчиков."""

from pathlib import Path
from unittest.mock import patch

import portable_desktop


def descendants(widget):
    for child in widget.winfo_children():
        yield child
        yield from descendants(child)


class NetworkTools:
    def open_tool(self, title, context, config, exercise):
        import tkinter as tk
        from tkinter import ttk

        errors = []
        mainloop = tk.Tk.mainloop

        def drive(root):
            try:
                tabs = next(w for w in descendants(root) if isinstance(w, ttk.Notebook))
                pages = {tabs.tab(w, "text"): w for w in tabs.winfo_children()}
                entries = {w.grid_info()["row"]: w for w in pages["Установка"].winfo_children()
                           if isinstance(w, ttk.Entry)}
                for row, value in ((3, context), (4, str(config))):
                    entries[row].delete(0, "end")
                    entries[row].insert(0, value)
                tabs.select(pages["Вход и сеть"])
                root.update()
                button = next(w for w in descendants(pages["Вход и сеть"])
                              if isinstance(w, ttk.Button) and w.cget("text") == title)
                self.assertTrue(button.winfo_viewable())
                button.invoke()
                root.update()
                self.window = root.grab_current()
                self.assertTrue(self.window.winfo_viewable())
                self.frame = self.window.winfo_children()[0]
                self.status = self.frame.grid_slaves(row=0)[0]
                exercise()
            except Exception as error:
                errors.append(error)
            finally:
                root.destroy()

        def run(root):
            root.after(10, drive, root)
            mainloop(root)

        with patch.object(tk.Tk, "mainloop", run):
            portable_desktop.main()
        if errors:
            raise errors[0]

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
