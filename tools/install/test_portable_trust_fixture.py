"""Общий изолированный клиент для сравнений доступа, сеансов и прав оператора."""

from pathlib import Path
import time
from unittest.mock import patch

from test_portable_observations_equivalence import BASE, CONFIG, CONTEXT, ObservationSandbox
from test_portable_trust_equivalence import namespace, write

# Доступен только внутри bwrap. Неизвестная команда оставляет маркер для
# проверки отказа, чтобы ошибка маршрута не маскировалась под отказ в доступе.
CLIENT = r'''#!/usr/bin/python3 -IS
import json, os, sys
from pathlib import Path
root = Path(__file__).parent
config = Path("/home/s/.kube/config")
fixture = json.loads((root / "responses").read_bytes())
mode = (root / "mode").read_text()
a = sys.argv[1:]


def fail():
    (root / "unexpected").write_text(a[0] if a else "missing")
    sys.exit(2)


def emit(value):
    print(value if isinstance(value, str) else json.dumps(value), end="")
    sys.exit(0)


def permission():
    if mode == "deny":
        (root / "denied").touch()
        print("private-diagnostic", file=sys.stderr)
        sys.exit(1)


if a[0] == "--kubeconfig":
    path = Path(a[1])
    a = a[2:]
else:
    path = Path(os.environ["KUBECONFIG"])
if path.read_bytes() != config.read_bytes() or path.stat().st_mode & 0o777 != 0o600:
    fail()
if a == ["config","current-context"]:
    emit("k3d-kodex")
if a[:2] != ["--context", "k3d-kodex"]:
    fail()
a = a[2:]
if a[0] in ("--request-timeout=10s", "--request-timeout=12s", "--request-timeout=15s", "--request-timeout=30s"):
    a = a[1:]
if a == ["config", "view", "--minify", "--flatten", "--raw", "-o", "json"]:
    emit(config.read_text())
if a == ["get", "namespace", "kube-system", "--ignore-not-found", "-o", "json"]:
    emit(fixture["cluster"])
ns = "kodex-system"
if a in (["get", "namespace", ns, "--ignore-not-found", "-o", "json"], ["get","namespace",ns,"-o","json"]):
    emit(fixture["namespace"])
'''


class DesktopPair(ObservationSandbox):
    folder = BASE / "desktop"

    def prepare(self):
        if Path.cwd() != Path("/src") or not (BASE / "fixture").samefile(CONFIG):
            raise SystemExit("Isolated fixture required")
        self.init_release()
        self.folder.mkdir(mode=0o700)
        self.mode("ready")
        write(BASE / "responses", namespace())

    def invoke(self, action, confirm=None):
        button = self.button(action)
        self.assertTrue(button.winfo_viewable() and button.instate(("!disabled",)), action)
        with patch("tkinter.messagebox.askokcancel", return_value=bool(confirm)) as dialog:
            status = self.status.cget("text")
            button.invoke()
            self.assertEqual(dialog.call_count, int(confirm is not None))
            if confirm is not None:
                self.assertEqual(dialog.call_args.kwargs["default"], "cancel")
                self.assertEqual(dialog.call_args.args[1], status)
                if not confirm:
                    return
            self.assertTrue(button.instate(("disabled",)))
            deadline = time.monotonic() + 38
            while self.status.cget("text").startswith(self.actions[action] + "…") or self.status.cget("text").startswith(
                    self.actions[action] + " · прошло"):
                self.assertLess(time.monotonic(), deadline)
                self.window.update()
                time.sleep(0.01)
            self.window.update()
            message = self.status.cget("text")
            self.safe(message)
            self.assertFalse((BASE / "unexpected").exists())
            return message

    def open(self, title, tab, module, callback):
        self.actions = module.ACTIONS
        self.open_tool(title, CONTEXT, CONFIG, callback, tab)
        self.assertFalse((BASE / "unexpected").exists())
