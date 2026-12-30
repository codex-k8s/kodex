"""Терминальный мастер и автоматизация штатной переносимой установки Kodex."""

import argparse
from contextlib import contextmanager
from dataclasses import dataclass, replace
from datetime import datetime, timezone
import fcntl
import hashlib
import ipaddress
import json
import os
from pathlib import Path
import re
import signal
import stat
import subprocess
import sys
import tempfile
from urllib.parse import urlsplit

import yaml

import bootstrap_completion
import clamav_profile
import egress_secret_access
import kubernetes_api_profile
import image_policy_inputs
import portable_storage_probe as storage_probe
from deployment_profile import Rejected as ProfileRejected, safe_render_documents
from portable_preflight import DEPENDENCY_FAILURE_HELP, PREFLIGHT_REJECTION

ROOT = Path(__file__).resolve().parents[2]
FORMAT = "kodex.portable-wizard/v1"
PREFLIGHT_FORMAT = "kodex.portable-wizard-preflight/v1"
READBACK_FILENAME = "verified-installation.json"
PORTABLE_FORMAT = "kodex.portable-install-profile/v1"
RESUME_READY = "PUBLISHED_AUTHORITY_RESUME_PREFLIGHT_PASSED"
INITIAL_RESUME_READY = "INITIAL_AUTHORITY_RESUME_PREFLIGHT_PASSED"
RESUME_MODES = {"resume-plan", "resume"}
INITIAL_RESUME_MODES = {"initial-resume-plan", "initial-resume"}
WORKLOAD_RESUME_READY = "WORKLOAD_BOOTSTRAP_RESUME_PREFLIGHT_PASSED"
WORKLOAD_RESUME_MODES = {"workload-resume-plan", "workload-resume"}
WORKLOAD_PROFILES = {
    "workloads": (None, None),
    "workloads-api": (kubernetes_api_profile.transform, "--repair-kubernetes-api-endpoints"),
    "workloads-egress": (egress_secret_access.transform, "--repair-egress-secret-access"),
}
WORKLOAD_ATTEMPT = "workload-resume"
PORTABLE_FIELDS = {"schema", "identity", "tls", "render_sha256", "source_sha", "release_lock_sha256", "options"}
RENDER_SIZE_LIMIT = 32 * 1024 * 1024
KUBECONFIG_SIZE_LIMIT = 4 * 1024 * 1024
OIDC_CA_SIZE_LIMIT = 1024 * 1024
STATIC_KUBECONFIG_REQUIRED = "STATIC_KUBECONFIG_REQUIRED"
CONNECTION_FILE_HELP = {
    STATIC_KUBECONFIG_REQUIRED: (
        "Для установки выберите kubeconfig со встроенным токеном или клиентским сертификатом и ключом. "
        "Внешние обработчики входа, файлы токенов, подмена пользователя и прокси в kubeconfig не поддерживаются."
    ),
    "KUBECONFIG_FILE_UNAVAILABLE": "Укажите читаемый kubeconfig текущего пользователя с правами 0600.",
    "OIDC_CA_FILE_UNAVAILABLE": "Укажите читаемый PEM-файл с CA внешнего OIDC.",
}
OPERATION_INPUT_CHANGED = "OPERATION_INPUT_CHANGED"
HEX = re.compile(r"[0-9a-f]{64}")
UID = re.compile(r"[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}")
CONTEXT_NAME = re.compile(r"[a-zA-Z0-9][a-zA-Z0-9_.:@/-]{0,252}")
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
TLS_IPS = {"tls_ipv4": (4, "KODEX_PUBLIC_TLS_ALLOWED_IPV4_ADDRESSES"),
           "tls_ipv6": (6, "KODEX_PUBLIC_TLS_ALLOWED_IPV6_ADDRESSES")}
FLAGS = set(OPTIONS) | set(INGRESS) | {"oidc_ca_file"}
SIGNED = {"signed_tag", "signed_bundle", "source_profile", "source_profile_sha256"}
OPTIONAL = FLAGS | set(TLS_IPS) | SIGNED
TARGET_FIELDS = {"context", "kubeconfig", "render"}
TARGET_OPTIONAL = set(INGRESS) | set(TLS_IPS) | {"oidc_ca_file", "signed_bundle", "source_profile"}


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


def input_bytes(config, name, limit, *, private=False):
    try:
        return read_file(path_of(config[name]), limit, private=private)
    except (OSError, Rejected):
        field = name.removesuffix("_file").upper()
        raise Rejected(f"{field}_FILE_UNAVAILABLE") from None


def sync_directory(path):
    descriptor = os.open(path, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
    try:
        os.fsync(descriptor)
    finally:
        os.close(descriptor)


def write_json(path, value, *, replace=False):
    require(not path.is_symlink() and (replace or not path.exists()), "RECEIPT_ALREADY_EXISTS")
    with tempfile.NamedTemporaryFile(mode="w", encoding="utf-8", dir=path.parent, delete=False) as stream:
        temporary = Path(stream.name)
        try:
            json.dump(value, stream, indent=2, ensure_ascii=False)
            stream.write("\n")
            stream.flush()
            os.fsync(stream.fileno())
            os.replace(temporary, path)
            sync_directory(path.parent)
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
        os.set_inheritable(descriptor, True)
        yield
    finally:
        os.close(descriptor)


def validate(config):
    require(type(config) is dict and REQUIRED <= config.keys() <= REQUIRED | OPTIONAL and
            config["schema"] == FORMAT and all(isinstance(value, str) for value in config.values()),
            "CONFIGURATION_SCHEMA_REJECTED")
    require(config["identity"] in IDENTITY and config["tls"] in TLS and
            HEX.fullmatch(config["render_sha256"]), "RELEASE_INPUT_REJECTED")
    require(CONTEXT_NAME.fullmatch(config["context"]), "CONTEXT_NAME_REJECTED")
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
    for name in config.keys() & TLS_IPS.keys():
        require(config["tls"] == "managed", "MANAGED_TLS_ADDRESSES_ONLY")
        try:
            addresses = [ipaddress.ip_address(part) for part in config[name].split(",")]
        except ValueError:
            raise Rejected("PUBLIC_TLS_ADDRESS_LIST_REJECTED") from None
        require(len(set(addresses)) == len(addresses) and
                all(address.version == TLS_IPS[name][0] and "%" not in str(address) for address in addresses),
                "PUBLIC_TLS_ADDRESS_LIST_REJECTED")
    if SIGNED & config.keys():
        require({"signed_tag", "signed_bundle"} <= config.keys() and config["signed_tag"]
                and config["signed_tag"].isprintable(), "SIGNED_RELEASE_REQUIRED")
        private_directory(path_of(config["signed_bundle"]))
        if "source_profile" in config:
            raw = source_bytes(config)
            config = config | {"source_profile_sha256": checksum(raw)}
        else:
            require("source_profile_sha256" not in config, "SIGNED_RELEASE_REQUIRED")
    return config


def source_bytes(config):
    raw = input_bytes(config, "source_profile", 8192, private=True)
    require("source_profile_sha256" not in config or checksum(raw) == config["source_profile_sha256"],
            "RELEASE_SOURCE_CHANGED")
    return raw


def release_selection(config):
    """При переносе сохраняем только выбор издателя. Локальные пути остаются на исходной машине."""
    if "signed_tag" not in config:
        return {}
    result = {"signed_tag": config["signed_tag"]}
    if "source_profile" in config:
        source = json.loads(source_bytes(config), object_pairs_hook=unique_fields)
        identity = [source[key] for key in ("repository", "channel", "signerSHA256")]
        result["issuer_sha256"] = checksum(json.dumps(identity, separators=(",", ":")).encode())
    return result


def read_portable_profile(path):
    profile = read_json(path)
    require(type(profile) is dict and PORTABLE_FIELDS <= profile.keys() <= PORTABLE_FIELDS | {"signed_tag", "issuer_sha256"} and
            profile["schema"] == PORTABLE_FORMAT and
            all(isinstance(profile[key], str) for key in profile.keys() - {"options"}) and
            ("issuer_sha256" not in profile or ("signed_tag" in profile and HEX.fullmatch(profile["issuer_sha256"]))) and
            profile["identity"] in IDENTITY and profile["tls"] in TLS and
            HEX.fullmatch(profile["render_sha256"]) and HEX.fullmatch(profile["release_lock_sha256"]) and
            re.fullmatch(r"[a-f0-9]{40}", profile["source_sha"]), "PORTABLE_PROFILE_REJECTED")
    options = profile["options"]
    require(type(options) is dict and options.keys() == OPTIONS.keys() and
            all(options[name] in choices for name, choices in OPTIONS.items()), "PORTABLE_PROFILE_REJECTED")
    return profile


def restored_configuration(profile, target):
    require(type(target) is dict and TARGET_FIELDS <= target.keys() <= TARGET_FIELDS | TARGET_OPTIONAL,
            "PORTABLE_TARGET_INPUTS_REJECTED")
    require(("signed_tag" in profile) == ("signed_bundle" in target) and
            ("issuer_sha256" in profile) == ("source_profile" in target), "SIGNED_RELEASE_REQUIRED")
    config = validate({
        "schema": FORMAT,
        **({"signed_tag": profile["signed_tag"]} if "signed_tag" in profile else {}),
        "identity": profile["identity"],
        "tls": profile["tls"],
        "render_sha256": profile["render_sha256"],
        **profile["options"],
        **target,
    })
    require(release_selection(config).get("issuer_sha256") == profile.get("issuer_sha256"), "RELEASE_SOURCE_CHANGED")
    return config


def verified_render(config):
    raw = input_bytes(config, "render", RENDER_SIZE_LIMIT)
    require(checksum(raw) == config["render_sha256"], "RENDER_DIGEST_MISMATCH")
    return raw


def render_options(config):
    raw = verified_render(config)
    try:
        resources = [resource for resource in safe_render_documents(raw) if resource is not None]
        owner = clamav_profile.one(resources, 'Deployment', 'control-plane')
        annotations = owner['metadata'].get('annotations', {})
        main = next(container for container in owner['spec']['template']['spec']['containers']
                    if container['name'] == 'control-plane')
        observed = {
            "clamav_mode": annotations.get(clamav_profile.ANNOTATION, "enabled"),
            "clamav_storage_profile": annotations.get(clamav_profile.STORAGE_ANNOTATION, "shared-rwx"),
            "artifact_antivirus_mode": next((row["value"] for row in main.get("env", [])
                if row["name"] == "CONTROL_PLANE_ARTIFACT_ANTIVIRUS_MODE"), "required"),
            "image_policy_inputs_mode": "versioned" if image_policy_inputs.validate_render(resources) else "direct",
        }
    except (yaml.YAMLError, clamav_profile.Rejected, StopIteration, KeyError, TypeError):
        raise Rejected("RENDER_PROFILE_UNAVAILABLE") from None
    result = dict(config)
    for name, value in observed.items():
        require(value in OPTIONS[name] and (name not in config or config[name] == value), "RENDER_OPTION_MISMATCH")
        if value != OPTIONS[name][0] or name in config:
            result[name] = value
    return result


@dataclass(frozen=True)
class WorkloadInputs:
    stage: str
    previous: Path
    previous_sha256: str
    inventory_sha256: str | None = None
    profile: object | None = None


def installation_command(config, mode, state, *, target, completion=None, workload=None, queue=None):
    native_mode = "resume-authority-published" if mode in RESUME_MODES else mode
    if mode in INITIAL_RESUME_MODES:
        native_mode = "resume-authority-bootstrap"
    if mode in WORKLOAD_RESUME_MODES:
        native_mode = "resume-workloads"
    if mode == "queue-upgrade":
        native_mode = "upgrade"
    cmd = [str(ROOT / "install.sh"), "--portable-release", "--mode", native_mode,
           "--render", config["render"], "--render-sha256", config["render_sha256"]]
    require((mode == "queue-upgrade") == (queue is not None), "UPGRADE_EVIDENCE_REQUIRED")
    if mode == "queue-upgrade":
        require(completion is not None and workload is None and UID.fullmatch(target["clusterUID"]) and
                UID.fullmatch(target["namespaceUID"]) and HEX.fullmatch(queue[1]) and HEX.fullmatch(completion[1]),
                "UPGRADE_EVIDENCE_REQUIRED")
        cmd += ["--preimage-directory", str(state / "preimage"), "--allow-reconciled-bootstrap-completion",
                "--parked-queue-receipt", str(queue[0]), "--parked-queue-sha256", queue[1]]
    if mode == "upgrade-readback":
        # Для потерянного ответа разрешена только сверка сохранённой попытки.
        # Квитанции и их отпечатки проверяет тот же установщик, что и в CLI.
        render = path_of(config["render"])
        require(render.name == "candidate-render.yaml" and render.resolve() == render and
                UID.fullmatch(target["clusterUID"]) and UID.fullmatch(target["namespaceUID"]) and
                completion is None and workload is None, "UPGRADE_READBACK_INPUT")
        private_directory(render.parent)
        cmd = [str(ROOT / "install.sh"), "--portable-release", "--mode", "readback",
               "--readback-upgrade-from", str(render.parent), "--render-sha256", config["render_sha256"],
               "--expected-installation-namespace", target["namespaceUID"]]
    if mode != "plan":
        for name in sorted(SIGNED & config.keys()):
            cmd += ["--" + name.replace("_", "-"), config[name]]
        cmd += ["--kubeconfig", config["kubeconfig"], "--context", config["context"],
                "--expected-cluster-uid", target["clusterUID"]]
    if config.get("clamav_mirrors"):
        cmd += ["--clamav-mirrors", config["clamav_mirrors"]]
    for name in sorted(config.keys() & FLAGS):
        cmd += ["--" + name.replace("_", "-"), config[name]]
    preimage = state / "preimage"
    if mode == "apply":
        cmd += ["--preimage-directory", str(preimage), "--expected-installation-namespace",
                target["namespaceUID"] or "absent"]
    if mode in WORKLOAD_RESUME_MODES:
        from portable_workload_profile import Profile, STAGE
        require(workload is not None, "WORKLOAD_PROFILE_REQUIRED")
        cmd += ["--previous-render", str(workload.previous), "--previous-render-sha256", workload.previous_sha256]
        if workload.stage == STAGE:
            require(type(workload.profile) is Profile, "WORKLOAD_PROFILE_REQUIRED")
            cmd.extend(workload.profile.flags())
        else:
            require(workload.stage in WORKLOAD_PROFILES and workload.profile is None, "WORKLOAD_PROFILE_REQUIRED")
            cmd += ["--preserve-observability-profile", "--buildkit-runtime-profile", "standard"]
            if flag := WORKLOAD_PROFILES[workload.stage][1]:
                cmd.append(flag)
        if mode == "workload-resume":
            require(HEX.fullmatch(workload.inventory_sha256 or ""), "WORKLOAD_REVIEW_REQUIRED")
            cmd += ["--expected-resume-inventory-sha256", workload.inventory_sha256]
    if mode in RESUME_MODES | INITIAL_RESUME_MODES | WORKLOAD_RESUME_MODES:
        require(completion is not None, "RESUME_COMPLETION_RECEIPT_REQUIRED")
    if mode in {"resume", "initial-resume", "workload-resume"}:
        cmd += ["--preimage-directory", str(preimage)]
    if mode in {"resume-plan", "initial-resume-plan", "workload-resume-plan"}:
        cmd += ["--resume-check-only"]
    if completion is not None:
        receipt, digest = completion
        cmd += ["--expected-installation-namespace", target["namespaceUID"],
                "--bootstrap-completion-receipt", str(receipt), "--bootstrap-completion-sha256", digest]
    elif mode == "readback":
        cmd += ["--expected-installation-namespace", target["namespaceUID"]]
        receipt = preimage / "bootstrap-completion.json"
        if receipt.exists():
            private_directory(preimage)
            digest = checksum(read_file(receipt, 4 * 1024 * 1024, private=True))
            cmd += ["--bootstrap-completion-receipt", str(receipt), "--bootstrap-completion-sha256", digest]

    return cmd


def invoke_installer(config, mode, state, *, target, completion=None, workload=None, queue=None):
    cmd = installation_command(config, mode, state, target=target, completion=completion, workload=workload, queue=queue)
    variables = connection_environment(config["kubeconfig"] if mode != "plan" else None)
    variables.update({environment: config.get(name, "") for name, (_, environment) in TLS_IPS.items()})
    with tempfile.NamedTemporaryFile(prefix=mode + "-", suffix=".log", dir=state, delete=False) as log:
        print(f"{mode} → {log.name}", file=sys.stderr, flush=True)
        # Дочерняя установка удерживает блокировку каталога, даже если мастер был прерван.
        with subprocess.Popen(cmd, stdin=subprocess.DEVNULL, stdout=log, stderr=subprocess.STDOUT, env=variables,
                              close_fds=False, start_new_session=True) as process:
            try:
                result = process.wait()
            except KeyboardInterrupt:
                try:
                    os.killpg(process.pid, signal.SIGTERM)
                    process.wait(timeout=15)
                except ProcessLookupError:
                    pass
                except subprocess.TimeoutExpired:
                    os.killpg(process.pid, signal.SIGKILL)
                raise
        if result and mode in ("preflight", "preflight-install"):
            # Журнал может содержать значения среды. В терминал переходит только закрытый код.
            limit = 8192
            log.seek(max(0, os.fstat(log.fileno()).st_size - limit))
            prefix = PREFLIGHT_REJECTION + " "
            for line in reversed(log.read(limit).decode("ascii", errors="replace").splitlines()):
                if line.startswith(prefix):
                    code = line.removeprefix(prefix)
                    if code in DEPENDENCY_FAILURE_HELP:
                        raise Rejected(code)
                    break
        require(result == 0, mode.upper().replace("-", "_") + "_FAILED")
        log.seek(0)
        if mode in {"upgrade-readback", "queue-upgrade"}:
            last = b""
            for line in log:
                if line.strip():
                    last = line
            try:
                proof = json.loads(last, object_pairs_hook=unique_fields)
                require(isinstance(proof, dict) and proof.get("status") == "PARKED_QUEUE_VERIFIED"
                        and type(proof.get("parkedRoots")) is int and proof["parkedRoots"] >= 0,
                        "UPGRADE_READBACK_FAILED")
            except (ValueError, UnicodeError):
                raise Rejected("UPGRADE_READBACK_FAILED") from None
            return proof
        keywords = {"plan": "PLANNED", "preflight": "PREFLIGHT_PASSED",
                    "preflight-install": "PREFLIGHT_PASSED", "resume-plan": RESUME_READY,
                    "initial-resume-plan": INITIAL_RESUME_READY, "workload-resume-plan": WORKLOAD_RESUME_READY}
        if (keyword := keywords.get(mode)) is not None:
            entries = []
            for line in log:
                if line.startswith(b"{"):
                    body = json.loads(line, object_pairs_hook=unique_fields)
                    if body.get("status") == keyword:
                        entries.append(body)
            require(len(entries) == 1, "INSTALLER_RECEIPT_REJECTED")
            if mode not in {"resume-plan", "initial-resume-plan", "workload-resume-plan"}:
                require(entries[0]["renderSHA256"] == config["render_sha256"], "INSTALLER_RECEIPT_REJECTED")
            return entries[0]
    return None


def installer(config, mode, state, *, target=None, completion=None, workload=None, queue=None):
    if mode == "plan":
        return invoke_installer(config, mode, state, target=target)
    with sealed_connection(config, static=True) as (pinned, fingerprints):
        require(all(target[name] == value for name, value in fingerprints.items()), "CONNECTION_MATERIAL_CHANGED")
        options = {"workload": workload} if workload is not None else {}
        if queue is not None:
            options["queue"] = queue
        return invoke_installer(pinned, mode, state, target=target, completion=completion, **options)


def kubectl_bytes(config, *args):
    command = ["kubectl", "--kubeconfig", config["kubeconfig"]]
    if "context" in config:
        command.extend(("--context", config["context"]))
    command.extend(("--request-timeout=12s", *args))
    result = subprocess.run(command, stdin=subprocess.DEVNULL, capture_output=True, timeout=16, check=False,
                            env=connection_environment(config["kubeconfig"]))
    require(result.returncode == 0, "KUBECONFIG_VIEW_FAILED" if args[0] == "config" else "KUBERNETES_READ_FAILED")
    return result.stdout


def kubectl(config, *args):
    raw = kubectl_bytes(config, *args)
    return json.loads(raw) if raw.strip() else None


def require_static_connection(pinned):
    """Проверяем единственную пару кластер/пользователь до первого сетевого запроса."""
    try:
        name = pinned["context"]
        view = json.loads(read_file(path_of(pinned["kubeconfig"]), 8 << 20, private=True),
                          object_pairs_hook=unique_fields)
        entry, = view["contexts"]
        cluster, = view["clusters"]
        identity, = view["users"]
        remote, user = cluster["cluster"], identity["user"]
        allowed = {"token", "client-certificate-data", "client-key-data"}
        require(view["current-context"] == entry["name"] == name and cluster["name"] and identity["name"] and
                       entry["context"]["cluster"] == cluster["name"] and entry["context"]["user"] == identity["name"] and
                       "proxy-url" not in remote and "certificate-authority" not in remote and
                       user.keys() <= allowed and all(isinstance(v, str) and v for v in user.values()) and
                       ("token" in user or {"client-key-data", "client-certificate-data"} <= user.keys()), OPERATION_INPUT_CHANGED)
    except (AttributeError, KeyError, TypeError, ValueError):
        raise Rejected(OPERATION_INPUT_CHANGED) from None


def connection_environment(kubeconfig=None, connection_binding=None):
    """Формирует окружение исполнителя без внешних ключей и пользовательских настроек kubectl."""
    env = {key: os.environ[key] for key in ("HOME", "PATH", "LANG") if key in os.environ}
    env.update(KUBECTL_KUBERC="false", KUBERC="off", PYTHONDONTWRITEBYTECODE="1")
    if kubeconfig:
        env["KUBECONFIG"] = kubeconfig
    if connection_binding is not None:
        expected = connection_binding["resolvedKubeconfigSHA256"]
        require(kubeconfig and HEX.fullmatch(expected), OPERATION_INPUT_CHANGED)
        env["KODEX_PORTABLE_CONNECTION_SHA256"] = expected
    return env


@contextmanager
def sealed_connection(config, *, static=False):
    kube_digest = checksum(input_bytes(config, "kubeconfig", KUBECONFIG_SIZE_LIMIT, private=True))
    # kubectl переносит referenced CA/client TLS в приватный снимок. Его stdout не попадает в журнал.
    flattened = kubectl_bytes(config, "config", "view", "--minify", "--flatten", "--raw", "-o", "json")
    require(len(flattened) <= 8 * 1024 * 1024, "KUBECONFIG_SNAPSHOT_REJECTED")
    snapshot = json.loads(flattened)
    require(snapshot.get("current-context") == config["context"] and len(snapshot.get("contexts", [])) == 1 and
            snapshot["contexts"][0]["name"] == config["context"], "KUBECONFIG_CONTEXT_MISMATCH")
    clusters = snapshot.get("clusters", [])
    require(len(clusters) == 1, "KUBECONFIG_SNAPSHOT_REJECTED")
    cluster = clusters[0]["cluster"]
    server = urlsplit(cluster["server"])
    require(server.scheme == "https" and server.hostname and server.username is None and server.password is None and
            not cluster.get("insecure-skip-tls-verify"), "KUBERNETES_TLS_REQUIRED")
    require(checksum(input_bytes(config, "kubeconfig", KUBECONFIG_SIZE_LIMIT, private=True)) == kube_digest,
            "CONNECTION_MATERIAL_CHANGED")
    ca = input_bytes(config, "oidc_ca_file", OIDC_CA_SIZE_LIMIT) if "oidc_ca_file" in config else None
    with tempfile.TemporaryDirectory(prefix="kodex-connection-") as temporary:
        folder = Path(temporary)
        kube = folder / "kubeconfig.json"
        kube.touch(mode=0o600)
        kube.write_bytes(flattened)
        pinned = config | {"kubeconfig": str(kube)}
        if static:
            try:
                require_static_connection(pinned)
            except Rejected as error:
                raise Rejected(STATIC_KUBECONFIG_REQUIRED) from error
        if ca is not None:
            ca_file = folder / "oidc-ca.pem"
            ca_file.touch(mode=0o600)
            ca_file.write_bytes(ca)
            pinned["oidc_ca_file"] = str(ca_file)
        yield pinned, {"kubeconfigSHA256": kube_digest, "resolvedKubeconfigSHA256": checksum(flattened),
                       "oidcCASHA256": checksum(ca) if ca is not None else None}


def namespace_uid(config, name):
    data = kubectl(config, "get", "namespace", name, "--ignore-not-found", "-o", "json")
    if data is None and name == "kodex-system":
        return None
    uid = data["metadata"]["uid"]
    require(data["kind"] == "Namespace" and data["metadata"]["name"] == name and
            UID.fullmatch(uid), "CLUSTER_IDENTITY_REJECTED")
    return uid


def target_state(config):
    with sealed_connection(config, static=True) as (pinned, fingerprints):
        cluster = namespace_uid(pinned, "kube-system")
        namespace = namespace_uid(pinned, "kodex-system")
        existing = namespace is not None and any(
            kubectl(pinned, "-n", "kodex-system", "get", resource, "--ignore-not-found", "-o", "json") is not None
            for resource in ("deployment/control-plane", "configmap/kodex-installation-profile", "statefulset/kodex-postgresql"))
    return fingerprints | {"clusterUID": cluster, "namespaceUID": namespace, "hasInstallation": existing}


def plan(config, state):
    raw = verified_render(config)
    if "signed_tag" in config:
        # План локальный. Перед записью штатный установщик дополнительно сверит живой тег.
        from verified_installed_release import verified_render_installation, verify_package, verify_release_images
        evidence = {"tag": config["signed_tag"], "directory": config["signed_bundle"]}
        if "source_profile" in config:
            evidence["sourceProfile"] = config["source_profile"]
        try:
            resources = [resource for resource in safe_render_documents(raw) if resource is not None]
            declaration = verified_render_installation(resources)["data"]
            _, lock = verify_package(evidence, declaration, source_digest=config.get("source_profile_sha256"))
            verify_release_images(resources, lock, planned=True)
        except (ProfileRejected, yaml.YAMLError) as error:
            raise Rejected("SIGNED_RELEASE_REJECTED") from error
    result = installer(config, "plan", state)
    require(result["identityMode"] == config["identity"] and result["publicTLSMode"] == config["tls"],
            "SELECTED_PROFILE_DIFFERS_FROM_RENDER")
    return result


def portable_profile_for(config, candidate):
    return {
        "schema": PORTABLE_FORMAT,
        **release_selection(config),
        "identity": config["identity"],
        "tls": config["tls"],
        "render_sha256": candidate["renderSHA256"],
        "source_sha": candidate["sourceSHA"],
        "release_lock_sha256": candidate["releaseLockSHA256"],
        "options": {name: config.get(name, choices[0]) for name, choices in OPTIONS.items()},
    }


def verify_portable_plan(profile, config, candidate):
    require(portable_profile_for(config, candidate) == profile, "PORTABLE_PROFILE_PLAN_MISMATCH")


def export_profile(config, state):
    profile = portable_profile_for(config, plan(config, state))
    filename = state / "portable-profile.json"
    if filename.exists() or filename.is_symlink():
        require(read_portable_profile(filename) == profile, "PORTABLE_PROFILE_EXPORT_CONFLICT")
    else:
        write_json(filename, profile)
    return {"status": "PROFILE_EXPORTED", "path": str(filename)}


def restore_profile(profile, target, state):
    require(all(not (state / name).exists() and not (state / name).is_symlink()
                for name in ("installation.json", "preflight.json", "preimage")), "WORK_DIRECTORY_PROFILE_CHANGED")
    config = render_options(restored_configuration(profile, target))
    verify_portable_plan(profile, config, plan(config, state))
    filename = state / "installation.json"
    write_json(filename, config)
    return {"status": "PROFILE_RESTORED", "path": str(filename)}


@contextmanager
def storage_connection(config, target):
    """Сверяет отпечатки перед сетью и UID кластера до чтения классов или узлов."""
    with sealed_connection(config, static=True) as (pinned, fingerprints):
        require(all(target[key] == value for key, value in fingerprints.items()),
                "CONNECTION_MATERIAL_CHANGED")
        require(namespace_uid(pinned, "kube-system") == target["clusterUID"],
                "TARGET_CHANGED_DURING_PREFLIGHT")
        yield pinned


def check_storage(config, expected, target):
    if not expected["classes"] and not expected["usesDefaultClass"]:
        return {"storageClasses": [], "defaultStorageClass": None, "storageClassUIDs": {},
                "storageClassDetails": {}, "volumeProvisioning": "NOT_RUN"}
    with storage_connection(config, target) as pinned:
        return read_storage_classes(pinned, expected)


def read_storage_classes(pinned, expected):
    """Читает классы по снимку, уже сверённому с целью установки или пробы."""
    classes = expected["classes"]
    current = kubectl(pinned, "get", "storageclasses", "-o", "json")["items"]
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
    used = sorted(used)
    return {"storageClasses": classes, "defaultStorageClass": chosen,
            "storageClassUIDs": {name: by_name[name]["metadata"]["uid"] for name in used},
            "storageClassDetails": {
                name: {"bindingMode": by_name[name].get("volumeBindingMode", "Immediate"),
                       "provisioner": by_name[name].get("provisioner"),
                       "reclaimPolicy": by_name[name].get("reclaimPolicy", "Delete")}
                for name in used
            },
            "volumeProvisioning": "NOT_RUN"}


def check_node_storage(config, target):
    """Читает признаки нехватки диска с проверенной цели для справки в квитанции."""
    with storage_connection(config, target) as pinned:
        try:
            observation = kubectl(pinned, "get", "nodes", "-o", "json")
        except Rejected as error:
            if str(error) != "KUBERNETES_READ_FAILED":
                raise
            return None
        except (ValueError, subprocess.TimeoutExpired):
            return None
    if not isinstance(observation, dict) or observation.get("kind") not in ("List", "NodeList"):
        return None
    nodes = observation.get("items")
    if not isinstance(nodes, list):
        return None
    disk_pressure = 0
    unknown = 0
    for node in nodes:
        conditions = [entry.get("status") for entry in node.get("status", {}).get("conditions", [])
                      if entry.get("type") == "DiskPressure"]
        if conditions == ["True"]:
            disk_pressure += 1
        elif conditions != ["False"]:
            unknown += 1
    return {"nodes": len(nodes), "diskPressure": disk_pressure, "unknownDiskPressure": unknown}


def verify_storage_receipt(saved, current):
    """Сверяет свойства класса при наличии их в квитанции и всегда проверяет прежние UID."""
    comparable = current if "storageClassDetails" in saved else {
        key: value for key, value in current.items() if key != "storageClassDetails"
    }
    require(all(key in saved and saved[key] == value for key, value in comparable.items()),
            "PREFLIGHT_STORAGE_MISMATCH")


def preflight(config, state, *, portable_profile=None):
    candidate = plan(config, state)
    if portable_profile is not None:
        verify_portable_plan(portable_profile, config, candidate)
    target = target_state(config)
    fresh = not target["hasInstallation"]
    require(not (fresh and config["tls"] == "managed" and not (config.keys() & TLS_IPS.keys())),
            "MANAGED_TLS_PUBLIC_ADDRESSES_REQUIRED")
    result = installer(config, "preflight-install" if fresh else "preflight", state, target=target)
    result["installationDryRun"] = "PASS" if fresh else "EXISTING_INSTALLATION_READBACK_ONLY"
    result.update(check_storage(config, candidate["storage"], target))
    result["nodeStorageObservation"] = check_node_storage(config, target)
    require(target_state(config) == target, "TARGET_CHANGED_DURING_PREFLIGHT")
    return {"schema": PREFLIGHT_FORMAT, "configuration": config, "target": target, "plan": candidate,
            "preflight": result}


def load_preflight(config, state):
    filename = state / "preflight.json"
    require(filename.is_file(), "PREFLIGHT_RECEIPT_REQUIRED")
    receipt = read_json(filename)
    require(receipt["schema"] == PREFLIGHT_FORMAT and receipt["configuration"] == config,
            "PREFLIGHT_CONFIGURATION_MISMATCH")
    return receipt



def probe_image(config, candidate):
    raw = verified_render(config)
    require(candidate["renderSHA256"] == config["render_sha256"], "PREFLIGHT_PLAN_MISMATCH")
    images = [container["image"] for resource in safe_render_documents(raw) if resource is not None and
              resource["kind"] == "StatefulSet" and resource["metadata"].get("namespace") == "kodex-system" and
              resource["metadata"]["name"] == "kodex-postgresql"
              for container in resource["spec"]["template"]["spec"]["containers"] if container["name"] == "postgresql"]
    require(len(images) == 1 and images[0] in candidate["images"] and storage_probe.IMAGE.fullmatch(images[0]),
            "STORAGE_PROBE_IMAGE_UNAVAILABLE")
    return images[0]


def probe_storage(config, state, selected=None):
    receipt = load_preflight(config, state)
    journal = state / storage_probe.ACTIVE
    recovering = journal.exists() or journal.is_symlink()
    with sealed_connection(config, static=True) as (pinned, fingerprints):
        require(all(receipt["target"][key] == value for key, value in fingerprints.items()),
                "STORAGE_PROBE_TARGET_CHANGED")
        cluster_uid = namespace_uid(pinned, "kube-system")
        require(cluster_uid == receipt["target"]["clusterUID"], "STORAGE_PROBE_TARGET_CHANGED")
        connection = fingerprints | {"clusterUID": cluster_uid}
        kube = storage_probe.Kubernetes(pinned, environment=connection_environment(pinned["kubeconfig"]))
        if recovering:
            data = read_json(journal)
            require(data["connection"] == connection and (selected is None or selected == data["storageClass"]),
                    "STORAGE_PROBE_RECOVERY_MISMATCH")
        else:
            candidate = receipt["plan"]
            image = probe_image(config, candidate)
            require(candidate["storage"]["classes"] or candidate["storage"]["usesDefaultClass"],
                    "STORAGE_PROBE_CLASS_SELECTION_REQUIRED")
            storage = read_storage_classes(pinned, candidate["storage"])
            verify_storage_receipt(receipt["preflight"], storage)
            classes = storage["storageClassUIDs"]
            if selected is None and len(classes) == 1:
                selected, = classes
            require(selected in classes, "STORAGE_PROBE_CLASS_SELECTION_REQUIRED")
            resource = kube.get("StorageClass", selected)
            require(resource is not None, "STORAGE_PROBE_CLASS_CHANGED")
            settings = storage_probe.source_settings(resource, selected, classes[selected],
                                                     storage["storageClassDetails"][selected])
            data = storage_probe.new_attempt(connection, selected, classes[selected], settings)
            write_json(journal, data)
        probe = storage_probe.Probe(kube, journal, data, lambda path, value: write_json(path, value, replace=True))
        if not recovering:
            try:
                probe.measure(settings, image)
            except storage_probe.ProbeError as error:
                probe.fail(str(error))
            except KeyboardInterrupt:
                probe.fail("STORAGE_PROBE_INTERRUPTED")
                raise
        result = probe.finish(recovered=recovering)
        archived = state / f"storage-probe-{data['attempt']}.json"
        require(not archived.exists() and not archived.is_symlink(), "RECEIPT_ALREADY_EXISTS")
        os.rename(journal, archived)
        sync_directory(state)
        return result | {"receipt": str(archived)}


def interactive_storage_probe(config, state, receipt):
    if (state / storage_probe.ACTIVE).exists():
        print("Будет проверена и очищена предыдущая проба. Новая проба не начнётся.")
        selected = None
    else:
        details = receipt["preflight"].get("storageClassDetails", {})
        choices = {name: name for name, row in sorted(details.items()) if row["reclaimPolicy"] == "Delete" and
                   row["provisioner"] not in (None, "", "kubernetes.io/no-provisioner")}
        if not choices:
            print("В плане нет подходящего динамического класса с политикой удаления Delete.")
            return
        selected = next(iter(choices)) if len(choices) == 1 else choose("Класс хранения", choices)
        print(f"Мастер создаст в контексте {config['context']} временный том 64 МиБ для класса {selected}. "
              "После записи и чтения пробные ресурсы будут удалены.")
    if ask("Enter — продолжить, любой текст — вернуться"):
        return
    print("Проверка хранилища выполняется. Это может занять несколько минут.", flush=True)
    try:
        result = probe_storage(config, state, selected)
    except (Rejected, storage_probe.ProbeError) as error:
        print(f"Проба остановлена ({error}).")
        if (state / storage_probe.ACTIVE).exists():
            print(f"Квитанция для повторной сверки — {state / storage_probe.ACTIVE}")
        return
    summary = {"STORAGE_PROBE_PASSED": "Маркер записан и прочитан. Пробные ресурсы удалены.",
               "STORAGE_PROBE_FAILED": "Пробные ресурсы удалены. Запись и чтение не подтверждены.",
               "STORAGE_PROBE_CLEANED_UP": "Сверка и очистка предыдущей пробы завершены."}
    print(summary[result["status"]])
    if result["failure"]:
        failure = result["failure"]
        print(f"Этап {failure['stage']} ({failure['code']}).")
    print(f"Квитанция — {result['receipt']}")


def workload_started(state):
    attempt = state / WORKLOAD_ATTEMPT
    return attempt.exists() or attempt.is_symlink()


def confirmed_result(state, candidate, target, status):
    """Фиксирует только проверенные поля после штатной сверки. Команды не читают сводку как допуск."""
    result = {key: candidate[key] for key in ("sourceSHA", "schemaHeads", "renderSHA256", "releaseLockSHA256")}
    result.update(status=status, imageCount=len(candidate["images"]))
    receipt = result | {"schema": "kodex.portable-wizard-readback/v1", "clusterUID": target["clusterUID"],
                        "verifiedAt": datetime.now(timezone.utc).isoformat(), "images": candidate["images"]}
    try:
        write_json(state / READBACK_FILENAME, receipt, replace=True)
    except (OSError, Rejected):
        raise Rejected("READBACK_SUMMARY_WRITE_FAILED") from None
    return result | {"receipt": READBACK_FILENAME}


def reconcile(config, state):
    if workload_started(state):
        return check_installed(config, state)
    receipt = load_preflight(config, state)
    preimage = state / "preimage"
    if preimage.exists() or preimage.is_symlink():
        private_directory(preimage)
        marker = preimage / "apply-started.sha256"
        if marker.exists() or marker.is_symlink():
            require(read_file(marker, 128, private=True).decode().strip() == config["render_sha256"], "APPLY_INTENT_MISMATCH")
            return check_installed(config, state)
    target = target_state(config)
    require(receipt["target"] == target, "PREFLIGHT_TARGET_MISMATCH")
    require(not target["hasInstallation"] and receipt["preflight"]["installationDryRun"] == "PASS",
            "EXISTING_INSTALLATION_REQUIRES_READBACK_OR_UPGRADE")
    candidate = plan(config, state)
    require(candidate == receipt["plan"], "PREFLIGHT_PLAN_MISMATCH")
    current_storage = check_storage(config, candidate["storage"], target)
    verify_storage_receipt(receipt["preflight"], current_storage)
    if preimage.exists():
        # Заменять можно только попытку, завершившуюся до durable intent записи.
        archived = Path(tempfile.mkdtemp(prefix="pre-apply-", dir=state))
        preimage.rename(archived / "preimage")
    installer(config, "apply", state, target=target)
    return confirmed_result(state, candidate, target, "APPLIED_AND_READ_BACK")


def check_installed(config, state):
    if workload_started(state):
        return resume_workloads(config, state)
    candidate = plan(config, state)
    target = target_state(config)
    if (state / "preflight.json").exists():
        saved_target = load_preflight(config, state)["target"]
        require(target["clusterUID"] == saved_target["clusterUID"] and
                saved_target["namespaceUID"] in (None, target["namespaceUID"]),
                "READBACK_TARGET_MISMATCH")
    require(target["namespaceUID"] is not None, "READBACK_NAMESPACE_MISSING")
    installer(config, "readback", state, target=target)
    return confirmed_result(state, candidate, target, "READ_BACK")


def initial_completion(config, state):
    """Читает квитанцию начальной попытки и закрепляет те же байты для native проверки."""
    preimage = state / "preimage"
    marker = preimage / "apply-started.sha256"
    require(marker.exists() or marker.is_symlink(), "RESUME_APPLY_INTENT_REQUIRED")
    private_directory(preimage)
    require(read_file(marker, 128, private=True).decode().strip() == config["render_sha256"], "APPLY_INTENT_MISMATCH")
    path = preimage / "bootstrap-completion.json"
    try:
        digest = checksum(bootstrap_completion.private_bytes(path, 65536))
        receipt = bootstrap_completion.load(path, digest)
    except FileNotFoundError:
        raise Rejected("RESUME_COMPLETION_RECEIPT_REQUIRED") from None
    except (OSError, bootstrap_completion.Rejected, KeyError, TypeError, ValueError):
        raise Rejected("RESUME_COMPLETION_RECEIPT_REJECTED") from None
    return (path, digest), receipt


def resume_context(config, state):
    """Сверяет исходный план, подключение и идентичность цели по завершённым начальным задачам."""
    preflight_receipt = load_preflight(config, state)
    saved_target = preflight_receipt["target"]
    require(not saved_target["hasInstallation"] and preflight_receipt["preflight"]["installationDryRun"] == "PASS",
            "RESUME_FRESH_PREFLIGHT_REQUIRED")
    completion, receipt = initial_completion(config, state)
    candidate = plan(config, state)
    require(candidate == preflight_receipt["plan"], "RESUME_PLAN_MISMATCH")
    target = target_state(config)
    require(all(target[key] == saved_target[key] for key in
                ("clusterUID", "kubeconfigSHA256", "resolvedKubeconfigSHA256", "oidcCASHA256"))
            and target["clusterUID"] == receipt["cluster_uid"]
            and target["namespaceUID"] == receipt["namespace_uid"]
            and saved_target["namespaceUID"] in (None, target["namespaceUID"]),
            "RESUME_TARGET_MISMATCH")
    return preflight_receipt, candidate, {"target": target, "completion": completion}


def resume_installation(config, state, *, check_only=False, initial=False):
    """Перед продолжением проверяет исходный план и пытается прочитать конечное состояние."""
    require(not workload_started(state), "WORKLOAD_READBACK_REQUIRED")
    preflight_receipt, candidate, options = resume_context(config, state)
    result = {"sourceSHA": candidate["sourceSHA"], "schemaHeads": candidate["schemaHeads"]}
    try:
        installer(config, "readback", state, **options)
    except Rejected as error:
        if str(error) != "READBACK_FAILED":
            raise
    else:
        return confirmed_result(state, candidate, options["target"], "READ_BACK")
    storage = check_storage(config, candidate["storage"], options["target"])
    verify_storage_receipt(preflight_receipt["preflight"], storage)
    mode = "initial-resume" if initial else "resume"
    if check_only:
        proof = installer(config, mode + "-plan", state, **options)
        return result | proof
    attempt = Path(tempfile.mkdtemp(prefix="resume-", dir=state))
    installer(config, mode, attempt, **options)
    # Штатный resume включает конечный readback с теми же render и completion pins.
    return confirmed_result(state, candidate, options["target"], "RESUMED_AND_READ_BACK") | {"attempt": attempt.name}


def workload_render(stage, raw):
    """Применяет только один штатный профиль к защищённому снимку первой установки."""
    transform, _ = WORKLOAD_PROFILES[stage]
    if transform is None:
        return raw
    try:
        resources = [row for row in safe_render_documents(raw) if row is not None]
        require(len(resources) <= 10000, "WORKLOAD_PROFILE_REQUIRED")
        desired = transform(resources)
        require(desired != resources, "WORKLOAD_PROFILE_UNCHANGED")
        return yaml.safe_dump_all(desired, sort_keys=False).encode()
    except (yaml.YAMLError, ProfileRejected, ValueError, TypeError, KeyError, IndexError):
        raise Rejected("WORKLOAD_PROFILE_REQUIRED") from None


def resume_workloads(config, state, stage=None, *, approval=None, profile=None):
    """Проверка, одна подтверждённая попытка либо сверка её результата под блокировкой каталога."""
    from portable_workload_profile import Profile, STAGE
    attempt = state / WORKLOAD_ATTEMPT
    started = workload_started(state)
    if started:
        private_directory(attempt)
        require((attempt / "intent.json").is_file(), "WORKLOAD_READBACK_REQUIRED")
        intent = read_json(attempt / "intent.json")
        require(isinstance(intent, dict) and isinstance(intent.get("stage"), str)
                and isinstance(intent.get("inventorySHA256"), str) and HEX.fullmatch(intent["inventorySHA256"])
                and (stage is None or stage == intent["stage"]), "WORKLOAD_READBACK_REQUIRED")
        stage = intent["stage"]
        if stage == STAGE:
            require(profile is None or profile.pins() == intent["profile"], "WORKLOAD_READBACK_REQUIRED")
            profile = Profile(**intent["profile"])
    require((stage in WORKLOAD_PROFILES and profile is None) or
            (stage == STAGE and type(profile) is Profile), "WORKLOAD_PROFILE_REQUIRED")
    receipt, candidate, options = resume_context(config, state)
    target = options["target"]
    require(target["hasInstallation"], "RESUME_TARGET_MISMATCH")
    previous = state / "preimage" / "candidate-render.yaml"
    try:
        raw = read_file(previous, 16 << 20, private=True)
    except OSError:
        raise Rejected("WORKLOAD_PREDECESSOR_MISMATCH") from None
    require(checksum(raw) == config["render_sha256"], "WORKLOAD_PREDECESSOR_MISMATCH")
    desired = profile.render(raw) if profile else workload_render(stage, raw)
    pins = {"schema": "kodex.workload-resume/v1", "stage": stage, "sourceSHA": candidate["sourceSHA"],
            "previousSHA256": config["render_sha256"], "renderSHA256": checksum(desired),
            "preflightSHA256": checksum(read_file(state / "preflight.json", 256 * 1024, private=True)),
            "clusterUID": target["clusterUID"], "namespaceUID": target["namespaceUID"],
            "completionSHA256": options["completion"][1]}
    if profile:
        pins["profile"] = profile.pins()
    if started:
        require(all(intent.get(key) == value for key, value in pins.items()), "WORKLOAD_READBACK_REQUIRED")
    with tempfile.NamedTemporaryFile(dir=state, suffix=".yaml") as snapshot:
        snapshot.write(desired)
        snapshot.flush()
        selected = config | {"render": snapshot.name, "render_sha256": pins["renderSHA256"]}
        if profile:
            selected.update(profile.options())
            current = plan(selected, state)
            # Штатная проверка ниже сверяет полный набор преобразований. Источник, схема и вход сохраняются.
            require(current == candidate | {"renderSHA256": pins["renderSHA256"],
                                             "images": current["images"], "storage": current["storage"]},
                    "RESUME_PLAN_MISMATCH")
            if not started and current["storage"] != candidate["storage"]:
                check_storage(selected, current["storage"], target)
        elif desired != raw:
            require(plan(selected, state) == candidate | {"renderSHA256": pins["renderSHA256"]}, "RESUME_PLAN_MISMATCH")
        selected_plan = current if profile else candidate | {"renderSHA256": pins["renderSHA256"]}
        # Успешная установка не подлежит первичному ремонту. После записи намерения
        # сверяем строго выбранный результат, даже если исходный план был другим.
        for check in ([config, selected] if not started and desired != raw else [selected]):
            try:
                installer(check, "readback", state, **options)
            except Rejected as error:
                if str(error) != "READBACK_FAILED":
                    raise
            else:
                if check is config:
                    return confirmed_result(state, candidate, target, "ORIGINAL_READ_BACK")
                return confirmed_result(state, selected_plan, target, "READ_BACK")
        require(not started, "WORKLOAD_OUTCOME_UNKNOWN")
        storage = check_storage(config, candidate["storage"], target)
        verify_storage_receipt(receipt["preflight"], storage)
        source = WorkloadInputs(stage, previous, pins["previousSHA256"], profile=profile)
        proof = installer(selected, "workload-resume-plan", state, workload=source, **options)
        require(isinstance(proof, dict) and proof.get("status") == WORKLOAD_RESUME_READY
                and type(proof.get("deployments")) is int and proof["deployments"] > 0
                and proof.get("migrations") == "VERIFIED_NOT_REPEATED"
                and proof.get("authorityHistory") == "PRESERVED_NOT_REPLAYED"
                and isinstance(proof.get("inventorySHA256"), str)
                and HEX.fullmatch(proof["inventorySHA256"]), "INSTALLER_RECEIPT_REJECTED")
        review = pins | {"status": WORKLOAD_RESUME_READY, "deployments": proof["deployments"],
                         "inventorySHA256": proof["inventorySHA256"]}
        if approval is None:
            return review
        require(approval == review, "WORKLOAD_REVIEW_REQUIRED")
        attempt.mkdir(mode=0o700)
        sync_directory(state)
        write_json(attempt / "intent.json", pins | {"inventorySHA256": review["inventorySHA256"]})
        installer(selected, "workload-resume", attempt,
                  workload=replace(source, inventory_sha256=review["inventorySHA256"]), **options)
        return confirmed_result(state, selected_plan, target, "RESUMED_AND_READ_BACK") | {"attempt": attempt.name}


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


def collect_render(expected_digest=None):
    while True:
        render = ask("Абсолютный путь к render.yaml")
        try:
            actual_digest = checksum(input_bytes({"render": render}, "render", RENDER_SIZE_LIMIT))
        except Rejected:
            print("Файл render.yaml недоступен. Проверьте путь и права чтения.")
            continue
        if expected_digest is not None:
            if expected_digest == actual_digest:
                return render, expected_digest
            print("SHA-256 файла отличается от сохранённой в профиле. Укажите render того же выпуска.")
            continue

        while entered_digest := ask("SHA-256 render (Enter — другой файл)"):
            if not HEX.fullmatch(entered_digest):
                print("Введите 64 строчных шестнадцатеричных символа из ведомости поставки.")
            elif entered_digest != actual_digest:
                print("Введённый SHA-256 отличается от суммы файла. Сверьте значение с ведомостью поставки.")
            else:
                return render, entered_digest


def collect_connection_file(name, label, limit, *, private=False):
    while True:
        value = ask(label)
        try:
            input_bytes({name: value}, name, limit, private=private)
        except Rejected as error:
            print(CONNECTION_FILE_HELP[str(error)])
        else:
            return value


def kubeconfig_contexts(kubeconfig):
    raw = input_bytes({"kubeconfig": kubeconfig}, "kubeconfig", KUBECONFIG_SIZE_LIMIT, private=True)
    with tempfile.NamedTemporaryFile(prefix="kodex-contexts-") as snapshot:
        snapshot.write(raw)
        snapshot.flush()
        metadata = kubectl({"kubeconfig": snapshot.name}, "config", "view", "-o", "json")
    names = sorted({entry["name"] for entry in metadata["contexts"] or [] if CONTEXT_NAME.fullmatch(entry["name"])})
    current = metadata.get("current-context")
    return names, current if current in names else ""


def collect_kubernetes_target():
    while True:
        kubeconfig = collect_connection_file(
            "kubeconfig", "Абсолютный путь к kubeconfig", KUBECONFIG_SIZE_LIMIT, private=True,
        )
        try:
            names, current = kubeconfig_contexts(kubeconfig)
        except (Rejected, KeyError, TypeError, ValueError, subprocess.SubprocessError):
            print("Не удалось прочитать список контекстов. Проверьте содержимое kubeconfig и укажите файл ещё раз.")
            continue
        if not names:
            print("В kubeconfig нет контекстов с поддерживаемыми именами. Укажите другой файл.")
            continue
        break

    print("Контексты выбранного kubeconfig")
    for name in names:
        print(f"  {name}")
    label = "Имя контекста Kubernetes"
    if current:
        label += f" (Enter — {current})"
    while True:
        context = ask(label) or current
        if context in names:
            return {"kubeconfig": kubeconfig, "context": context}
        print("Контекст с таким именем отсутствует в выбранном kubeconfig.")


def collect(portable_profile=None):
    print("\n1/3  Профиль и целевой кластер")
    if portable_profile is None:
        identity = choose("Вход в платформу", IDENTITY)
        tls = choose("Публичный HTTPS", TLS)
        print("Укажите заранее подготовленный render и SHA-256 из ведомости поставки.")
    else:
        identity = portable_profile["identity"]
        tls = portable_profile["tls"]
        print(f"  {IDENTITY[identity]} · {TLS[tls]}")
        print(f"  SHA-256 render из профиля {portable_profile['render_sha256']}")
    render, render_sha256 = collect_render(
        portable_profile["render_sha256"] if portable_profile is not None else None
    )
    target = {"render": render, **collect_kubernetes_target()}
    if identity == "external":
        target["oidc_ca_file"] = collect_connection_file(
            "oidc_ca_file", "Абсолютный путь к CA внешнего OIDC", OIDC_CA_SIZE_LIMIT,
        )
    if tls == "external":
        target.update(zip(INGRESS, [ask("Namespace выделенного ingress"), ask("Имя ingress-контроллера"),
                                    ask("Имя ingress Service")], strict=True))
    else:
        print("Для новой установки перечислите допустимые публичные адреса входа через запятую.")
        for field, (version, _) in TLS_IPS.items():
            if addresses := ask(f"Публичные IPv{version} (Enter — пропустить)"):
                target[field] = addresses
    if portable_profile is not None:
        if "signed_tag" in portable_profile:
            target["signed_bundle"] = ask("Каталог подписанного выпуска на этой машине")
        if "issuer_sha256" in portable_profile:
            target["source_profile"] = ask("Файл доверенного источника на этой машине")
        return restored_configuration(portable_profile, target)
    return validate({"schema": FORMAT, "identity": identity, "tls": tls, "render_sha256": render_sha256, **target})


def show_receipt(receipt):
    candidate = receipt["plan"]
    config = receipt["configuration"]
    target = receipt["target"]
    print(f"  {IDENTITY[config['identity']]} · {TLS[config['tls']]}")
    if "signed_tag" in config:
        print(f"  Подписанный выпуск {config['signed_tag']}")
        if "source_profile_sha256" in config:
            print(f"  SHA-256 профиля источника {config['source_profile_sha256']}")
    print(f"  Контекст {config['context']} · кластер {target['clusterUID']}")
    print(f"  Ревизия {candidate['sourceSHA']}")
    print(f"  SHA-256 render\n    {candidate['renderSHA256']}")
    print(f"  SHA-256 ведомости поставки\n    {candidate['releaseLockSHA256']}")
    print(f"  Образы в плане — {len(candidate['images'])}.")
    print("  Миграции " + ", ".join(f"{name}={version}" for name, version in sorted(candidate["schemaHeads"].items())))
    storage = receipt["preflight"]
    if storage["storageClasses"]:
        print("  Классы хранения из плана — " + ", ".join(storage["storageClasses"]))
    if candidate["storage"]["usesDefaultClass"]:
        if default_class := storage["defaultStorageClass"]:
            print(f"  Класс хранения по умолчанию — {default_class}")
        else:
            print("  Класс хранения по умолчанию отсутствует. Проверьте статические тома для PVC без класса.")
    if candidate["storage"]["usesStaticVolumes"]:
        print("  Требуются статические тома. Сверьте подготовленные PV.")
    for name, details in storage.get("storageClassDetails", {}).items():
        binding = {
            "Immediate": "привязка при создании PVC",
            "WaitForFirstConsumer": "привязка после назначения Pod на узел",
        }.get(details["bindingMode"], "режим привязки неизвестен")
        if details["provisioner"] == "kubernetes.io/no-provisioner":
            provisioning = "Требуется подготовленный PV"
        elif not details["provisioner"]:
            provisioning = "Способ выдачи томов неизвестен"
        else:
            provisioning = {
                "Delete": "Динамический том удаляется после удаления PVC",
                "Retain": "Динамический том сохраняется после удаления PVC",
            }.get(details["reclaimPolicy"], "Политика удаления тома неизвестна")
        print(f"    {name} — {binding}. {provisioning}.")
    observation = storage.get("nodeStorageObservation")
    if observation is not None:
        print(f"  Состояние дисков на момент проверки. Узлов {observation['nodes']}, "
              f"с DiskPressure {observation['diskPressure']}, без сведений {observation['unknownDiskPressure']}.")
        if observation["diskPressure"]:
            print("  Перед применением проверьте свободное место и inode на узлах с DiskPressure.")
    elif "nodeStorageObservation" in storage:
        print("  Состояние дисков узлов недоступно. Для проверки нужен доступ к списку узлов Kubernetes.")
    if storage["volumeProvisioning"] == "NOT_RUN":
        print("  Выдача томов и доступная ёмкость требуют проверки в целевом кластере.")
    print("  Проверьте вход и доступность внешних систем из Pod после установки.")


def installation_action(config, state, receipt, *, options=None):
    if options is None:
        label = "Имя контекста"
        choices = (config["context"],)
        invalid = "Имя не совпало. Повторите ввод или нажмите Enter."
    else:
        label = "Действие"
        choices = options
        invalid = "Введите номер из списка или нажмите Enter."
    if receipt is not None:
        print("+ — сохранить переносимый профиль. ! — проверить выдачу временного тома.")
    while True:
        action = ask(label)
        if not action or action in choices:
            return action
        if receipt is None or action not in ("!", "+"):
            print(invalid)
            continue
        if action == "!":
            interactive_storage_probe(config, state, receipt)
            continue
        try:
            exported = export_profile(config, state)
        except Rejected as error:
            if str(error) != "PORTABLE_PROFILE_EXPORT_CONFLICT":
                raise
            print("Другой профиль уже сохранён. Для нового экспорта используйте отдельный рабочий каталог.")
        else:
            print(f"Переносимый профиль сохранён в {exported['path']}.")


def interactive(config, state, *, portable_profile=None):
    saved = state / "installation.json"
    if config is None:
        config = validate(read_json(saved)) if saved.exists() else collect(portable_profile)
    config = render_options(config)
    if saved.exists():
        require(read_json(saved) == config, "WORK_DIRECTORY_PROFILE_CHANGED")
    print("\n2/3  План и проверки без записи в кластер", flush=True)
    if (state / "preflight.json").exists():
        receipt = load_preflight(config, state)
        if portable_profile is not None:
            verify_portable_plan(portable_profile, config, receipt["plan"])
    else:
        receipt = preflight(config, state, portable_profile=portable_profile)
        write_json(state / "preflight.json", receipt)
    if not saved.exists():
        write_json(saved, config)
    show_receipt(receipt)
    print(f"  Квитанция проверки со списком образов — {state / 'preflight.json'}")
    marker = state / "preimage" / "apply-started.sha256"
    if marker.exists() or marker.is_symlink():
        print("\n3/3  Результат предыдущей попытки")
        print("1 — сверить установку. 2 — проверить возможность продолжения. Enter — завершить.")
        action = installation_action(config, state, receipt, options=("1", "2"))
        if action == "1":
            return check_installed(config, state)
        if action != "2":
            return {"status": "PLANNED"}
        proof = resume_installation(config, state, check_only=True)
        if proof["status"] != RESUME_READY:
            return proof
        print("Начальные задачи выполнены. Подтверждена готовность к запуску рабочих компонентов.")
        print("Перед продолжением сохраните отдельную резервную копию данных.")
        print(f"Для продолжения введите имя контекста {config['context']}. Enter — завершить.")
        if installation_action(config, state, None) != config["context"]:
            return proof
        return resume_installation(config, state)
    if target_state(config)["hasInstallation"]:
        print("\n3/3  Проверка действующей установки")
        print("Для изменения установленной версии используйте её инструкцию обновления.")
        print("1 — сверить фактическую установку. Enter — завершить.")
        if installation_action(config, state, receipt, options=("1",)) == "1":
            return check_installed(config, state)
        return {"status": "PLANNED"}
    print("\n3/3  Применение")
    print(f"План сохранён в {saved}. Enter завершает мастер без изменений в кластере.")
    print(f"Для применения введите имя контекста {config['context']}.")
    if installation_action(config, state, receipt) != config["context"]:
        return {"status": "PLANNED"}
    return reconcile(config, state)


def run(args, state):
    require(args.storage_class is None or args.phase == "probe-storage", "STORAGE_PROBE_ARGUMENTS_REJECTED")
    require(args.portable_profile is None or (args.config is None and args.phase in (None, "restore-profile")),
            "PORTABLE_PROFILE_ARGUMENTS_REJECTED")
    require((args.phase == "restore-profile") == (args.target_inputs is not None) and
            (args.phase != "restore-profile" or args.portable_profile is not None), "PORTABLE_PROFILE_ARGUMENTS_REJECTED")
    profile = read_portable_profile(path_of(args.portable_profile)) if args.portable_profile is not None else None
    signed = {key: value for key, value in vars(args).items() if key in SIGNED and value is not None}
    require(not signed or profile is None, "PORTABLE_PROFILE_ARGUMENTS_REJECTED")
    config = None
    if args.config is not None:
        local = read_json(path_of(args.config))
        require(type(local) is dict and not (signed and SIGNED & local.keys()), "CONFIGURATION_SCHEMA_REJECTED")
        config = validate(local | signed)
    if args.phase == "restore-profile":
        return restore_profile(profile, read_json(path_of(args.target_inputs)), state)
    if args.phase is None:
        require(sys.stdin.isatty() and sys.stdout.isatty(), "TERMINAL_OR_EXPLICIT_PHASE_REQUIRED")
        import readline  # Позволяет исправить уже введённый путь в терминале.

        readline.set_auto_history(False)
        if signed and config is None:
            saved = state / "installation.json"
            if saved.exists():
                config = validate(read_json(saved))
                require(all(config.get(key) == value for key, value in signed.items()), "WORK_DIRECTORY_PROFILE_CHANGED")
            else:
                config = validate(collect() | signed)
        result = interactive(config, state, portable_profile=profile)
        verified = {
            "APPLIED_AND_READ_BACK": "Платформа установлена. Штатная сверка завершена.",
            "RESUMED_AND_READ_BACK": "Установка продолжена. Штатная сверка завершена.",
            "READ_BACK": "Штатная сверка подтвердила состояние установки.",
        }.get(result["status"])
        if verified:
            print(f"\n{verified}\n  Ревизия {result['sourceSHA']}")
            print("  Миграции " + ", ".join(f"{name}={version}" for name, version in sorted(result["schemaHeads"].items())))
            print(f"  Подтверждено образов — {result['imageCount']}. Сводка — {state / READBACK_FILENAME}")
            print(f"  SHA-256 ведомости поставки — {result['releaseLockSHA256']}")
        return result
    require(config is not None, "CONFIGURATION_REQUIRED")
    config = render_options(config)
    if args.phase == "preflight":
        require(not (state / "preflight.json").exists(), "PREFLIGHT_RECEIPT_ALREADY_EXISTS")
        result = preflight(config, state)
        write_json(state / "preflight.json", result)
        return result["preflight"]
    if args.phase == "probe-storage":
        return probe_storage(config, state, args.storage_class)
    if args.phase in RESUME_MODES:
        return resume_installation(config, state, check_only=args.phase == "resume-plan")
    actions = {"plan": plan, "apply": reconcile, "readback": check_installed, "export-profile": export_profile}
    return actions[args.phase](config, state)


def failure_help(code):
    if code in ("SIGNED_RELEASE_REQUIRED", "SIGNED_RELEASE_REJECTED", "SOURCE_PROFILE_FILE_UNAVAILABLE"):
        return "Сверьте тег и подписанный комплект. Для выпуска организации укажите отдельный доверенный профиль."
    if code == "RELEASE_SOURCE_CHANGED":
        return "Источник изменился. Повторите проверку выпуска и составьте новый план в отдельном каталоге."
    if code == "READBACK_SUMMARY_WRITE_FAILED":
        return "Не удалось записать сводку. Проверьте права на рабочий каталог и повторите только сверку состояния."
    if code == "WORK_DIRECTORY_IN_USE":
        return ("В этом рабочем каталоге уже выполняется операция. "
                "Дождитесь её завершения и сверьте результат перед повтором.")
    return DEPENDENCY_FAILURE_HELP.get(code) or CONNECTION_FILE_HELP.get(code) or {
        "RENDER_FILE_UNAVAILABLE": "Проверьте путь к render.yaml и права чтения файла.",
        "RENDER_DIGEST_MISMATCH": "Сверьте SHA-256 с ведомостью поставки используемого render.",
        "PORTABLE_PROFILE_EXPORT_CONFLICT": "Для другого переносимого профиля используйте новый рабочий каталог.",
        "KUBECONFIG_CONTEXT_MISMATCH": "Укажите активный контекст выбранного kubeconfig.",
        "KUBECONFIG_VIEW_FAILED": "Проверьте контекст и пути к CA и клиентским сертификатам в kubeconfig.",
        "KUBERNETES_TLS_REQUIRED": "Используйте HTTPS для API Kubernetes с проверкой его сертификата.",
        "MANAGED_TLS_PUBLIC_ADDRESSES_REQUIRED": "Укажите IPv4 или IPv6, на которые указывает публичный DNS.",
        "PREFLIGHT_INSTALL_FAILED": "Откройте показанный журнал проверки. После исправления повторите preflight.",
        "PREFLIGHT_RECEIPT_REQUIRED": "Перед применением выполните preflight в этом же каталоге.",
        "PREFLIGHT_TARGET_MISMATCH": "Сверьте целевой кластер. Для изменившейся цели создайте новый план.",
        "PREFLIGHT_PLAN_MISMATCH": "План изменился. Повторите предварительную проверку в новом приватном каталоге.",
        "STORAGE_PROBE_ARGUMENTS_REJECTED": "Параметр --storage-class используется только с --phase probe-storage.",
        "STORAGE_PROBE_CLASS_SELECTION_REQUIRED": "Укажите --storage-class из списка в квитанции preflight.json.",
        "STORAGE_PROBE_CLASS_UNSUPPORTED": "Для пробы нужен динамический класс с политикой удаления Delete.",
        "STORAGE_PROBE_TARGET_CHANGED": "Сверьте контекст, UID кластера и TLS-снимок с preflight.json.",
        "STORAGE_PROBE_RECOVERY_MISMATCH": "Для очистки используйте исходный кластер и класс из активной квитанции.",
        "STORAGE_PROBE_IMAGE_UNAVAILABLE": "Используйте точный штатный render с закреплённым образом PostgreSQL.",
        "STORAGE_PROBE_CREATE_UNCONFIRMED": "Результат создания неопределён. Повторите пробу с тем же каталогом для контрольного чтения.",
        "STORAGE_CLASS_MISSING": "Сверьте классы хранения в журнале плана с классами в целевом кластере.",
        "PREFLIGHT_STORAGE_MISMATCH": "Классы хранения изменились. Сверьте их и повторите предварительную проверку.",
        "READBACK_TARGET_MISMATCH": "Сверьте UID кластера и пространства имён с квитанцией предварительной проверки.",
        "READBACK_NAMESPACE_MISSING": "Проверьте наличие пространства имён kodex-system в выбранном контексте.",
        "RESUME_APPLY_INTENT_REQUIRED": "Откройте каталог той попытки, которая начала установку.",
        "RESUME_COMPLETION_RECEIPT_REQUIRED": "Нужна квитанция bootstrap-completion.json из исходной попытки. Сверьте этап восстановления в инструкции установки.",
        "RESUME_COMPLETION_RECEIPT_REJECTED": "Проверьте исходную квитанцию начальных задач и её права доступа.",
        "RESUME_TARGET_MISMATCH": "Сверьте UID кластера, UID namespace, kubeconfig и CA с исходной попыткой.",
        "WORKLOAD_PROFILE_REQUIRED": "Проверьте исходный манифест и соответствие выбранному исправлению.",
        "WORKLOAD_PROFILE_UNCHANGED": "Исправление уже есть в плане. Выберите запуск служб без изменений.",
        "WORKLOAD_PREDECESSOR_MISMATCH": "Сверьте исходный снимок preimage/candidate-render.yaml и его SHA-256.",
        "WORKLOAD_REVIEW_REQUIRED": "Повторите проверку продолжения и сверьте план и состав ресурсов.",
        "WORKLOAD_READBACK_REQUIRED": "Найдена попытка запуска служб. Проверьте workload-resume/intent.json и нажмите «Сверить состояние».",
        "WORKLOAD_OUTCOME_UNKNOWN": "Результат не подтверждён. Сверьте журналы и состояние установки. Повторный запуск заблокирован.",
        "WORKLOAD_RESUME_PLAN_FAILED": "Сверьте журнал, права, завершённые задачи, первую публикацию, состав служб и отсутствие бизнес-запусков.",
        "WORKLOAD_RESUME_FAILED": "Проверьте журнал в workload-resume и нажмите «Сверить состояние». Повторный запуск заблокирован.",
        "INITIAL_RESUME_PLAN_FAILED": "Сверьте журнал. Нужны остановленный издатель, пустая история полномочий и завершённые миграции. Если права уже опубликованы, проверьте продолжение после публикации.",
        "INITIAL_RESUME_FAILED": "Проверьте журнал попытки и состояние издателя. Сверьте результат перед продолжением.",
        "RESUME_PLAN_FAILED": "Откройте журнал проверки. Если рабочие компоненты уже запущены, сверьтесь с разделом о продолжении частично запущенного графа.",
        "RESUME_FAILED": "Откройте журнал попытки и повторите проверку результата перед продолжением.",
        "WORK_DIRECTORY_PROFILE_CHANGED": "Укажите новый приватный каталог, чтобы проверить другой профиль.",
        "PORTABLE_PROFILE_REJECTED": "Используйте неизменённый portable-profile.json, полученный при экспорте.",
        "PORTABLE_PROFILE_PLAN_MISMATCH": "Сверьте исходную ревизию, ведомость поставки и параметры render.",
        "PORTABLE_TARGET_INPUTS_REJECTED": "Оставьте в целевом JSON только локальные пути, контекст и настройки входа.",
    }.get(code)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--state-directory", required=True, help="Существующий приватный каталог с правами 0700")
    parser.add_argument("--signed-tag", help="Точный тег локального подписанного комплекта")
    parser.add_argument("--signed-bundle", help="Приватный каталог с манифестом, подписью и ведомостью выпуска")
    parser.add_argument("--source-profile", help="Доверенный профиль источника организации вне каталога выпуска")
    parser.add_argument("--config", help="Приватный профиль установки JSON, сохранённый мастером")
    parser.add_argument("--portable-profile", help="Переносимый JSON для восстановления настроек")
    parser.add_argument("--target-inputs", help="Приватный JSON с параметрами целевой среды для restore-profile")
    parser.add_argument("--phase", choices=("plan", "preflight", "apply", "readback", "resume-plan", "resume",
                                            "export-profile", "restore-profile", "probe-storage"),
                        help="Режим без TUI. restore-profile требует --portable-profile и --target-inputs")
    parser.add_argument("--storage-class", help="Динамический класс из проверенного плана для probe-storage")
    args = parser.parse_args()
    os.umask(0o077)
    try:
        state = path_of(args.state_directory)
        private_directory(state)
        with lock_directory(state):
            result = run(args, state)
        print(json.dumps(result, ensure_ascii=False))
        return 1 if result.get("status") == "STORAGE_PROBE_FAILED" else 0
    except (Rejected, storage_probe.ProbeError) as error:
        code = str(error)
        print(f"Portable wizard rejected: {code}", file=sys.stderr)
        help_text = failure_help(code)
        if help_text:
            print(help_text, file=sys.stderr)
        if isinstance(error, storage_probe.ProbeError) and (state / storage_probe.ACTIVE).is_file():
            print(f"Пробная операция требует сверки. Квитанция — {state / storage_probe.ACTIVE}", file=sys.stderr)
        return 1
    except (OSError, KeyError, TypeError, ValueError, subprocess.SubprocessError):
        print("Portable wizard rejected: INPUT_OR_DEPENDENCY_FAILED", file=sys.stderr)
        return 1
    except (EOFError, KeyboardInterrupt):
        print("\nPortable wizard cancelled", file=sys.stderr)
        return 130


if __name__ == "__main__":
    sys.exit(main())
