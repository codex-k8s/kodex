"""Терминальный мастер и автоматизация штатной переносимой установки Kodex."""

import argparse
from contextlib import contextmanager
import fcntl
import hashlib
import json
import os
from pathlib import Path
import re
import stat
import subprocess
import sys
import tempfile


ROOT = Path(__file__).resolve().parents[2]
FORMAT = "kodex.portable-wizard/v1"
PREFLIGHT_FORMAT = "kodex.portable-wizard-preflight/v1"
HEX = re.compile(r"[0-9a-f]{64}")
UID = re.compile(r"[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}")
IDENTITY = {"bundled": "Встроенный Keycloak", "external": "Внешний провайдер входа (OIDC)"}
TLS = {"managed": "HTTPS в кластере", "external": "Внешний HTTPS-прокси → HTTP/80"}
REQUIRED = {"schema", "identity", "tls", "context", "kubeconfig", "render", "render_sha256"}
OPTIONS = {
    "image_policy_inputs_mode": ("direct", "versioned"),
    "clamav_mode": ("enabled", "disabled"),
    "artifact_antivirus_mode": ("required", "disabled"),
    "clamav_storage_profile": ("shared-rwx", "node-local-rwo"),
}
INGRESS = ("ingress_namespace", "ingress_deployment", "ingress_service")
OPTIONAL = set(OPTIONS) | set(INGRESS) | {"oidc_ca_file"}


class Rejected(Exception):
    """Возврат закрытого диагностического кода без содержимого входных файлов."""


def require(condition, code):
    if not condition:
        raise Rejected(code)


def checksum(raw):
    return hashlib.sha256(raw).hexdigest()


def path_of(value):
    require(isinstance(value, str) and value.startswith("/") and
            value.isprintable() and
            not value.startswith("//") and ".." not in Path(value).parts,
            "ABSOLUTE_PATH_REQUIRED")
    return Path(value)


def private_directory(path):
    info = path.lstat()
    require(stat.S_ISDIR(info.st_mode) and info.st_uid == os.getuid() and stat.S_IMODE(info.st_mode) == 0o700,
            "PRIVATE_WORK_DIRECTORY_REQUIRED")


def read_file(path, limit, *, private=False):
    descriptor = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
    with os.fdopen(descriptor, "rb") as stream:
        info = os.fstat(stream.fileno())
        require(stat.S_ISREG(info.st_mode) and info.st_size <= limit, "INPUT_FILE_REJECTED")
        if private:
            require(info.st_uid == os.getuid() and not info.st_mode & 0o077 and info.st_nlink == 1,
                    "PRIVATE_INPUT_REQUIRED")
        raw = stream.read(limit + 1)
    require(len(raw) <= limit, "INPUT_FILE_REJECTED")
    return raw


def unique_fields(items):
    result = {}
    for key, value in items:
        require(key not in result, "DUPLICATE_JSON_FIELD")
        result[key] = value
    return result


def read_json(path):
    return json.loads(read_file(path, 256 * 1024, private=True), object_pairs_hook=unique_fields)


def write_json(path, value):
    require(not path.exists() and not path.is_symlink(), "RECEIPT_ALREADY_EXISTS")
    with tempfile.NamedTemporaryFile(mode="w", encoding="utf-8", dir=path.parent, delete=False) as stream:
        temporary = Path(stream.name)
        try:
            json.dump(value, stream, indent=2, ensure_ascii=False)
            stream.write("\n")
            stream.flush()
            os.fsync(stream.fileno())
            os.replace(temporary, path)
        finally:
            temporary.unlink(missing_ok=True)


@contextmanager
def lock_directory(state):
    descriptor = os.open(state / ".operation.lock", os.O_CREAT | os.O_RDWR | os.O_NOFOLLOW, 0o600)
    try:
        try:
            fcntl.flock(descriptor, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            raise Rejected("WORK_DIRECTORY_IN_USE") from None
        yield
    finally:
        os.close(descriptor)


def validate(config):
    require(type(config) is dict and REQUIRED <= config.keys() <= REQUIRED | OPTIONAL and
            config["schema"] == FORMAT and all(isinstance(value, str) for value in config.values()),
            "CONFIGURATION_SCHEMA_REJECTED")
    require(config["identity"] in IDENTITY and config["tls"] in TLS and
            HEX.fullmatch(config["render_sha256"]), "RELEASE_INPUT_REJECTED")
    require(re.fullmatch(r"[a-zA-Z0-9][a-zA-Z0-9_.:@/-]{0,252}", config["context"]), "CONTEXT_NAME_REJECTED")
    for name in ("kubeconfig", "render", "oidc_ca_file"):
        if name in config:
            path_of(config[name])
    require(("oidc_ca_file" in config) == (config["identity"] == "external"), "EXTERNAL_OIDC_CA_REQUIRED")
    ingress = config.keys() & set(INGRESS)
    require(ingress == (set(INGRESS) if config["tls"] == "external" else set()), "EXACT_PROXY_RESOURCES_REQUIRED")
    for name in ingress:
        require(re.fullmatch(r"[a-z0-9](?:[a-z0-9.-]{0,251}[a-z0-9])?", config[name]), "PROXY_RESOURCE_NAME_REJECTED")
    for name, options in OPTIONS.items():
        require(name not in config or config[name] in options, "PORTABLE_OPTION_REJECTED")
    return config


def installer(config, mode, state, *, target=None):
    cmd = [str(ROOT / "install.sh"), "--portable-release", "--mode", mode,
           "--render", config["render"], "--render-sha256", config["render_sha256"]]
    if mode != "plan":
        cmd += ["--kubeconfig", config["kubeconfig"], "--context", config["context"],
                "--expected-cluster-uid", target["clusterUID"]]
    for name in sorted(config.keys() & OPTIONAL):
        cmd += ["--" + name.replace("_", "-"), config[name]]
    preimage = state / "preimage"
    if mode == "apply":
        cmd += ["--preimage-directory", str(preimage), "--expected-installation-namespace",
                target["namespaceUID"] or "absent"]
    if mode == "readback" and (receipt := preimage / "bootstrap-completion.json").exists():
        private_directory(preimage)
        digest = checksum(read_file(receipt, 4 * 1024 * 1024, private=True))
        cmd += ["--bootstrap-completion-receipt", str(receipt), "--bootstrap-completion-sha256", digest]

    with tempfile.NamedTemporaryFile(prefix=mode + "-", suffix=".log", dir=state, delete=False) as log:
        print(f"{mode} → {log.name}", file=sys.stderr, flush=True)
        result = subprocess.run(cmd, stdin=subprocess.DEVNULL, stdout=log, stderr=subprocess.STDOUT, check=False)
        require(result.returncode == 0, mode.upper() + "_FAILED")
        log.seek(0)
        if mode in {"plan", "preflight"}:
            keyword = "PLANNED" if mode == "plan" else "PREFLIGHT_PASSED"
            entries = []
            for line in log:
                if line.startswith(b"{"):
                    body = json.loads(line)
                    if body.get("status") == keyword:
                        entries.append(body)
            require(len(entries) == 1 and entries[0]["renderSHA256"] == config["render_sha256"], "INSTALLER_RECEIPT_REJECTED")
            return entries[0]
    return None


def kubectl(config, *args):
    command = ["kubectl", "--kubeconfig", config["kubeconfig"], "--context", config["context"],
               "--request-timeout=12s", *args]
    result = subprocess.run(command, stdin=subprocess.DEVNULL, capture_output=True, timeout=16, check=False)
    require(result.returncode == 0, "KUBERNETES_READ_FAILED")
    return json.loads(result.stdout) if result.stdout.strip() else None


def namespace_uid(config, name):
    data = kubectl(config, "get", "namespace", name, "--ignore-not-found", "-o", "json")
    if data is None and name == "kodex-system":
        return None
    uid = data["metadata"]["uid"]
    require(data["kind"] == "Namespace" and data["metadata"]["name"] == name and
            UID.fullmatch(uid), "CLUSTER_IDENTITY_REJECTED")
    return uid


def target_state(config):
    kubeconfig = read_file(path_of(config["kubeconfig"]), 4 * 1024 * 1024, private=True)
    ca = None
    if "oidc_ca_file" in config:
        ca = checksum(read_file(path_of(config["oidc_ca_file"]), 1024 * 1024))
    cluster = namespace_uid(config, "kube-system")
    namespace = namespace_uid(config, "kodex-system")
    installed = kubectl(config, "-n", "kodex-system", "get", "deployment", "control-plane",
                        "--ignore-not-found", "-o", "json") if namespace is not None else None
    return {"clusterUID": cluster, "namespaceUID": namespace, "hasControlPlane": installed is not None,
            "kubeconfigSHA256": checksum(kubeconfig), "oidcCASHA256": ca}


def plan(config, state):
    require(checksum(read_file(path_of(config["render"]), 32 * 1024 * 1024)) == config["render_sha256"],
            "RENDER_DIGEST_MISMATCH")
    result = installer(config, "plan", state)
    require(result["identityMode"] == config["identity"] and result["publicTLSMode"] == config["tls"],
            "SELECTED_PROFILE_DIFFERS_FROM_RENDER")
    return result


def check_storage(config, expected):
    classes = expected["classes"]
    if not classes and not expected["usesDefaultClass"]:
        return {"storageClasses": [], "defaultStorageClass": None, "storageClassUIDs": {}, "volumeProvisioning": "NOT_RUN"}
    current = kubectl(config, "get", "storageclasses", "-o", "json")["items"]
    by_name = {item["metadata"]["name"]: item for item in current}
    require(set(classes) <= by_name.keys(), "STORAGE_CLASS_MISSING")
    defaults = [name for name, item in by_name.items() if
                any(item["metadata"].get("annotations", {}).get(key) == "true" for key in (
                    "storageclass.kubernetes.io/is-default-class", "storageclass.beta.kubernetes.io/is-default-class"))]
    # Kubernetes использует самый новый класс по умолчанию. При совпадении времени выбирает имя по возрастанию.
    defaults.sort()
    defaults.sort(key=lambda name: by_name[name]["metadata"]["creationTimestamp"], reverse=True)
    chosen = defaults[0] if expected["usesDefaultClass"] and defaults else None
    used = set(classes)
    if chosen:
        used.add(chosen)
    return {"storageClasses": classes, "defaultStorageClass": chosen,
            "storageClassUIDs": {name: by_name[name]["metadata"]["uid"] for name in sorted(used)},
            "volumeProvisioning": "NOT_RUN"}


def preflight(config, state):
    candidate = plan(config, state)
    target = target_state(config)
    result = installer(config, "preflight", state, target=target)
    result.update(check_storage(config, candidate["storage"]))
    require(target_state(config) == target, "TARGET_CHANGED_DURING_PREFLIGHT")
    return {"schema": PREFLIGHT_FORMAT, "configuration": config, "target": target, "plan": candidate,
            "preflight": result}


def reconcile(config, state):
    if (state / "preimage").exists():
        return check_installed(config, state)
    receipt = read_json(state / "preflight.json")
    require(receipt["schema"] == PREFLIGHT_FORMAT and receipt["configuration"] == config,
            "PREFLIGHT_CONFIGURATION_MISMATCH")
    target = target_state(config)
    require(receipt["target"] == target, "PREFLIGHT_TARGET_MISMATCH")
    require(not target["hasControlPlane"], "EXISTING_INSTALLATION_REQUIRES_READBACK_OR_UPGRADE")
    current_storage = check_storage(config, receipt["plan"]["storage"])
    require(all(receipt["preflight"][key] == value for key, value in current_storage.items()), "PREFLIGHT_STORAGE_MISMATCH")
    installer(config, "apply", state, target=target)
    return {"status": "APPLIED_AND_READ_BACK", "sourceSHA": receipt["plan"]["sourceSHA"],
            "schemaHeads": receipt["plan"]["schemaHeads"]}


def check_installed(config, state):
    candidate = plan(config, state)
    target = target_state(config)
    if (state / "preflight.json").exists():
        receipt = read_json(state / "preflight.json")
        require(receipt["schema"] == PREFLIGHT_FORMAT and receipt["configuration"] == config and
                target["clusterUID"] == receipt["target"]["clusterUID"], "READBACK_TARGET_MISMATCH")
    installer(config, "readback", state, target=target)
    return {"status": "READ_BACK", "sourceSHA": candidate["sourceSHA"], "schemaHeads": candidate["schemaHeads"]}


def ask(label):
    return input(label + " › ").strip()


def choose(label, options):
    print(label)
    for index, value in enumerate(options.values(), 1):
        print(f"  {index}. {value}")
    indexes = {str(index): option for index, option in enumerate(options, 1)}
    while True:
        choice = ask("Номер варианта")
        if choice in indexes:
            return indexes[choice]
        print("Введите номер из списка или завершите мастер через Ctrl+C.")


def collect():
    print("\n1/3  Профиль и целевой кластер")
    identity = choose("Вход в платформу", IDENTITY)
    tls = choose("Публичный HTTPS", TLS)
    print("Укажите заранее подготовленный render и SHA-256 из ведомости поставки.")
    config = {"schema": FORMAT, "identity": identity, "tls": tls,
              "render": ask("Абсолютный путь к render.yaml"), "render_sha256": ask("SHA-256 render"),
              "kubeconfig": ask("Абсолютный путь к kubeconfig"), "context": ask("Имя контекста Kubernetes")}
    if identity == "external":
        config["oidc_ca_file"] = ask("Абсолютный путь к CA внешнего OIDC")
    if tls == "external":
        config.update(zip(INGRESS, [ask("Namespace выделенного ingress"), ask("Имя ingress-контроллера"),
                                    ask("Имя ingress Service")], strict=True))
    return validate(config)


def show_receipt(receipt):
    candidate = receipt["plan"]
    config = receipt["configuration"]
    target = receipt["target"]
    print(f"  {IDENTITY[config['identity']]} · {TLS[config['tls']]}")
    print(f"  Контекст {config['context']} · кластер {target['clusterUID']}")
    print(f"  Ревизия {candidate['sourceSHA']}")
    print(f"  SHA-256 render\n    {candidate['renderSHA256']}")
    print(f"  SHA-256 ведомости поставки\n    {candidate['releaseLockSHA256']}")
    print(f"  Образы в плане — {len(candidate['images'])}. Полный список в журнале плана.")
    print("  Миграции " + ", ".join(f"{name}={version}" for name, version in sorted(candidate["schemaHeads"].items())))
    storage = receipt["preflight"]
    classes = storage["storageClasses"] + ([storage["defaultStorageClass"]] if storage["defaultStorageClass"] else [])
    if classes:
        print("  Классы хранения " + ", ".join(sorted(set(classes))))
    if candidate["storage"]["usesDefaultClass"] and not storage["defaultStorageClass"]:
        print("  Класс хранения по умолчанию отсутствует. Проверьте статические тома для PVC без класса.")
    if candidate["storage"]["usesStaticVolumes"]:
        print("  Требуются статические тома. Сверьте подготовленные PV.")
    print("  Проверьте вход и доступность внешних систем из Pod после установки.")


def interactive(config, state):
    config = collect() if config is None else config
    saved = state / "installation.json"
    if not saved.exists():
        write_json(saved, config)
    else:
        require(read_json(saved) == config, "WORK_DIRECTORY_PROFILE_CHANGED")
    print("\n2/3  План и проверки без записи в кластер", flush=True)
    if (state / "preflight.json").exists():
        receipt = read_json(state / "preflight.json")
        require(receipt["configuration"] == config and receipt["schema"] == PREFLIGHT_FORMAT, "PREFLIGHT_CONFIGURATION_MISMATCH")
    else:
        receipt = preflight(config, state)
        write_json(state / "preflight.json", receipt)
    show_receipt(receipt)
    if (state / "preimage").exists() or target_state(config)["hasControlPlane"]:
        print("\n3/3  Проверка действующей установки")
        print("Для изменения установленной версии используйте её инструкцию обновления.")
        if ask("Enter — завершить, 1 — сверить фактическую установку") == "1":
            return check_installed(config, state)
        return {"status": "PLANNED"}
    print("\n3/3  Применение")
    print(f"План сохранён в {saved}. Enter завершает мастер без изменений в кластере.")
    if ask(f"Для применения введите имя контекста {config['context']}") != config["context"]:
        return {"status": "PLANNED"}
    return reconcile(config, state)


def run(args, state):
    config = validate(read_json(path_of(args.config))) if args.config is not None else None
    if args.phase is None:
        require(sys.stdin.isatty() and sys.stdout.isatty(), "TERMINAL_OR_EXPLICIT_PHASE_REQUIRED")
        import readline  # Позволяет исправить уже введённый путь в терминале.

        readline.set_auto_history(False)
        return interactive(config, state)
    require(config is not None, "CONFIGURATION_REQUIRED")
    if args.phase == "preflight":
        require(not (state / "preflight.json").exists(), "PREFLIGHT_RECEIPT_ALREADY_EXISTS")
        result = preflight(config, state)
        write_json(state / "preflight.json", result)
        return result["preflight"]
    actions = {"plan": plan, "apply": reconcile, "readback": check_installed}
    return actions[args.phase](config, state)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--state-directory", required=True, help="Существующий приватный каталог с правами 0700")
    parser.add_argument("--config", help="Приватный профиль установки JSON, сохранённый мастером")
    parser.add_argument("--phase", choices=("plan", "preflight", "apply", "readback"),
                        help="Режим без TUI. Требует --config")
    args = parser.parse_args()
    os.umask(0o077)
    try:
        state = path_of(args.state_directory)
        private_directory(state)
        with lock_directory(state):
            result = run(args, state)
        print(json.dumps(result, ensure_ascii=False))
        return 0
    except Rejected as error:
        print(f"Portable wizard rejected: {error}", file=sys.stderr)
        return 1
    except (OSError, KeyError, TypeError, ValueError, subprocess.SubprocessError):
        print("Portable wizard rejected: INPUT_OR_DEPENDENCY_FAILED", file=sys.stderr)
        return 1
    except (EOFError, KeyboardInterrupt):
        print("\nPortable wizard cancelled; inspect readback before retrying an interrupted apply", file=sys.stderr)
        return 130


if __name__ == "__main__":
    sys.exit(main())
