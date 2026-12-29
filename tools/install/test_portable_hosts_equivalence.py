"""Штатные сценарии хоста в пустой ФС и изолированных пространствах PID, UID и сети."""

import hashlib
import json
import os
from pathlib import Path
import shutil
import sys
import time
import unittest
from unittest.mock import patch

import portable_capacity as capacity
import portable_components as panel
import portable_local_cache as cache
import portable_local_transition as transition
import portable_operation
import test_portable_release_fixture as release
from test_portable_gui import descendants
import test_portable_host_fixture as fixture
import test_portable_prepare_host_fixture as prepare
from test_portable_observations_equivalence import BASE, CONFIG, CONTEXT, ObservationSandbox


CLIENT = r'''#!/usr/bin/python3 -BIS
import sys
from pathlib import Path
sys.path.insert(0, "/src/tools/install")
import test_portable_host_fixture as fixture
try:
    assert fixture.CONFIG.samefile(fixture.BASE / "fixture")
    fixture.main()
except Exception:
    (fixture.BASE / "unexpected").write_text(Path(sys.argv[0]).name)
    sys.exit(2)
'''


@unittest.skipUnless(os.environ.get("DISPLAY"), "Xvfb required")
class HostEquivalence(ObservationSandbox, unittest.TestCase):
    def isolated(self, case, staged=None):
        # Идентификатор 0 только во вложенном пространстве без capabilities.
        user = "0" if case in ("host", "reset") or staged else "1001"
        mounts = ["--uid", user, "--gid", user, "--cap-drop", "ALL",
                  "--tmpfs", "/usr/local", "--dir", "/usr/local/bin", "--dir", "/run/systemd/system",
                  "--dir", "/etc/systemd/system", "--dir", "/home/s/.local/state/kodex-dev",
                  "--ro-bind", panel.TEMPLATE, "/src/.kodex-env.example",
                  "--symlink", Path(shutil.which("awk")).resolve(), "/etc/alternatives/awk",
                  "--ro-bind", panel.INSTALL, "/src/install.sh", "--symlink", BASE / "kubectl", "/usr/local/bin/kubectl"]
        for command in "bash stat dirname mktemp mkdir python3 uname grep flock awk sort cut".split():
            mounts.extend(["--symlink", "/usr/bin/" + command, BASE / command])
        for command in "id apt-get curl rm ip systemctl findmnt getent".split():
            mounts.extend(["--symlink", BASE / "kubectl", BASE / command])
        extra = ["install/" + name for name in ("prepare-host.sh", "reset-host.sh", "configure-ipv6-ingress-bridge.sh",
                                               "components.lock.json", "load-env.sh", "artifact-download.sh")]
        if case == "egress":
            for command in "jq openssl sha256sum realpath tr install find xargs chmod cmp".split():
                mounts.extend(["--symlink", "/usr/bin/" + command, BASE / command])
            extra += ["dev/reconcile-local-material.sh", "deploy/materialize-nats-operator-files.sh",
                      "install/secret-projections.json", "install/generate-material.sh", "install/materialize-secrets.sh",
                      "install/nats-runtime-users.tsv", "install/materialize-nats-runtime-users.sh",
                      "install/reconcile-nats-runtime-users.sh"]
        if staged:
            archives, report, lock = staged
            prepare.mount(mounts, panel.wizard.ROOT, archives, report)
            self.sandbox(__file__, case, prepare.DRIVER.decode(), mounts, extra_files=extra, client_lock=lock)
        else:
            self.sandbox(__file__, case, CLIENT, mounts, extra_files=extra)

    def test_egress(self):
        self.isolated("egress")

    def test_cache(self):
        self.isolated("cache")

    def test_capacity(self):
        self.isolated("capacity")

    def test_lost_capacity(self):
        self.isolated("lost")

    def test_host(self):
        self.isolated("host")
        prepare.compare(self)

    def test_reset(self):
        self.isolated("reset")

    def check_fixture(self):
        unexpected = BASE / "unexpected"
        self.assertFalse(unexpected.exists(), unexpected.read_text() if unexpected.exists() else "")

    def toggle(self, label):
        from tkinter import ttk
        checkbox = next(w for w in descendants(self.frame) if isinstance(w, ttk.Checkbutton)
                        and w.cget("text") == label)
        self.assertTrue(checkbox.winfo_viewable())
        checkbox.invoke()

    def egress(self):
        self.actions = transition.ACTIONS
        self.init_release()
        self.cli(["git", "add", "install.sh", ".kodex-env.example"])
        self.cli(["git", "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid",
                  "commit", "-qm", "Макет установки"])
        release.STATE.write_text(json.dumps(release.cluster("egress")))
        Path("/etc/ssl").mkdir()
        Path("/etc/ssl/openssl.cnf").write_text("[req]\ndistinguished_name=dn\n[dn]\n")
        direct = BASE / "direct"
        direct.mkdir(mode=0o700)
        for folder in (direct, self.folder):
            for name in ("control-api", "material", "projections", "authorities"):
                (folder / "material" / name).mkdir(mode=0o700, parents=True)
            (folder / "material-contract-revision.json").write_text("{}")
        self.fill("Операция", transition.STEPS["egress"])
        self.window.update()
        self.fill("Ожидаемый UID kube-system", release.uid(1))
        self.fill("Каталог состояния (0700)", self.folder)

        def command(phase, folder=direct):
            return ["bash", "tools/dev/reconcile-local-material.sh", "--context", CONTEXT,
                    "--state-directory", folder, "--mode", phase + "-runtime-egress-signing"]

        self.mode("deny")
        self.assertIn("API is unavailable", self.cli(command("inspect"), ok=False))
        self.assertIn("Проверьте права", self.operation("review"))
        self.assertTrue(self.button("apply").instate(("disabled",)))
        self.mode("ok")
        initial = json.loads(self.cli(command("inspect")))
        self.assertEqual((initial["signing"], initial["proxy"]), ("absent", "absent"))
        self.assertIn("Добавить ключ подписи, центр сертификации прокси", self.operation("review"))
        self.operation("apply", "cancel")
        self.assertFalse(any((self.folder / "material/control-api").iterdir()))
        self.cli([*command("upgrade"), "--reviewed-state-sha256", initial["pin"]])
        self.assertIn("повторная проверка завершены", self.operation("apply", "ok"))
        self.assertEqual(self.cli(command("verify")), self.cli(command("verify", self.folder)))
        self.assertIn("подтверждено повторной проверкой", self.operation("readback"))
        for folder in (direct, self.folder):
            status = json.loads(self.cli(command("inspect", folder)))
            self.assertEqual((status["signing"], status["proxy"]), ("present", "present"))
            # Сверяем роли и права проекций. Ключи этих двух независимых выпусков не должны совпадать.
            self.assertEqual(self.inventory(folder), {
                "runtime-egress-proxy-ca/tls.crt", "runtime-egress-proxy-ca/tls.key", "runtime-egress-signing/key"})
        key = "material/control-api/runtime-egress-signing.key"
        self.assertTrue((direct / key).read_bytes() != (self.folder / key).read_bytes())
        (self.folder / "material/projections/runtime-egress-signing/key").write_bytes(b"fixture")
        self.cli(command("verify", self.folder), ok=False)
        self.assertIn("Проверьте права", self.operation("readback"))
        self.check_fixture()

    def inventory(self, folder):
        projections = folder / "material/projections"
        files = [path for path in projections.rglob("*") if path.is_file()]
        for path in files:
            self.assertEqual(path.stat().st_mode & 0o777, 0o600)
            self.assertTrue(path.stat().st_size > 32)
        return {str(path.relative_to(projections)) for path in files}

    def cache(self):
        from tkinter import ttk
        self.actions = cache.ACTIONS
        self.fill("Вид кэша", cache.STEPS["go"])
        self.window.update()
        self.fill("Личный каталог (0700)", self.folder)
        self.fill("Профиль", "kodex-personal-2145")
        age = next(w for w in descendants(self.frame) if isinstance(w, ttk.Combobox)
                   and w.winfo_viewable() and "Без ограничения" in w.cget("values"))
        age.current(age.cget("values").index("Без ограничения"))
        root = Path("/home/s/.cache/kodex-personal-kubernetes-20261114/go-cache")
        shard = root / "aa"
        shard.mkdir(parents=True)
        target, changed = (shard / ("a" * 64 + "-" + suffix) for suffix in ("d", "a"))
        keep = shard / "keep"
        keep.write_bytes(b"fixture")
        target.write_bytes(b"cache")
        changed.write_bytes(b"other")
        cli = [sys.executable, "-B", "tools/dev/local-go-build-cache.py"]
        args = ["--profile", "kodex-personal-2145", "--drain-idle-personal"]
        direct = BASE / "plan.json"
        audit = [*cli, "audit", *args, "--output-plan", direct]
        root.chmod(0o755)
        self.cli(audit, ok=False)
        self.assertIn("Проверьте права", self.operation("review"))
        self.assertTrue(self.button("apply").instate(("disabled",)))
        root.chmod(0o700)
        report = json.loads(self.cli(audit))
        self.assertEqual(report["recordCount"], 2)
        changed.write_bytes(b"replacement")
        outcome = json.loads(self.cli([*cli, "prune", *args, "--plan", direct,
                                       "--expected-fingerprint", report["fingerprint"]]))
        self.assertEqual((outcome["removedCount"], outcome["skippedChangedOrAbsent"]), (1, 1))
        self.assertFalse(target.exists())
        self.assertEqual(changed.read_bytes(), b"replacement")
        target.write_bytes(b"cache")
        changed.write_bytes(b"other")
        review = self.operation("review")
        self.assertIn("Удалить файлы (2) · 10 байт", review)
        self.assertIn("Возраст не ограничен", review)
        self.assertIn(str(root), review)
        self.operation("apply", "cancel")
        self.assertTrue(target.exists() and changed.exists())
        plan, = self.folder.glob("*.cache-plan.json")
        def paths(file):
            return [item["path"] for item in json.loads(file.read_text())["records"]]

        self.assertEqual(paths(direct), paths(plan))
        changed.write_bytes(b"replacement")
        self.assertIn("Удалено файлов · 1. Пропущено · 1.", self.operation("apply", "ok"))
        self.assertFalse(target.exists())
        self.assertEqual(changed.read_bytes(), b"replacement")
        self.assertIn("по тому же адресу · 1", self.operation("readback"))
        self.assertEqual(keep.read_bytes(), b"fixture")
        self.check_fixture()

    def select_host(self):
        self.actions = panel.ACTIVE
        config = panel.write(BASE, "configuration", (
            "KODEX_INSTALL_MODE=bare-metal\nKODEX_NAMESPACE=kodex-system\nKODEX_KUBECONFIG=/home/s/.kube/config\n"
            "KODEX_KUBE_CONTEXT=k3d-kodex\nKODEX_SERVER_PUBLIC_IP=192.0.2.9\nKODEX_HOST_OPERATOR_USER=operator\n").encode())
        self.fill("Личный каталог журнала (0700)", self.folder)
        self.fill("Файл .kodex-env (0600)", config)
        self.toggle(panel.PARTS["host"])
        self.toggle("Сохранён второй вход SSH")

    def complete_host(self):
        desktop = self.case == "host-gui"
        command = [panel.HOST, "--mode", "apply", "--server-public-ip", "192.0.2.9",
                   "--server-public-ipv6-address", "", "--operator-user", "operator"]
        if desktop:
            self.select_host()
            self.assertIn("Узел ·", self.operation("plan"))
            self.assertIn("Узел подготовлен", self.operation("apply", "ok"))
        else:
            os.umask(0o022)
            self.assertIn("host preparation completed: apply", self.cli(command))
        expected = prepare.result(self)
        self.assertEqual(prepare.UNIT.stat().st_mode & 0o777, 0o644)
        self.assertTrue(all(mode & 0o005 == 0o005 for mode in expected["access"].values()))
        command[2] = "readback"

        def verify():
            if desktop:
                status = self.operation("status")
                self.assertIn("Локальные проверки узла прошли", status)
                self.assertIn("Исполнитель подтвердил завершение", status)
            else:
                self.assertIn("host preparation completed: readback", self.cli(command))
            self.assertEqual(prepare.result(self), expected)

        verify()
        directory = Path("/usr/local/node")
        directory.chmod(0o700)
        if desktop:
            self.assertIn("Проверьте права", self.operation("status"))
        else:
            self.assertIn("shared tool directory is inaccessible", self.cli(command, ok=False))
        directory.chmod(expected["access"][str(directory)])
        original = prepare.SSH.read_bytes()
        prepare.SSH.write_bytes(original.replace(b"PasswordAuthentication no", b"PasswordAuthentication yes"))
        if desktop:
            self.assertIn("Проверьте права", self.operation("status"))
        else:
            self.assertIn("password authentication is enabled", self.cli(command, ok=False))
        prepare.SSH.write_bytes(original)
        verify()
        self.check_fixture()
        Path("/report/result").write_text(json.dumps(expected))

    def host(self):
        self.select_host()
        system = Path("/etc/os-release")
        system.write_text("ID=unsupported\n")
        direct = [panel.HOST, "--mode", "preflight", "--server-public-ip", "192.0.2.9",
                  "--server-public-ipv6-address", "", "--operator-user", "operator"]
        self.assertIn("operating system differs", self.cli(direct, ok=False))
        self.assertIn("Проверьте права", self.operation("plan"))
        self.assertTrue(self.button("apply").instate(("disabled",)))
        system.write_text("ID=ubuntu\nVERSION_ID=24.04\nVERSION_CODENAME=noble\n")
        # Дубликат при прежней длине списка не должен доходить даже до apt-get update.
        host = BASE / "prepare-host.sh"
        shutil.copy(panel.HOST, host)
        broken = BASE / "components.lock.json"
        lock = json.loads((panel.HOST.parent / broken.name).read_text())
        lock["artifacts"][0] = lock["artifacts"][1]
        broken.write_text(json.dumps(lock))
        for mode in ("preflight", "apply", "readback"):
            self.assertIn("component lock is invalid", self.cli([host, "--mode", mode, *direct[3:]], ok=False))
            self.assertFalse(fixture.EFFECTS.exists())
        self.assertIn("host preflight completed", self.cli(direct))
        self.assertTrue("Узел · " + os.uname().nodename in self.operation("plan"))
        self.operation("apply", "cancel")
        self.assertFalse(fixture.EFFECTS.exists())
        self.assertFalse(list(self.folder.glob("*.json")))
        direct[2] = "apply"
        self.cli(direct, ok=False)
        fixture.EFFECTS.unlink()
        self.assertEqual(self.operation("apply", "ok"), portable_operation.UNKNOWN)
        self.assertTrue(fixture.EFFECTS.exists())
        direct[2] = "readback"
        self.assertIn("k3s service is not active", self.cli(direct, ok=False))
        (BASE / "not-running").unlink()
        self.assertIn("Проверьте права", self.operation("status"))
        self.assertTrue((BASE / "not-running").exists())
        self.check_fixture()

    def reset(self):
        self.actions = {"reset": "Сброс пустого узла…"}
        self.fill("Личный каталог журнала (0700)", self.folder)
        self.button("reset").invoke()
        self.window.update()
        self.window = self.window.grab_current()
        self.frame = self.window.winfo_children()[0]
        self.status = self.frame.grid_slaves(row=0)[0]
        self.actions = {key: panel.ACTIONS["reset-" + key] for key in panel.ACTIVE}
        backup = panel.write(BASE, "backup", b"fixture-backup")
        self.fill("Имя узла", os.uname().nodename)
        self.fill("Внешняя копия", backup)
        self.fill("SHA-256 из независимой ведомости", hashlib.sha256(backup.read_bytes()).hexdigest())
        self.toggle("Проверен независимый вход")
        self.toggle("Пустой узел согласован, копия проверена")
        direct = [panel.RESET, "--confirm-destroy", "NO"]
        self.assertIn("explicit destroy confirmation", self.cli(direct, ok=False))
        self.fill("Фраза подтверждения", direct[-1])
        self.assertIn("Проверьте права", self.operation("plan"))
        self.assertTrue(self.button("apply").instate(("disabled",)))
        direct[-1] = "DESTROY-KODEX-HOST"
        self.fill("Фраза подтверждения", direct[-1])
        self.assertTrue("удалить установку на " + os.uname().nodename in self.operation("plan"))
        self.operation("apply", "cancel")
        self.assertFalse(list(self.folder.glob("*.json")))
        self.assertFalse(fixture.EFFECTS.exists())
        self.populate()
        self.mode("deny")
        self.assertIn("unit state is unavailable", self.cli(direct, ok=False))
        self.assertFalse(fixture.EFFECTS.exists())
        self.mode("ok")
        self.assertIn("host reset completed", self.cli(direct))
        expected = self.destroyed()
        fixture.EFFECTS.unlink()
        self.populate()
        self.assertIn("проверка сброса завершена", self.operation("apply", "ok"))
        self.assertEqual(self.destroyed(), expected)
        self.assertIn("Исполнитель подтвердил завершение", self.operation("status"))
        self.assertEqual(backup.read_bytes(), b"fixture-backup")
        self.assertEqual(self.destroyed(), expected)
        self.check_fixture()

    def populate(self):
        for name in fixture.DIRECTORIES:
            Path(name).mkdir(parents=True)
            Path(name, "fixture").touch()
        for name in fixture.FILES:
            Path(name).parent.mkdir(parents=True, exist_ok=True)
            Path(name).touch()

    def destroyed(self):
        self.assertFalse(any(Path(name).exists() for name in fixture.FILES + fixture.DIRECTORIES))
        return fixture.EFFECTS.read_text()

    def invoke(self, action, confirm=None):
        from tkinter.scrolledtext import ScrolledText
        button = self.button(action)
        self.assertTrue(button.winfo_viewable() and button.instate(("!disabled",)))
        with patch("tkinter.messagebox.askokcancel", return_value=bool(confirm)) as dialog:
            button.invoke()
            self.assertEqual(dialog.call_count, int(confirm is not None))
            if confirm is not None:
                self.assertEqual(dialog.call_args.kwargs["default"], "cancel")
                self.assertEqual(dialog.call_args.args[1], self.review)
                if not confirm:
                    return
            self.assertTrue(button.instate(("disabled",)))
            deadline = time.monotonic() + 30
            while self.button("plan").instate(("disabled",)):
                self.assertLess(time.monotonic(), deadline)
                self.window.update()
                time.sleep(0.01)
            self.window.update()
            details = next(w for w in descendants(self.frame) if isinstance(w, ScrolledText))
            self.review = details.get("1.0", "end-1c")
            status = self.status.cget("text")
            self.safe(self.review + status)
            self.assertNotIn("/private/not-a-value", self.review + status)
            self.check_fixture()
            return status

    def capacity(self):
        sys.path.insert(0, "/src/tools/dev")
        import test_local_postgresql_cpu as cpu
        self.actions = capacity.ACTIONS
        self.fill("Изменение", capacity.OPERATIONS["cpu"])
        self.fill("Каталог попытки (0700)", self.folder)
        initial = json.dumps(cpu.fixture())
        fixture.CPU.write_text(initial)
        direct = [sys.executable, "-B", cpu.SOURCE, "--mode"]
        self.mode("deny")
        self.cli([*direct, "preflight"], ok=False)
        self.assertTrue((BASE / "denied").exists())
        self.mode("deny")
        self.assertEqual(self.invoke("plan"), capacity.DENIED)
        self.assertTrue((BASE / "denied").exists())
        self.assertTrue(self.button("apply").instate(("disabled",)))
        self.mode(self.case)
        pins = json.loads(self.cli([*direct, "preflight"]))
        self.assertTrue(pins["restart_required"])
        self.assertIn("Проверьте цель", self.invoke("plan"))
        self.assertEqual(json.loads(self.review.split("\n", 2)[2]), pins)
        self.invoke("apply", False)
        self.assertFalse(fixture.EFFECTS.exists())
        self.assertFalse(list(self.folder.glob("*.json")))
        args = []
        for key in ("statefulset_uid", "image", "storage_sha256", "pod_uid", "spec_sha256"):
            args.extend(["--expected-" + key.replace("_", "-"), pins[key]])
        lost = self.case == "lost"
        result = self.cli([*direct, "apply", *args, "--confirm-postgresql-restart"], ok=not lost)
        expected = fixture.CPU.read_text()
        readback = json.loads(self.cli([*direct, "readback", *args[:6]]))
        self.assertEqual(readback["cpu_limit"], "4")
        self.assertNotEqual(readback["pod_uid"], pins["pod_uid"])
        fixture.EFFECTS.unlink()
        fixture.CPU.write_text(initial)
        status = self.invoke("apply", True)
        self.assertEqual(fixture.CPU.read_text(), expected)
        self.assertEqual(json.loads((self.folder / "capacity-cpu.json").read_text())["pins"], pins)
        receipt = self.folder / "capacity-cpu-result.json"
        if lost:
            self.assertEqual(status, capacity.UNKNOWN)
            self.assertFalse(receipt.exists())
        else:
            self.assertEqual(json.loads(self.review), json.loads(result))
            self.assertEqual(json.loads(receipt.read_text()), json.loads(result))
        self.assertTrue(self.button("apply").instate(("disabled",)))
        self.invoke("observe")
        self.assertEqual(json.loads(self.review), readback)
        self.assertEqual(self.invoke("plan"), capacity.DENIED)
        self.assertTrue(fixture.EFFECTS.exists())


if __name__ == "__main__":
    if Path.cwd() != Path("/src") or not (BASE / "fixture").samefile(CONFIG):
        raise SystemExit("Isolated fixture required")
    case = HostEquivalence()
    case.case = sys.argv[1]
    case.folder = BASE / "journal"
    case.folder.mkdir(mode=0o700)
    case.mode("ok")
    if case.case in ("reset", "host", "host-cli", "host-gui"):
        with Path("/etc/machine-id").open("x") as machine:
            machine.write("1" * 32 + "\n")
    if case.case in ("host-cli", "host-gui"):
        prepare.initialize()
        if case.case == "host-cli":
            case.complete_host()
        else:
            case.open_tool("Установка по компонентам…", CONTEXT, CONFIG, case.complete_host, "Установка")
    elif case.case == "egress":
        case.open_tool("Перенастройка стенда…", CONTEXT, CONFIG, case.egress, "Установка")
    elif case.case == "cache":
        case.open_tool("Локальные кэши…", CONTEXT, CONFIG, case.cache, "Установка")
    elif case.case in ("reset", "host"):
        case.open_tool("Установка по компонентам…", CONTEXT, CONFIG, case.host if case.case == "host" else case.reset, "Установка")
    else:
        case.open_tool("Ресурсы локального стенда…", CONTEXT, CONFIG, case.capacity)
    print("PASS")
