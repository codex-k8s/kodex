"""Установка клиента Teleport и документы SSH Compose без сети и доступа к домашнему каталогу."""

import base64
import hashlib
from io import BytesIO
import json
import os
from pathlib import Path
import sys
import tarfile
import tempfile
import unittest
from unittest.mock import patch

import portable_ssh as compose
import portable_teleport as panel
import portable_operation
from test_portable_gui import descendants
from test_portable_observations_equivalence import BASE, CONFIG, CONTEXT, ObservationSandbox


TRANSPORT = r'''#!/usr/bin/python3 -BIS
from pathlib import Path
import sys
base = Path("/fixture")
url = (base / "url").read_text()
assert sys.argv[1:-1] == ["--proto", "=https", "--tlsv1.2", "--fail", "--location", "--silent",
                         "--show-error", url, "--output"]
path = Path(sys.argv[-1])
assert path.name == "teleport-client.tar.gz" and path.parent.parent == Path("/tmp")
path.write_bytes(b"corrupt" if (base / "mode").read_text() == "deny" else (base / "archive").read_bytes())
with (base / "downloads").open("a") as out:
    print("download", file=out)
'''


@unittest.skipUnless(os.environ.get("DISPLAY"), "Xvfb required")
class ClientEquivalence(ObservationSandbox, unittest.TestCase):
    actions = panel.ACTIONS

    def test_ssh(self):
        self.sandbox(__file__, "ssh", "#!/bin/bash\nexit 1\n", ["--uid", "1001", "--gid", "1001", "--cap-drop", "ALL"])

    def test_client(self):
        lock = json.loads((panel.wizard.ROOT / "tools/install/components.lock.json").read_bytes())
        artifact, = [item for item in lock["artifacts"] if item["name"] == "teleport-client"]
        version = artifact["version"]
        with tempfile.TemporaryDirectory() as temporary:
            archive = Path(temporary, "archive")
            data = (f'#!/bin/bash\n[[ "$1" == version ]] || exit 1\necho "Teleport v{version} fixture"\n').encode()
            with tarfile.open(archive, "w:gz") as output:
                member = tarfile.TarInfo("teleport/tsh")
                member.mode = 0o755
                member.size = len(data)
                output.addfile(member, BytesIO(data))
            artifact["sha256"] = hashlib.sha256(archive.read_bytes()).hexdigest()
            mounts = ["--uid", "1001", "--gid", "1001", "--cap-drop", "ALL",
                      "--ro-bind", archive, BASE / "archive", "--symlink", BASE / "kubectl", BASE / "curl"]
            for name in "bash dirname jq rm mktemp sha256sum tar gzip install cat cmp grep".split():
                mounts.extend(["--symlink", "/usr/bin/" + name, BASE / name])
            self.sandbox(__file__, "client", TRANSPORT, mounts,
                         extra_files=("dev/install-tsh-client.sh",), client_lock=lock)

    def document(self, name):
        from tkinter import ttk
        table = next(w for w in descendants(self.frame) if isinstance(w, ttk.Treeview))
        table.selection_set(name)
        button = next(w for w in descendants(self.frame) if isinstance(w, ttk.Button) and w.cget("text") == "Выбрать файл…")
        self.assertTrue(button.winfo_viewable())
        with patch("tkinter.filedialog.askopenfilename", return_value=str(BASE / name)):
            button.invoke()
        self.assertEqual(table.set(name, "file"), name)

    def ssh(self):
        self.actions = compose.ACTIONS
        directory = BASE / "journal"
        directory.mkdir(mode=0o700)
        raw = bytes([9]) * 32
        key = "ssh-ed25519 " + base64.b64encode(b"\0\0\0\vssh-ed25519\0\0\0 " + raw).decode()
        pin = hashlib.sha256(raw).hexdigest()
        config = dict(project_ref="prj_fixture_1838", owner="fixture", repository="demo", address="8.8.8.8",
                      user="kdx_test", host_key=key, published_port="8080", ssh_secret_ref="sec_fixture_1838",
                      runtime_image="registry.invalid/demo@sha256:" + pin)
        connection = BASE / "connection"
        (BASE / "owner-keys").write_text(json.dumps({pin: base64.b64encode(raw).decode()}))
        (BASE / "authorized-key").write_text(key)
        self.fill("Личный каталог (0700)", directory)
        for step, command in (("policy", "network-policy"), ("plan", "bootstrap-plan")):
            self.fill("Операция", compose.STEPS[step])
            self.window.update()
            args = [sys.executable, "-B", "tools/ssh-compose/target.py", command, "--connection", connection]
            self.document("connection")
            if step == "plan":
                self.fill("SHA-256 проверенной программы", pin)
                for name in ("owner-keys", "authorized-key"):
                    self.document(name)
                    args.extend(["--" + name, BASE / name])
                args.extend(["--helper-sha256", pin])
            if step == "policy":
                os.mkfifo(connection)
                self.assertIn("public plan rejected", self.cli(args, ok=False))
                self.assertIn("Проверьте права", self.operation("review"))
                self.assertTrue(self.button("apply").instate(("disabled",)))
                connection.unlink()
            connection.write_text(json.dumps(dict(config, user="root")))
            self.assertIn("public plan rejected", self.cli(args, ok=False))
            self.assertIn("Проверьте права", self.operation("review"))
            self.assertTrue(self.button("apply").instate(("disabled",)))
            connection.write_text(json.dumps(config))
            expected = json.loads(self.cli(args))
            summary = self.operation("review")
            self.assertIn("8.8.8.8/32" if step == "policy" else expected["digest"], summary)
            self.assertTrue(key not in summary and config["ssh_secret_ref"] not in summary)
            self.operation("apply", "cancel")
            pattern = f"ssh-{step}-*.json"
            self.assertFalse(any(directory.glob(pattern)))
            self.assertIn("Файл проверен", self.operation("apply", "ok"))
            output, = directory.glob(pattern)
            self.assertTrue(json.loads(output.read_bytes()) == expected)
            self.assertEqual(output.stat().st_mode & 0o777, 0o600)
            original = output.stat().st_ino
            self.operation("review")
            self.assertIn("Файл проверен", self.operation("apply", "ok"))
            self.assertEqual(output.stat().st_ino, original)

    def exercise(self):
        lock = panel.client_lock()
        (BASE / "url").write_text(lock["url"])
        downloads = BASE / "downloads"
        wrapper = Path.home() / ".local/bin/tsh-kodex"
        binary = Path.home() / ".local/lib/kodex-teleport/tsh"
        directory = BASE / "journal"
        directory.mkdir(mode=0o700)
        self.fill("Операция", panel.STEPS["client"])
        self.fill("Личный журнал (0700)", directory)
        self.mode("deny")
        self.assertIn("archive digest mismatch", self.cli([panel.CLIENT, "apply"], ok=False))
        self.assertIn(lock["sha256"], self.operation("review"))
        self.operation("apply", "cancel")
        self.assertEqual(downloads.read_text(), "download\n")
        self.assertFalse(any(directory.glob("*.json")))
        self.assertEqual(self.operation("apply", "ok"), portable_operation.UNKNOWN)
        self.assertEqual(downloads.read_text().splitlines(), ["download"] * 2)
        self.assertFalse(binary.exists() or wrapper.exists())
        self.assertIn("Проверьте права", self.operation("readback"))

        # После неизвестного исхода старую попытку не перезапускаем.
        self.mode("ok")
        self.assertIn("completed: apply", self.cli([panel.CLIENT, "apply"]))
        self.assertIn("completed: readback", self.cli([panel.CLIENT, "readback"]))
        self.assertIn("подтвердил завершение", self.operation("readback"))
        self.operation("review")
        self.assertIn("Повторный запуск", self.operation("apply", "ok"))
        self.assertEqual(downloads.read_text().splitlines(), ["download"] * 3)
        expected = [(path.read_bytes(), path.stat().st_mode & 0o777) for path in (wrapper, binary)]
        second = BASE / "fresh"
        second.mkdir(mode=0o700)
        self.fill("Личный журнал (0700)", second)
        for path in (wrapper, binary):
            path.unlink()
        self.assertIn(lock["version"], self.operation("review"))
        self.assertIn("обёртка Kodex проверены", self.operation("apply", "ok"))
        self.assertIn("подтвердил завершение", self.operation("readback"))
        self.assertEqual(expected, [(path.read_bytes(), path.stat().st_mode & 0o777) for path in (wrapper, binary)])
        self.assertEqual(downloads.read_text().splitlines(), ["download"] * 4)
        # Разделитель в строке версии обязан совпадать буквально.
        binary.write_bytes(expected[1][0].replace(lock["version"].encode(), lock["version"].replace(".", "x").encode()))
        self.assertIn("version differs", self.cli([panel.CLIENT, "readback"], ok=False))
        self.assertIn("Проверьте права", self.operation("readback"))
        binary.write_bytes(expected[1][0])
        wrapper.write_bytes(b"#!invalid\n")
        self.assertIn("wrapper differs", self.cli([panel.CLIENT, "readback"], ok=False))
        self.assertIn("Проверьте права", self.operation("readback"))


if __name__ == "__main__":
    if (Path.cwd() != Path("/src") or os.getuid() != 1001 or not (BASE / "fixture").samefile(CONFIG)
            or Path.home() != Path("/home/s") or sys.argv[1:] not in (["client"], ["ssh"])):
        raise SystemExit("Isolated fixture required")
    with Path("/etc/passwd").open("x") as accounts:
        accounts.write("fixture:x:1001:1001::/home/s:/bin/bash\n")
    case = ClientEquivalence()
    if sys.argv[1] == "ssh":
        case.open_tool("Узел SSH Compose…", CONTEXT, CONFIG, case.ssh)
    else:
        case.open_tool("Доступ Teleport…", CONTEXT, CONFIG, case.exercise)
    print("PASS")
