"""Доступ к отдельному узлу разработки. Корневые и пользовательские шаги разделены."""

import base64
from datetime import datetime, timezone
import ipaddress
import json
import os
from pathlib import Path
import pwd
import re
import stat
import subprocess

import portable_wizard as wizard
from portable_operation import (INVALID, OperationPanel, Review, Scope, UNRESOLVED, digest, helm_storage, invoke,
                                perform, prior, reconcile, receipt, unresolved_legacy, witness, workspace)
from portable_release_steps import target

STEPS = {"host": "Подготовить новый узел", "resume": "Продолжить подготовку узла",
         "route": "Опубликовать маршрут",
         "client": "Установить клиент", "login": "Проверить вход через GitHub"}
ACTIONS = {"review": "Проверить", "apply": "Выполнить…", "readback": "Сверить результат"}
HINTS = {
    "host": "Только на свободном узле разработки от root. Сохраните резервный вход до проверки с другого рабочего места.",
    "resume": "Сначала сверьте результат. Выберите тот же план и журнал своей незавершённой установки. Сохраните резервный вход.",
    "route": "На том же узле от root. Helm и чужие объекты блокируют изменение. После сбоя сверьте результат, затем проверьте остаток в том же журнале.",
    "client": "Выполните на рабочем месте обычного пользователя. Заменяются только клиент и обёртка Kodex.",
    "login": "Выполните на рабочем месте обычного пользователя. После подтверждения завершите вход в браузере.",
}
K3S = Path("/etc/rancher/k3s/k3s.yaml")
MARKER = Path("/var/lib/kodex-dev/cluster-identity.json")
CA = Path("/var/lib/teleport/certs/internal-ca.crt")
LOGIN = "kodex-teleport"
GROUP = "kodex-teleport-dev-observers"
CLIENT = wizard.ROOT / "tools/dev/install-tsh-client.sh"


def check(value):
    wizard.require(value, INVALID)


def domain(value):
    check(len(value) <= 253 and "." in value and value.split(".")[-1].isalpha()
          and all(re.fullmatch(r"[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?", part) for part in value.split(".")))
    return value


def private(path):
    info = path.lstat()
    check(path.resolve(strict=True) == path and stat.S_ISREG(info.st_mode) and info.st_nlink == 1
          and info.st_uid == 0 and stat.S_IMODE(info.st_mode) == 0o600 and 0 < info.st_size <= 65536)
    return (info.st_dev, info.st_ino, info.st_ctime_ns, info.st_size)


def verify_marker(config, uid):
    private(MARKER)
    check(MARKER.stat().st_gid == 0)
    view = json.loads(wizard.read_file(Path(config["kubeconfig"]), 8 << 20, private=True))
    cluster = view["clusters"][0]["cluster"]
    ca = base64.b64decode(cluster["certificate-authority-data"], validate=True)
    check(ca and "proxy-url" not in cluster and
          wizard.read_json(MARKER) == dict(version=1, apiEndpoint=cluster["server"], clusterUID=uid,
                                           caSHA256=wizard.checksum(ca)))


def address_list(value, family):
    if not value:
        return ""
    check("%" not in value)
    addresses = [ipaddress.ip_address(part.strip()) for part in value.split(",")]
    check(len(set(addresses)) == len(addresses) <= 32 and
          all(ip.version == family and ip.is_global and not ip.is_multicast for ip in addresses))
    return ",".join(map(str, sorted(addresses)))


def check_dns(host, ipv4, ipv6):
    check(ipv4 or ipv6)
    for record, expected in (("A", ipv4), ("AAAA", ipv6)):
        raw = invoke(["dig", "+time=5", "+tries=1", "+short", record, host], 8, keep=32768)
        observed = {str(ipaddress.ip_address(line)) for line in raw.decode().splitlines() if not line.endswith(".")}
        check(observed == (set(expected.split(",")) if expected else set()))


def bootstrap(kind, config, mode, args):
    file = "bootstrap-host.sh" if kind == "host" else "bootstrap.sh"
    raw = invoke([str(wizard.ROOT / "infra/teleport" / file), "--mode", mode, *args], 1200,
                 kubeconfig=config["kubeconfig"], helm_inventory=kind == "route")
    lines = raw.decode().strip().splitlines()
    if kind == "route" and mode == "inventory":
        check(len(lines) == 1 and wizard.HEX.fullmatch(lines[0]))
        return lines[0]
    suffix = "preflight completed" if mode == "preflight" else "bootstrap completed: " + mode
    check(lines[-1] == f"Kodex Teleport {kind} {suffix}")
    if kind == "host" and mode == "preflight" and "--resume-host" in args:
        match = re.fullmatch(r"Kodex Teleport host checkpoint: ([0-6]) ([0-9a-f]{64})", lines[-2])
        check(match)
        return int(match[1]), match[2]
    if kind == "route" and mode == "preflight":
        match = re.fullmatch(r"Kodex Teleport route identity: ([0-9a-f]{64})", lines[-2])
        baseline = re.fullmatch(r"Kodex Teleport route baseline: ((?:-|[a-zA-Z0-9-]+:[0-9]+)"
                                r"(?:,(?:-|[a-zA-Z0-9-]+:[0-9]+)){9}) ([a-f0-9]{64}) ([0-9])", lines[-3])
        check(match and baseline)
        return dict(inventory=match[1], rows=baseline[1], ca=baseline[2]), int(baseline[3])


def route_checkpoint(folder, scope, identity, record):
    check(record["action"] == "route" and record["evidence"] and not unresolved_legacy(folder, scope))
    path = folder / ("teleport-route-" + record["attempt"])
    plan = wizard.read_json(path / "plan.json")
    check(plan.pop("attempt") == record["attempt"] and set(plan) == {"inventory", "rows", "ca"})
    evidence = digest([str(scope), identity, plan])
    check(record["evidence"] == witness(evidence))
    return ["--route-checkpoint", str(path)], evidence, plan


def server(step, action, fields, folder, approved):
    if step == "route" or action != "readback":
        helm_storage(inventory=True)
    check(os.geteuid() == 0 and os.getuid() == 0)
    host = domain(fields["host"])
    team, org = fields["team"], fields["organization"]
    check(re.fullmatch(r"[A-Za-z0-9](?:[A-Za-z0-9-]{0,37}[A-Za-z0-9])?", org)
          and re.fullmatch(r"[a-z0-9](?:[a-z0-9-]{0,98}[a-z0-9])?", team))
    files = [wizard.path_of(fields[key]) for key in ("app", "secret")]
    check(files[0] != files[1] and all(not path.is_relative_to(wizard.ROOT) for path in files))
    pins = [private(file) for file in files]
    check(not K3S.is_symlink() and K3S.resolve(strict=True) == K3S)
    with target(dict(context=fields["context"], kubeconfig=str(K3S))) as (config, identity):
        _, uid, revision = identity
        check(fields["revision"] == revision and fields["uid"] == uid)
        verify_marker(config, uid)
        check(invoke(["git", "remote", "get-url", "origin"], 10).strip() in
              (b"https://github.com/codex-k8s/kodex.git", b"git@github.com:codex-k8s/kodex.git"))
        check(not any(os.path.lexists(wizard.ROOT / name) for name in (".env", ".kodex-env", ".kodex-remote-env")))
        common = ["--host", host, "--backend-address", "10.254.254.1", "--kubernetes-group", GROUP]
        owner = [*common, "--new-host-only", "--kube-cluster-name", "kodex-dev", "--kubeconfig", config["kubeconfig"],
                 "--ssh-login", LOGIN, "--github-organization", org, "--github-team", team,
                 "--github-client-id-file", str(files[0]), "--github-client-secret-file", str(files[1])]
        inventory_args = [*common, "--preserve-existing", "--context", config["context"], "--backend-ca-file", str(CA),
                          "--ingress-class", "traefik", "--cluster-issuer", "letsencrypt-production"]
        route = []
        message = "Проверены служба Teleport, учётная запись, роль GitHub, кластер и сертификат узла."
        change = ("Будут созданы служба от root, сертификат и пользователь kodex-teleport с заблокированным паролем. "
                  "Команда получит SSH-доступ к узлу разработки и группу диагностики Kubernetes.")
        if step == "route":
            ipv4 = address_list(fields["ipv4"], 4)
            ipv6 = address_list(fields["ipv6"], 6) if fields["ipv6"] else ""
            check_dns(host, ipv4, ipv6)
            route = [*inventory_args, "--allowed-ipv4-addresses", ipv4, "--allowed-ipv6-addresses", ipv6]
            change = (f"Публичный HTTPS, сертификат, маршрут Traefik и роль диагностики Kubernetes для {GROUP}. "
                      f"Адреса {ipv4} {ipv6}. Сохраняется прежний выпуск. Проверка ACME создаст временные объекты "
                      "в kodex-acme-preflight и передаст имя сервера в letsdebug.net, check-host.net и при необходимости tcpdata.com.")
            message = "Проверены узел, сертификат, маршрут и роль. Отдельно проверьте пользовательский вход."
        original = "host" if step == "resume" else step
        scope = Scope("teleport-" + original, uid, digest([host, org, team, route, revision, pins]))

        def check_target():
            check(wizard.namespace_uid(config, "kube-system") == uid and pins == [private(path) for path in files])
            verify_marker(config, uid)

        def readback(checkpoint=()):
            check_target()
            previous = prior(folder, scope) if original == "host" else None
            proof = ["--host-attempt", previous["attempt"]] if previous and previous["state"] in UNRESOLVED else []
            bootstrap("host", config, "readback", [*owner, *proof])
            if route:
                check_dns(host, ipv4, ipv6)
                bootstrap("route", config, "readback", [*route, *checkpoint])
            check_target()
            return dict(uid=uid, host=host, step=step, revision=revision, group=GROUP, team=team, organization=org)

        if action == "readback":
            with wizard.lock_directory(folder):
                checkpoint, evidence = [], None
                previous = prior(folder, scope)
                if route and previous and previous["state"] in UNRESOLVED and previous["evidence"]:
                    checkpoint, evidence, _ = route_checkpoint(folder, scope, identity, previous)
                reconcile(folder, scope, original, "VERIFIED", readback(checkpoint), evidence=evidence)
                return message + "\n" + receipt(folder, scope, STEPS)

        # Как в remote-dev.sh, до настройки хоста нужна опись даже без сертификата.
        # Она связывает подтверждение с маршрутом, сохраняя адрес прежнего журнала.
        def host_inventory():
            return bootstrap("route", config, "inventory", inventory_args)

        def validate_host():
            check(route_hash == host_inventory())
            check_target()

        if step == "resume":
            with wizard.lock_directory(folder):
                previous = prior(folder, scope)
                check(previous and previous["action"] == original and previous["state"] in UNRESOLVED)
                check_target()
                route_hash = host_inventory()
                attempt = previous["attempt"]
                continuation = [*owner, "--host-attempt", attempt, "--resume-host"]
                stage, seal = bootstrap("host", config, "preflight", continuation)
                remaining = ("создать пользователя", "подготовить сертификаты и доступ к k3s",
                             "записать настройки", "установить службу", "запустить службу от root",
                             "создать роль доступа", "подключить команду GitHub")
                details = (f"{host} · {org}/{team}\nКластер {uid} · исходники {revision}\n"
                           f"Продолжение попытки {attempt}. Осталось " + ", ".join(remaining[stage:]) +
                           ". Прежние шаги не заменяются. После подключения команда получит доступ к узлу."
                           f"\nОпись маршрута {route_hash}")
                review = Review(step, details, (folder, identity, scope, pins, files, attempt, stage, seal, route_hash))
                if action == "review":
                    return review
                check(approved == review)
                validate_host()
                bootstrap("host", config, "apply", [*continuation, "--reviewed-host-sha256", seal])
                check(reconcile(folder, scope, original, "VERIFIED", readback()))
                return message + "\n" + receipt(folder, scope, STEPS)

        route_hash = None if route else host_inventory()
        if route_hash:
            change += "\nОпись маршрута " + route_hash
        bootstrap("host", config, "readback" if route else "preflight", owner)
        # Отпечаток разрешает только запись. Сверка после неё читает новую опись.
        evidence = None
        plan = None
        if route:
            with wizard.lock_directory(folder):
                check_target()
                previous = prior(folder, scope)
                if previous and previous["state"] in UNRESOLVED:
                    checkpoint, evidence, baseline = route_checkpoint(folder, scope, identity, previous)
                    plan, count = bootstrap("route", config, "preflight", [*route, *checkpoint])
                    check(plan["ca"] == baseline["ca"] and (count or plan == baseline))
                    wizard.require(count < 9, "OPERATION_READBACK_REQUIRED")
                    attempt = previous["attempt"]
                    details = (f"{host} · {org}/{team}\nКластер {uid} · исходники {revision}\n{change}\n"
                               f"Продолжение попытки {attempt}. Проверено {count} из 9. "
                               f"После повторной проверки ACME будут записаны только оставшиеся объекты ({9-count}). "
                               f"Текущая опись {plan['inventory']}")
                    review = Review(step, details, (folder, identity, scope, pins, files, attempt, plan, count))
                    if action == "review":
                        return review
                    check(approved == review)
                    check_target()
                    bootstrap("route", config, "apply", [*route, *checkpoint, "--reviewed-route-sha256", plan["inventory"]])
                    check(reconcile(folder, scope, original, "VERIFIED", readback(checkpoint), evidence=evidence))
                    return message + "\n" + receipt(folder, scope, STEPS)
                plan, count = bootstrap("route", config, "preflight", route)
                check(count == 0)
                evidence = digest([str(scope), identity, plan])
                change += "\nОпись до публикации " + plan["inventory"]
        review = Review(step, f"{host} · {org}/{team}\nКластер {uid} · исходники {revision}\n{change}",
                        (folder, identity, scope, pins, files, plan if route else route_hash))
        if action == "review":
            return review

        def prepare(attempt):
            path = folder / ("teleport-route-" + attempt)
            path.mkdir(mode=0o700)
            wizard.write_json(path / "plan.json", dict(plan, attempt=attempt))
            wizard.sync_directory(folder)

        def apply():
            record = prior(folder, scope)
            check(record and record["state"] == "STARTED" and record["action"] == step)
            checkpoint = []
            if step == "host":
                bootstrap(step, config, "apply", [*owner, "--host-attempt", record["attempt"]])
            else:
                checkpoint, _, _ = route_checkpoint(folder, scope, identity, record)
                bootstrap(step, config, "apply", [*route, *checkpoint, "--reviewed-route-sha256", plan["inventory"]])
            readback(checkpoint)
            return message

        return perform(folder, scope, review, approved, apply, validate=check_target if route else validate_host,
                       prepare=prepare if route else None, evidence=evidence)


def client_lock():
    raw = wizard.read_file(wizard.ROOT / "tools/install/components.lock.json", 1 << 20)
    record, = (item for item in json.loads(raw)["artifacts"] if item["name"] == "teleport-client")
    check(re.fullmatch(r"\d+\.\d+\.\d+", record["version"]) and wizard.HEX.fullmatch(record["sha256"])
          and record["url"] == "https://cdn.teleport.dev/teleport-v" + record["version"] + "-linux-amd64-bin.tar.gz")
    return record


def client_call(mode):
    check(invoke([str(CLIENT), mode], 600).strip() == f"Kodex Teleport client installation completed: {mode}".encode())


def login(wrapper, host):
    keys = ("HOME", "PATH", "LANG", "DISPLAY", "WAYLAND_DISPLAY", "XAUTHORITY", "XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS")
    env = {key: os.environ[key] for key in keys if key in os.environ}
    check(env.get("DISPLAY") or env.get("WAYLAND_DISPLAY"))
    subprocess.run([str(wrapper), "login", "--proxy=" + host + ":443", "--auth=github"], env=env,
                   stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
                   check=True, timeout=220, umask=0o077)


def status(wrapper, host):
    raw = invoke([str(wrapper), "status", "--format=json"], 20, keep=1 << 20)
    active = json.loads(raw, object_pairs_hook=wizard.unique_fields)["active"]
    until = datetime.fromisoformat(active["valid_until"].replace("Z", "+00:00"))
    check(active["profile_url"].rstrip("/") in ("https://" + host, "https://" + host + ":443")
          and active["cluster"] == host and active["roles"] == ["kodex-dev-access"]
          and active["logins"] == [LOGIN] and until > datetime.now(timezone.utc))
    return until.isoformat()


def client(step, action, fields, folder, approved):
    uid = os.getuid()
    check(uid > 0 and os.geteuid() == uid)
    home = Path(pwd.getpwuid(uid).pw_dir)
    check(Path.home() == home and home.resolve(strict=True) == home)
    wrapper = home / ".local/bin/tsh-kodex"
    binary = home / ".local/lib/kodex-teleport/tsh"
    lock = client_lock()
    host = domain(fields["host"]) if step == "login" else ""
    scope = Scope("teleport-" + step, str(uid), digest([str(home), host, lock]))
    message = ("Сеанс GitHub и роль доступа проверены. Отдельно проверьте SSH и доступность API Kubernetes."
               if host else "Клиент и отдельная обёртка Kodex проверены.")

    def check_target():
        for path in (wrapper, binary, home / ".tsh-kodex-home"):
            check(path.resolve() == path)
            if path.exists():
                info = path.lstat()
                check(info.st_uid == uid and not info.st_mode & 0o022 and
                      (stat.S_ISDIR(info.st_mode) if path.name == ".tsh-kodex-home" else
                       stat.S_ISREG(info.st_mode) and info.st_nlink == 1))
        check(client_lock() == lock)

    def readback():
        check_target()
        client_call("readback")
        return {"version": lock["version"], "until": status(wrapper, host) if host else None}

    check_target()
    if action == "readback":
        with wizard.lock_directory(folder):
            reconcile(folder, scope, step, "VERIFIED", readback())
            return message + "\n" + receipt(folder, scope, STEPS)
    if host:
        client_call("readback")
        change = f"Вход через GitHub на https://{host}:443 обновит локальный профиль Kodex. Завершите вход в браузере."
    else:
        change = f"Установка или замена {binary} и {wrapper}. Архив {lock['sha256']}"
    review = Review(step, f"Teleport {lock['version']} · UID {uid}\n{change}", (scope, folder))
    if action == "review":
        return review

    def apply():
        if host:
            login(wrapper, host)
        else:
            client_call("apply")
        readback()
        return message

    return perform(folder, scope, review, approved, apply, validate=check_target)


def execute(action, fields, approved=None):
    check(action in ACTIONS)
    step = next(key for key, name in STEPS.items() if name == fields["step"])
    handler = server if step in ("host", "resume", "route") else client
    return handler(step, action, fields, workspace(fields["directory"]), approved)


class TeleportPanel(OperationPanel):
    def __init__(self, parent):
        super().__init__(parent, "Доступ Teleport", HINTS["host"])
        self.field("step", "Операция", options=list(STEPS.values()))
        self.field("directory", "Личный журнал (0700)", path="directory", readonly=True)
        self.optional = []
        for steps, key, label, options in (
            (("host", "resume", "route", "login"), "host", "Имя сервера DNS", {}),
            (("host", "resume", "route"), "context", "Контекст k3s", dict(initial="default")),
            (("host", "resume", "route"), "uid", "Ожидаемый UID kube-system", {}),
            (("host", "resume", "route"), "revision", "Согласованный коммит", {}),
            (("host", "resume", "route"), "organization", "Организация GitHub", dict(initial="codex-k8s")),
            (("host", "resume", "route"), "team", "Команда GitHub", dict(initial="kodex-teleport-admins")),
            (("host", "resume", "route"), "app", "Файл Client ID (0600)", dict(path=True, readonly=True)),
            (("host", "resume", "route"), "secret", "Файл Client secret (0600)", dict(path=True, readonly=True)),
            (("route",), "ipv4", "Разрешённые адреса IPv4", {}),
            (("route",), "ipv6", "IPv6, если используется", {}),
        ):
            row = self.page.grid_size()[1]
            self.field(key, label, **options)
            self.optional.append((steps, self.page.grid_slaves(row=row)))
        self.bind(ACTIONS, execute, HINTS["host"])

    def invalidate(self, *_):
        step = next(key for key, value in STEPS.items() if value == self.values["step"].get())
        self.info = HINTS[step]
        for steps, controls in self.optional:
            for control in controls:
                control.grid() if step in steps else control.grid_remove()
        super().invalidate()
