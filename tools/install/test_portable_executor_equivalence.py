"""Подключение и запуск обоих исполнителей в изолированных каталогах с собственными ответами systemd и PostgreSQL."""

import json
import os
from pathlib import Path
import subprocess
import sys
import time
import unittest

import maintenance_backup_service as service
from test_portable_observations_equivalence import BASE, CONFIG, CONTEXT, ObservationSandbox
from test_portable_runtime_equivalence import deployment, monitor, uid


CLIENT = r'''#!/usr/bin/python3 -IS
import json, os, sys
from pathlib import Path
base = Path("/fixture")
config = Path("/home/s/.kube/config")
a = sys.argv[1:]
mode = (base / "mode").read_text()
program = Path(sys.argv[0]).name
unit = base / "active"
invocation = base / "invocation"


def emit(value):
    print(json.dumps(value), end="")
    sys.exit(0)


def invoke():
    if program == "systemd-run":
        assert a[:3] == ["--user", "--quiet", "--collect"] and "--property=NoNewPrivileges=yes" in a
        assert "--property=PrivateTmp=yes" in a and "--property=UMask=0077" in a
        assert "--expand-environment=no" in a and a[3].startswith("--unit=kodex-installation-")
        with unit.open("x") as stream:
            json.dump(dict(unit=a[3].split("=")[1], args=a[a.index("--") + 1:]), stream)
        sys.exit(0)
    if program == "systemctl":
        assert a[0] == "--user" and a[1] in ("show", "stop")
        if unit.exists():
            assert json.loads(unit.read_bytes())["unit"] == a[-1]
            if a[1] == "stop":
                unit.unlink()
            else:
                print("LoadState=loaded\nActiveState=active\nInvocationID=" + invocation.read_text())
        else:
            assert a[1] == "show"
            print("LoadState=not-found\nActiveState=inactive")
        sys.exit(0)
    assert a[0] == "--kubeconfig" and Path(a[1]).read_bytes() == config.read_bytes()
    assert a[2:4] == ["--context", "k3d-kodex"] and a[4] in ("--request-timeout=12s", "--request-timeout=15s")
    if a[5:] == ["config", "view", "--minify", "--flatten", "--raw", "-o", "json"]:
        sys.stdout.buffer.write(config.read_bytes())
        sys.exit(0)
    assert Path(a[1]).name == "kubeconfig.json"
    args = a[7:] if a[5:7] == ["-n", "kodex-system"] else a[5:]
    if args[0] == "get":
        if mode == "deny":
            (base / "denied").touch()
            print("private-diagnostic", file=sys.stderr)
            sys.exit(1)
        assert args[-2:] == ["-o", "json"]
        emit(json.loads((base / "live").read_bytes())["/".join(args[1:-2])])
    assert args[:6] == ["exec", "-i", "kodex-postgresql-0", "-c", "postgresql", "--"]
    assert args[-4:] == ["-d", "control_plane", "-v", "ON_ERROR_STOP=1"]
    sql = sys.stdin.read()
    if sql.startswith("SELECT json_build_object('system',system_identifier"):
        emit(dict(system="3435", database=21))
    assert "session_user = 'postgres'" in sql and "control_plane.installation_" in sql
    if "'matches'" in sql:
        emit(dict(matches=mode != "foreign", step="READY", schema=int((base / "schema").read_text())))
    if "INSERT INTO" not in sql:
        assert "FROM control_plane.installation_availability b" in sql
        emit({})
    assert "state='CLAIMED'" in sql and "b.target_sha256=excluded.target_sha256" in sql
    with (base / "offer").open("x") as stream:
        stream.write(sql)
    emit(dict(step="READY", offered=True))


try:
    invoke()
except Exception:
    (base / "unexpected").touch()
    sys.exit(2)
'''


@unittest.skipUnless(os.environ.get("DISPLAY"), "Xvfb required")
class Executor(ObservationSandbox, unittest.TestCase):
    def test_connections(self):
        self.sandbox(__file__, "connect", CLIENT,
                     ["--symlink", BASE / "kubectl", BASE / "systemctl", "--symlink", BASE / "kubectl", BASE / "systemd-run"])

    def prepare(self):
        self.init_release()
        self.source = self.cli(["git", "rev-parse", "HEAD"]).strip()
        self.folder = BASE / "private"
        self.folder.mkdir(mode=0o700)
        (BASE / "schema").write_text(str(max(service.queue.SUPPORTED)))
        resources = {"deployment.apps/" + name: deployment(n, name) for n, name in enumerate(monitor.COMPONENTS, 5)}
        for n, name in enumerate(("kube-system", "kodex-system"), 1):
            resources["namespace/" + name] = dict(apiVersion="v1", kind="Namespace", metadata=dict(name=name, uid=uid(n)))
        resources["configmap/kodex-installation-profile"] = dict(apiVersion="v1", kind="ConfigMap", metadata=dict(
            name="kodex-installation-profile", namespace="kodex-system", uid=uid(3)))
        owner = dict(kind="StatefulSet", name="kodex-postgresql", uid=uid(12), controller=True)
        resources["statefulset.apps/kodex-postgresql"] = dict(metadata=dict(namespace="kodex-system", **owner),
            spec=dict(replicas=1), status=dict(readyReplicas=1))
        resources["pod/kodex-postgresql-0"] = dict(kind="Pod", metadata=dict(uid=uid(13), namespace="kodex-system",
            name="kodex-postgresql-0", labels={"app.kubernetes.io/name": "kodex-postgresql"}, ownerReferences=[owner]),
            status=dict(phase="Running"))
        (BASE / "live").write_text(json.dumps(resources))

    def once(self, args):
        # Обычный процесс работника. Останавливаем после записи первого подтверждения,
        # до начала следующего опроса очереди, даже если проверка завершилась ошибкой.
        status = self.work / "status.json"
        offer = BASE / "offer"
        offer.unlink(missing_ok=True)
        self.token = (BASE / "invocation").read_text()
        with subprocess.Popen(args, env=dict(os.environ, INVOCATION_ID=self.token), stdin=subprocess.DEVNULL,
                              stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL) as child:
            try:
                limit = time.monotonic() + 10
                while True:
                    self.assertLess(time.monotonic(), limit)
                    self.assertIsNone(child.poll())
                    if status.exists():
                        value = service.wizard.read_json(status)
                        if value["invocation"] == self.token:
                            break
                    time.sleep(.025)
                self.assertTrue(value["ready"])
                self.assertEqual(value["source"], self.source)
                self.assertEqual(value.pop("invocation"), self.token)
                self.assertLessEqual(abs(value.pop("updated") - time.time()), 2)
                self.assertEqual(value["schema"], service.upgrade.CURRENT_IMAGE_SCHEMA)
                sql = offer.read_text()
                self.assertTrue(service.database.sql_text(value["target"]) in sql)
                self.assertIn("installation_availability" if self.prepare_services else "installation_backup", sql)
                return value, sql
            finally:
                child.terminate()
                child.wait(timeout=3)

    def exercise(self, root, tabs, pages):
        from tkinter import ttk
        from unittest.mock import patch
        entries = {item.grid_info()["row"]: item for item in pages["Установка"].winfo_children()
                   if isinstance(item, ttk.Entry)}
        for row, value in ((0, self.folder), (3, CONTEXT), (4, CONFIG)):
            entries[row].delete(0, "end")
            entries[row].insert(0, str(value))
        for self.prepare_services, page, actions in (
            (False, pages["Копия базы"], service.ACTIONS), (True, pages["Доступность"], service.READINESS)
        ):
            tabs.select(page)
            root.update()
            buttons = {item.cget("text"): item for item in page.winfo_children() if isinstance(item, ttk.Button)}

            def run(step, accept=True):
                key = ("readiness-" if self.prepare_services else "copies-") + step
                button = buttons[actions[key]]
                self.assertTrue(button.winfo_viewable() and button.instate(("!disabled",)))
                with patch("tkinter.messagebox.askokcancel", return_value=accept) as decision:
                    button.invoke()
                    if step != "status":
                        decision.assert_called_once()
                        self.assertEqual(decision.call_args.kwargs["default"], "cancel")
                        self.assertIn(CONTEXT, decision.call_args.args[1])
                        self.assertIn(str(self.folder), decision.call_args.args[1])
                limit = time.monotonic() + 9
                while button.instate(("disabled",)):
                    self.assertLess(time.monotonic(), limit)
                    root.update()
                    time.sleep(.01)
                text = str(tabs.master.winfo_children()[-1].cget("text"))
                self.safe(text)
                self.assertFalse((BASE / "unexpected").exists())
                return text

            active = BASE / "active"
            invocation = BASE / "invocation"
            self.work = self.folder / ("control-plane-readiness" if self.prepare_services else "control-plane-backups")
            invocation.write_text("a" * 32)
            run("start", False)
            self.assertFalse(self.work.exists() or active.exists())
            for mode in ("deny", "foreign"):
                self.mode(mode)
                self.assertNotIn("Запуск запрошен", run("start"))
                self.assertFalse(active.exists())
                if mode == "deny":
                    self.assertTrue((BASE / "denied").exists())
            self.mode("normal")
            self.assertIn("Запуск запрошен", run("start"))
            job = json.loads(active.read_bytes())
            self.assertIn(service.wizard.checksum(str(self.work).encode())[:24], job["unit"])
            gui, statement = self.once(job["args"])
            self.assertIn("Подключено.", run("status"))
            self.assertIn("Подключено.", run("start"))
            invocation.write_text("b" * 32)
            self.assertIn("После перезапуска", run("status"))
            run("stop", False)
            self.assertTrue(active.exists())
            self.assertIn("остановлен", run("stop"))
            self.assertFalse(active.exists())
            config = dict(context=CONTEXT, kubeconfig=str(CONFIG), state=str(self.work))
            with service.wizard.sealed_connection(config) as (pinned, binding):
                if self.prepare_services:
                    state = service.rollout.State(CONTEXT, pinned["kubeconfig"])
                    target = service.availability.target(state, binding, self.work, service.rollout.postgres_binding(state))
                else:
                    target = service.worker.offer(pinned)
            self.assertEqual(gui["target"], target)
            direct = [sys.executable, "-B", service.__file__, "--kubeconfig", str(CONFIG),
                      "--state-directory", str(self.work), "--source-sha", self.source, "--target", target]
            direct += ["--availability"] if self.prepare_services else ["--node", str(BASE / "node")]
            wrong = direct.copy()
            wrong[wrong.index("--target") + 1] = "0" * 64
            (BASE / "offer").unlink()
            os.environ["INVOCATION_ID"] = invocation.read_text()
            self.assertIn("failed to start", self.cli(wrong, ok=False))
            self.assertFalse((BASE / "offer").exists())
            self.assertTrue((gui, statement) == self.once(direct))
            self.assertIn("выключен", run("status"))


if __name__ == "__main__":
    if Path.cwd() != Path("/src") or not (BASE / "fixture").samefile(CONFIG):
        raise SystemExit("Isolated fixture required")
    case = Executor()
    case.prepare()
    case.in_desktop(case.exercise)
    print("PASS")
