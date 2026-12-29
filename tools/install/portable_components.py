"""Начальная установка по компонентам через штатную проверку install.sh."""

from contextlib import contextmanager
import hashlib
import ipaddress
import os
from pathlib import Path
import re
import socket
import stat
import tempfile

import portable_wizard as wizard
from portable_operation import Scope, digest, reconcile, INVALID, OperationPanel, Review, helm_storage, invoke, perform, receipt, workspace

INSTALL = wizard.ROOT / "install.sh"
HOST = wizard.ROOT / "tools/install/prepare-host.sh"
RESET = wizard.ROOT / "tools/install/reset-host.sh"
ACTIONS = {"plan": "Проверить состав", "apply": "Установить…", "status": "Сверить результат",
           "reset-plan": "Проверить узел", "reset-apply": "Сбросить узел…", "reset-status": "Сверить сброс"}
PARTS = {"host": "Подготовка узла", "cert-manager": "Сертификаты", "identity": "Вход через Keycloak",
         "trust": "Службы доверия", "management": "Панели и мониторинг", "registry": "Реестр образов",
         "arc": "Исполнители GitHub", "secrets": "Закрытые данные", "platform": "Поставка из Actions"}
SURFACES = {"Из файла": "", "Control Center": "control-center", "С Grafana": "control-center-grafana",
            "С Grafana и Headlamp": "all"}
HOST_NOTE = ("Подготовка узла выполняется отдельно, с правами root. Сохраните независимый вход по SSH. "
             "Для панелей выберите также вход, для исполнителей GitHub — реестр образов.")
RESET_NOTE = ("Только согласованный пустой узел и проверенная внешняя копия. Сверьте имя узла и введите "
              "фразу DESTROY-KODEX-HOST. Сброс необратим.")
GITHUB = "codex-k8s/kodex"
TEMPLATE = wizard.ROOT / ".kodex-env.example"
RELEASE = re.compile(rb"^Kodex exact release completed: source_sha=([a-f0-9]{40}) build_run_id=([1-9][0-9]{0,20}) render_run_id=([1-9][0-9]{0,20})$", re.M)
ACTIVE = {key: ACTIONS[key] for key in ("plan", "apply", "status")}
FILES = ("KODEX_MODEL_PROVIDER_CONFIGURATION_FILE", "KODEX_MODEL_PROVIDER_API_KEY_FILE", "KODEX_KEYCLOAK_SMTP_CONFIG_FILE")


def parse(raw):
    """Разрешает только публичные параметры шаблона, без подмены исполняемых файлов."""
    allowed = set(re.findall(r"^(KODEX_[A-Z0-9_]+)=", TEMPLATE.read_text(), re.M)) | {"KODEX_MATERIAL_DIRECTORY"}
    values = {}
    for line in raw.decode().split("\n"):
        line = line.removesuffix("\r")
        if not line or line.lstrip().startswith("#"):
            continue
        key, sep, value = line.partition("=")
        wizard.require(sep and key in allowed and key not in values and "\x00" not in line and "\r" not in line
                       and "`" not in value and "$(" not in value, INVALID)
        if len(value) >= 2 and value[0] == value[-1] and value[0] in ("'", '"'):
            value = value[1:-1]
        wizard.require(not (len(value) >= 2 and value[0] == value[-1] and value[0] in ("'", '"')), INVALID)
        values[key] = value
    return values


def write(work, name, data):
    path = work / name
    path.touch(exist_ok=False, mode=0o600)
    path.write_bytes(data)
    return path


def arguments(work, values, parts):
    path = write(work, "configuration", "".join(f"{key}={value}\n" for key, value in values.items()).encode())
    return [str(INSTALL), "--env-file", str(path), "--non-interactive", "--components", ",".join(parts)]


def machine():
    name = socket.gethostname()
    wizard.require(os.geteuid() == 0 and re.fullmatch(r"[a-zA-Z0-9][a-zA-Z0-9._-]{0,252}", name), INVALID)
    return name, wizard.checksum(wizard.read_file(Path("/etc/machine-id"), 128)), \
        wizard.checksum(wizard.read_file(Path("/proc/sys/kernel/random/boot_id"), 128))


def host_args(values, mode):
    first = str(ipaddress.IPv4Address(values["KODEX_SERVER_PUBLIC_IP"]))
    second = values.get("KODEX_SERVER_PUBLIC_IPV6_ADDRESS", "")
    if second:
        wizard.require(ipaddress.IPv6Address(second).is_global, INVALID)
    return [str(HOST), "--mode", mode, "--server-public-ip", first, "--server-public-ipv6-address", second,
            "--operator-user", values["KODEX_HOST_OPERATOR_USER"]]


def revision():
    root = wizard.ROOT.resolve()
    wizard.require(invoke(["git", "rev-parse", "--show-toplevel"], 15, cwd=root) == os.fsencode(root) + b"\n" and
                   invoke(["git", "ls-files", "--error-unmatch", "--", "install.sh"], 15, cwd=root) == b"install.sh\n", INVALID)
    sha = invoke(["git", "rev-parse", "HEAD"], 15, cwd=root).decode().strip()
    wizard.require(re.fullmatch(r"[a-f0-9]{40}", sha) and
                   not invoke(["git", "status", "--porcelain", "--untracked-files=no"], 20, cwd=root), INVALID)
    return sha


def classify(parts, values):
    details = ["Компоненты · " + ", ".join(PARTS[part] for part in parts)]
    names = []
    for key in ("KODEX_OIDC_HOST", "KODEX_CONTROL_HOST", "KODEX_REGISTRY_HOST", "KODEX_PROMOTED_PULL_HOST"):
        if values.get(key):
            wizard.require(re.fullmatch(r"[a-z0-9][a-z0-9.-]{0,252}", values[key]), INVALID)
            names.append(values[key])
    if names:
        details.append("Адреса установки · " + ", ".join(names))
    if "identity" in parts:
        details.append("Настроить Keycloak, учётную запись владельца и область kodex.")
    if "management" in parts:
        scope = values.get("KODEX_MANAGEMENT_SURFACES") or "all"
        details.append(next(label for label, code in SURFACES.items() if code == scope))
        if scope == "all":
            details.append("Headlamp получит права администратора кластера.")
    if "secrets" in parts:
        details.append("Создать или обновить проекции закрытых данных, включая внешнее S3.")
    if "platform" in parts or "arc" in parts:
        details.append(f"{GITHUB} · обновить политики Actions, доступ и настройки исполнителей.")
    if "platform" in parts:
        details.append("Запустить сборку и развёртывание web-only. Будут затронуты работающие службы.")
    return details


def check_helm(parts):
    if any(name in parts for name in ("cert-manager", "trust", "management", "arc")):
        helm_storage()


@contextmanager
def prepare(parts, fields):
    check_helm(parts)
    source = wizard.path_of(fields["env"])
    raw = wizard.read_file(source, 1 << 20, private=True)
    wizard.require(stat.S_IMODE(source.stat().st_mode) == 0o600 and parts and
                   ("host" not in parts or len(parts) == 1), INVALID)
    values = parse(raw)
    if "management" in parts and fields["surfaces"] != "Из файла":
        values["KODEX_MANAGEMENT_SURFACES"] = SURFACES[fields["surfaces"]]
    folder = workspace(fields["directory"])
    binding = [folder.stat().st_dev, folder.stat().st_ino, wizard.checksum(raw), tuple(parts)]
    with tempfile.TemporaryDirectory(dir=folder) as temp:
        work = Path(temp)
        args = arguments(work, values, parts)
        wizard.require(invoke([*args, "--check-configuration"], 20) == b"Kodex installation configuration checked\n",
                       INVALID)
        lines = classify(parts, values)
        if parts == ["host"]:
            identity = machine()
            wizard.require(fields["access"] == "1", INVALID)
            invoke(host_args(values, "preflight"), 60)
            lines.extend([f"Узел · {identity[0]}",
                          "Изменятся пакеты, SSH, правила сети, AppArmor, K3s и доступ через IPv6. "
                          "Убедитесь, что независимый вход работает."])
            yield Review("host", "\n".join(lines), (*binding, identity)), host_args(values, "apply"), None
            return
        context = values["KODEX_KUBE_CONTEXT"]
        wizard.require(wizard.CONTEXT_NAME.fullmatch(context), INVALID)
        sha = revision() if "arc" in parts or "platform" in parts else ""
        if sha:
            lines.append("Ревизия и запуск политик · " + sha)
        if "registry" in parts and values["KODEX_INSTALL_MODE"] == "bare-metal":
            wizard.require(fields["access"] == "1", INVALID)
            binding.append(machine())
            lines.append("Изменить настройки реестра на текущем узле с правами root.")
        material = Path(values.get("KODEX_MATERIAL_DIRECTORY") or ".kodex-material")
        material = wizard.ROOT / material
        wizard.require(material.resolve() == material and material != folder, INVALID)
        if material.exists():
            wizard.private_directory(material)
            binding.append((material.stat().st_dev, material.stat().st_ino))
        for name in FILES:
            if values.get(name):
                content = wizard.read_file(wizard.path_of(values[name]), 1 << 20, private=name != FILES[0])
                binding.append((name, wizard.checksum(content)))
                values[name] = str(write(work, name, content))
        config = dict(context=context, kubeconfig=values["KODEX_KUBECONFIG"])
        with wizard.sealed_connection(config, static=True) as (pinned, hashes):
            cluster = wizard.namespace_uid(pinned, "kube-system")
            namespace = wizard.namespace_uid(pinned, "kodex-system")
            lines.append(f"{context} · кластер {cluster}\nkodex-system · {namespace or 'новое пространство'}")
            values["KODEX_KUBECONFIG"] = pinned["kubeconfig"]
            prepared = work / "prepared"
            prepared.mkdir(mode=0o700)
            command = arguments(prepared, values, parts)
            if sha:
                command.extend(["--expected-workflow-sha", sha])
            yield Review("install", "\n".join(lines), (*binding, hashes, cluster, namespace, sha)), command, pinned


def install(action, fields, approved=None):
    wizard.require(action in ACTIVE, INVALID)
    folder = workspace(fields["directory"])
    parts = [key for key in PARTS if fields[key] == "1"]
    labels = {"install": "Установка", "host": "Узел"}
    if action == "status" and parts == ["host"]:
        data = wizard.input_bytes(fields, "env", 1 << 20, private=True)
        values = parse(data)
        identity = machine()
        group = Scope("components", identity[1], digest([wizard.checksum(data), parts, ""]))
        with wizard.lock_directory(folder):
            output = invoke(host_args(values, "readback"), 180)
            wizard.require(machine() == identity, INVALID)
            reconcile(folder, group, "host", "VERIFIED", ["host-readback", identity[1], wizard.checksum(output or b"")])
            report = receipt(folder, group, labels)
        return report + "\nЛокальные проверки узла прошли. Подтвердите повторный вход по SSH независимо."
    with prepare(parts, fields) as (review, command, pinned):
        target = review.binding[-1][1] if pinned is None else review.binding[-3]
        surfaces = fields["surfaces"] if "management" in parts else ""
        group = Scope("components", target, digest([review.binding[2], parts, surfaces]))
        if action == "status":
            return receipt(folder, group, labels)
        if action == "plan":
            return review

        def apply():
            if pinned is None:
                invoke(command, 5400)
                wizard.require(machine() == review.binding[-1], INVALID)
                return "Узел подготовлен. Проверьте независимый вход по SSH до закрытия прежнего сеанса."

            cluster, namespace = review.binding[-3:-1]
            wizard.require(wizard.namespace_uid(pinned, "kube-system") == cluster and
                           wizard.namespace_uid(pinned, "kodex-system") == namespace, INVALID)
            output = invoke(command, 10800, keep=1 << 20)
            # Установка вправе создать отсутствующее пространство, но не
            # подтвердить подмену цели, существовавшей на момент проверки.
            wizard.require(re.search(rb"^Kodex installation completed: mode=(bare-metal|existing-kubernetes) components=" +
                                     ",".join(parts).encode() + rb"\n\Z", output, re.M) and
                           wizard.namespace_uid(pinned, "kube-system") == cluster and
                           (not namespace or wizard.namespace_uid(pinned, "kodex-system") == namespace), INVALID)
            message = "Установщик завершил выбранные этапы и их штатные проверки."
            if review.binding[-1]:
                wizard.require(revision() == review.binding[-1], INVALID)
            if "platform" in parts:
                match = RELEASE.search(output)
                wizard.require(match and match[1].decode() == review.binding[-1], INVALID)
                message += f" Сборка Actions №{match[2].decode()}, подготовка поставки №{match[3].decode()}."
            if "management" in parts or "identity" in parts:
                message += " Откройте настроенные панели и проверьте вход через Keycloak."
            return message

        return perform(folder, group, review, approved, apply, validate=lambda: check_helm(parts))


def backup_digest(path):
    """Проверяет целостность отдельной закрытой копии без загрузки её в память."""
    wizard.require(path.resolve() == path and not any(path.is_relative_to(base) for base in (
        "/srv/kodex-dev", "/etc", "/var/lib", "/var/log", "/run/k3s", "/run/flannel")), INVALID)
    fd = os.open(path, os.O_RDONLY | os.O_NONBLOCK | os.O_NOFOLLOW)
    with os.fdopen(fd, "rb") as stream:
        info = os.fstat(fd)
        wizard.require(stat.S_ISREG(info.st_mode) and info.st_uid == os.getuid() and
                       info.st_nlink == 1 and not info.st_mode & 0o077 and 0 < info.st_size <= 1 << 40, INVALID)
        return hashlib.file_digest(stream, "sha256").hexdigest()


def reset(action, fields, approved=None):
    wizard.require(action in ACTIVE, INVALID)
    folder = workspace(fields["directory"])
    wizard.require(not any(folder.is_relative_to(base) for base in (
        "/srv/kodex-dev", "/etc", "/var/lib", "/var/log", "/run/k3s", "/run/flannel")), INVALID)
    identity = machine()
    group = Scope("reset", identity[1], "reset-host")
    if action == "status":
        return receipt(folder, group, {"reset": "Сброс"})
    wizard.require(fields["machine"] == identity[0] and fields["confirmation"] == "DESTROY-KODEX-HOST" and
                   fields["empty"] == fields["access"] == "1" and wizard.HEX.fullmatch(fields["digest"]) and
                   backup_digest(wizard.path_of(fields["backup"])) == fields["digest"], INVALID)
    details = (f"Необратимо удалить установку на {identity[0]}. Будут потеряны все рабочие нагрузки, "
               "данные Kubernetes и K3s, состояние сети, журналы контейнеров, конфигурация и доступ Teleport. "
               "Будут отключены nftables и службы узла.\nСверена контрольная сумма копии. "
               "Убедитесь, что проверили восстановление и сохранили независимый вход.")
    review = Review("reset", details, (identity, fields["digest"], fields["backup"], folder.stat().st_ino))
    if action == "plan":
        return review

    def apply():
        invoke([str(RESET), "--confirm-destroy", fields["confirmation"]], 1800)
        wizard.require(machine() == identity and not any(os.path.lexists(name) for name in (
            "/var/lib/rancher/k3s", "/var/lib/kodex-dev", "/etc/rancher/k3s", "/etc/teleport.yaml")), INVALID)
        return "Штатная проверка сброса завершена. K3s и данные установки удалены."

    return perform(folder, group, review, approved, apply)


def option(panel, key, label, parent, row, column):
    import tkinter as tk
    from tkinter import ttk
    value = panel.values[key] = tk.StringVar(panel.window, "0")
    check = ttk.Checkbutton(parent, text=label, variable=value)
    check.grid(row=row, column=column, sticky="w", padx=4, pady=3)
    panel.controls.append(check)


class ComponentsPanel(OperationPanel):
    def __init__(self, parent, directory):
        from tkinter import ttk
        super().__init__(parent, "Установка по компонентам", HOST_NOTE)
        self.field("directory", "Личный каталог журнала (0700)", path="directory", readonly=True, initial=directory)
        self.field("env", "Файл .kodex-env (0600)", path=True, readonly=True)
        self.field("surfaces", "Административные панели", options=tuple(SURFACES))
        grid = ttk.Frame(self.page)
        grid.grid(row=self.page.grid_size()[1], column=0, columnspan=3, sticky="ew")
        for index, (key, label) in enumerate(PARTS.items()):
            option(self, key, label, grid, *divmod(index, 3))
        option(self, "access", "Сохранён второй вход SSH", grid, 3, 0)
        self.bind(ACTIVE, install, HOST_NOTE)
        self.buttons({"reset": "Сброс пустого узла…"}, lambda _: ResetPanel(self.window, self.values["directory"].get()))


class ResetPanel(OperationPanel):
    def __init__(self, parent, directory):
        super().__init__(parent, "Сброс пустого узла", RESET_NOTE)
        self.field("directory", "Каталог журнала", path="directory", readonly=True, initial=directory)
        self.field("machine", "Имя узла")
        self.field("backup", "Внешняя копия", path=True, readonly=True)
        self.field("digest", "SHA-256 из независимой ведомости")
        self.field("confirmation", "Фраза подтверждения")
        option(self, "access", "Проверен независимый вход", self.page, self.page.grid_size()[1], 0)
        option(self, "empty", "Пустой узел согласован, копия проверена", self.page, self.page.grid_size()[1], 1)
        self.bind({key: ACTIONS["reset-" + key] for key in ACTIVE}, reset, RESET_NOTE)
