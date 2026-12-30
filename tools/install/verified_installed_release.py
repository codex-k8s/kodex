"""Связывает подписанный выпуск с точным рендером для установки и последующего чтения."""
from dataclasses import dataclass
import json
from pathlib import Path
import subprocess
import tempfile

import yaml

import bootstrap_completion
import bootstrap_upgrade as upgrade
import release_materializer
from deployment_profile import read_render_profile, require, require_web_only_target
from portable_state import verify_resource
from portable_wizard import path_of, read_file, read_json, unique_fields

NAMESPACE = "kodex-system"
WORKLOADS = ("control-plane", "control-api-gateway", "runtime-controller", "staff-control-center")
CONTROLLED_WORKLOADS = {"Deployment", "StatefulSet", "DaemonSet", "CronJob"}
BOOTSTRAP_COMPONENTS = {
    "control-plane-migrate": "control-plane",
    "control-plane-broker-bootstrap": "control-plane",
    "internal-rpc-authority-migrate": "internal-rpc-authority",
    "email-bridge-migration": "email-bridge-migration",
}
LOCKED_IMAGE_MISMATCH = "RELEASE_SNAPSHOT_LOCKED_IMAGE_MISMATCH"
EVIDENCE_FIELDS = {"tag", "directory", "publicKey", "signerSHA256", "render", "renderSHA256"}
PROFILE_EVIDENCE_FIELDS = (EVIDENCE_FIELDS - {"publicKey", "signerSHA256"}) | {"sourceProfile"}
ASSET_LIMITS = {"release-manifest.json": 8192, "release-manifest.sig": 64, "release-lock.json": 262144}
VERIFIER = Path(__file__).resolve().parents[1] / "release" / "check-update.mjs"


@dataclass(frozen=True)
class VerifiedInstallationRelease:
    """Проверенные исходные данные для ещё не выполненного чтения установки."""
    snapshot: dict
    resources: list
    installation: dict


def pod_spec(resource):
    """Возвращает предписанный шаблон для контроллера с действующим workload."""
    if resource["kind"] == "CronJob":
        return resource["spec"]["jobTemplate"]["spec"]["template"]["spec"]
    return resource["spec"]["template"]["spec"]


def preserved_plan_jobs(resources, lock):
    """Исключает только задания, которые штатный профиль переносит из прежнего выпуска."""
    if any(row["kind"] == "ConfigMap" and row["metadata"].get("namespace") == NAMESPACE and
           row["metadata"]["name"].startswith("kodex-bootstrap-upgrade-") for row in resources):
        profile, _ = upgrade.render_profile(resources)
        names = bootstrap_completion.JOBS if profile["schema"] == upgrade.IMAGE_SCHEMA else upgrade.PRESERVED
    elif lock["schema_heads"]["control-plane"] == upgrade.WORKFLOW_FILE_PROVENANCE_SCHEMA and any(
            row["kind"] == "Job" and row["metadata"].get("namespace") == NAMESPACE and
            row["metadata"]["name"].startswith(release_materializer.JOB_PREFIX) for row in resources):
        # Принятие ранее мигрированной установки сохраняет все пять заданий без профиля upgrade.
        release_materializer.resolve(resources, versioned_required=True)
        names = bootstrap_completion.JOBS
    else:
        return ()
    jobs = bootstrap_completion.desired_jobs(resources)
    for name in names:
        upgrade.immutable_job(jobs[name])
    return names


def verify_job_image(resource, spec, components):
    """Подписанный образ другого компонента не подходит для запуска этого задания."""
    name = resource["metadata"]["name"]
    component = BOOTSTRAP_COMPONENTS.get(name)
    if name == release_materializer.JOB or name.startswith(release_materializer.JOB_PREFIX):
        component = "image-admission"
    if component:
        images = [item["image"] for item in spec["containers"]]
        require(resource["metadata"].get("namespace") == NAMESPACE and images == [components[component]],
                LOCKED_IMAGE_MISMATCH)


def verify_release_images(resources, lock, *, fresh=False, planned=False):
    """Проверяет основные образы и все ссылки рендера в репозиториях выпуска."""
    components = {item["component"]: item["pull_ref"] for item in lock["images"]}
    expected = {name: components[name] for name in WORKLOADS}
    allowed = {*components.values(), *(item["pull_ref"] for item in lock["external_images"])}
    repository_prefix = lock["registry"]["repository_prefix"] + "/"
    component_names = {*components, *(item["component"] for item in lock["external_images"])}
    observed = set()
    preserved = preserved_plan_jobs(resources, lock) if planned and not fresh else ()
    kinds = CONTROLLED_WORKLOADS | {"Job"} if fresh or planned else CONTROLLED_WORKLOADS
    for resource in resources:
        if resource["kind"] not in kinds or (resource["kind"] == "Job" and resource["metadata"]["name"] in preserved):
            # Завершённые bootstrap Jobs могут сохранить образы предыдущего выпуска.
            continue
        spec = pod_spec(resource)
        name = resource["metadata"]["name"]
        if resource["kind"] == "Job":
            verify_job_image(resource, spec, components)
        if resource["kind"] == "Deployment" and name in expected:
            containers = [item["image"] for item in spec["containers"] if item["name"] == name]
            require(resource["metadata"]["namespace"] == NAMESPACE and name not in observed and
                    containers == [expected[name]], "RELEASE_SNAPSHOT_CORE_IMAGE_MISMATCH")
            observed.add(name)
        for container in (*spec.get("containers", []), *spec.get("initContainers", [])):
            image = container["image"]
            reference, _, image_digest = image.rpartition("@")
            require(reference and image_digest.startswith("sha256:") and
                    bootstrap_completion.hex_value(image_digest[7:]) and image_digest[7:] != "0" * 64,
                    "RELEASE_SNAPSHOT_IMAGE_PIN_REQUIRED")
            repository = reference.partition("/")[2]
            name = reference.rsplit("/", 1)[-1].partition(":")[0]
            if repository.startswith(repository_prefix) or name in component_names:
                require(image in allowed, LOCKED_IMAGE_MISMATCH)
    require(observed == set(expected), "RELEASE_SNAPSHOT_CORE_IMAGE_SET_MISMATCH")
    require(lock.get("profile") == "web-only", "RELEASE_SNAPSHOT_PROFILE_MISMATCH")
    require_web_only_target(resources, rejection="RELEASE_SNAPSHOT_PROFILE_MISMATCH")


def verify_package(evidence, declaration, *, source_digest=None):
    """Проверяет один неизменяемый снимок подписи, lock и публичного ключа."""
    directory = path_of(evidence["directory"])
    require(directory.resolve() == directory and directory.is_dir(), "RELEASE_SNAPSHOT_PACKAGE_PATH_REJECTED")
    assets = {name: read_file(directory / name, limit) for name, limit in ASSET_LIMITS.items()}
    heads = json.loads(declaration["schema-heads.json"], object_pairs_hook=unique_fields)
    require(bootstrap_completion.digest(assets["release-lock.json"]) == declaration["release-lock.sha256"],
            "RELEASE_SNAPSHOT_RELEASE_LOCK_MISMATCH")
    lock = json.loads(assets["release-lock.json"], object_pairs_hook=unique_fields)
    with tempfile.TemporaryDirectory(prefix="kodex-installed-release-") as temporary:
        folder = Path(temporary)
        for name, content in assets.items():
            (folder / name).write_bytes(content)
        identity = []
        if "sourceProfile" in evidence:
            # Подпись проверяется по копии. Граница доверия относится к исходному каталогу.
            identity = ["--source-profile", str(path_of(evidence["sourceProfile"]))]
            if source_digest is not None:
                identity += ["--source-profile-sha256", source_digest]
        elif "publicKey" in evidence:
            (folder / "public.pem").write_bytes(read_file(path_of(evidence["publicKey"]), 4096))
            identity = ["--public-key", str(folder / "public.pem"), "--signer-sha256", evidence["signerSHA256"]]
        (folder / "initial.json").write_text(json.dumps({"profile": lock["profile"], "schemaHeads": heads, "tag": None}),
                                            encoding="utf-8")
        result = subprocess.run(["node", str(VERIFIER), "verify",
                                 "--directory", str(directory), "--manifest", str(folder / "release-manifest.json"),
                                 "--signature", str(folder / "release-manifest.sig"),
                                 *identity,
                                 "--release-lock", str(folder / "release-lock.json"),
                                 "--tag=" + evidence["tag"],
                                 "--source-sha", declaration["source.sha"], "--installed", str(folder / "initial.json")],
                                stdin=subprocess.DEVNULL, capture_output=True, timeout=15, check=False)
    require(result.returncode == 0 and 0 < len(result.stdout) <= 8192, "RELEASE_SNAPSHOT_SIGNED_PACKAGE_REJECTED")
    report = json.loads(result.stdout, object_pairs_hook=unique_fields)
    manifest = report["candidate"]
    require(report["status"] == "INSTALLED_VERSION_UNKNOWN" and manifest["schemaHeads"] == heads and
            manifest["sourceSHA"] == declaration["source.sha"] and
            manifest["releaseLockSHA256"] == declaration["release-lock.sha256"], "RELEASE_SNAPSHOT_PACKAGE_PINS_MISMATCH")
    return {"profile": manifest["profile"], "schemaHeads": heads, "tag": manifest["tag"]}, lock


def verified_render_installation(resources):
    """Возвращает единственную декларацию установки из проверенного профиля рендера."""
    read_render_profile(resources)
    installations = [row for row in resources if row["kind"] == "ConfigMap" and
                     row["metadata"]["name"] == "kodex-installation-profile" and
                     row["metadata"].get("namespace") == NAMESPACE]
    require(len(installations) == 1 and installations[0]["metadata"].get("labels", {}).get(
            "app.kubernetes.io/managed-by") == "kodex-install", "RELEASE_SNAPSHOT_INSTALLATION_OWNER_REQUIRED")
    return installations[0]


def verify_acquired_render(render, receipt, *, fresh=False):
    """Связывает приватные снимки рендера и lock после проверки издателя CLI-командой acquire."""
    observation = read_json(receipt)
    require(observation["status"] == "RELEASE_ACQUIRED", "RELEASE_BUNDLE_ACQUISITION_REQUIRED")
    directory = path_of(observation["directory"])
    lock_raw = read_file(directory / "release-lock.json", ASSET_LIMITS["release-lock.json"], private=True)
    lock = json.loads(lock_raw, object_pairs_hook=unique_fields)
    require(observation.get("profile") == lock.get("profile") == "web-only", "RELEASE_SNAPSHOT_PROFILE_MISMATCH")
    resources = list(filter(None, yaml.safe_load_all(read_file(render, 32 << 20, private=True))))
    declaration = verified_render_installation(resources)["data"]
    heads = json.loads(declaration["schema-heads.json"], object_pairs_hook=unique_fields)
    require(declaration["source.sha"] == observation["sourceSHA"] == lock["source_sha"] and
            declaration["release-lock.sha256"] == observation["releaseLockSHA256"] ==
            bootstrap_completion.digest(lock_raw) and heads == observation["schemaHeads"] == lock["schema_heads"],
            "RELEASE_SNAPSHOT_PACKAGE_PINS_MISMATCH")
    verify_release_images(resources, lock, fresh=fresh)


def load_verified_release(evidence_path, completion):
    """Связывает доказательство подписанного выпуска с точными байтами рендера."""
    evidence = read_json(path_of(evidence_path))
    require(isinstance(evidence, dict) and set(evidence) in (EVIDENCE_FIELDS, PROFILE_EVIDENCE_FIELDS) and
            all(isinstance(value, str) and value for value in evidence.values()), "RELEASE_SNAPSHOT_EVIDENCE_REJECTED")
    raw = read_file(path_of(evidence["render"]), 32 << 20)
    render_sha = bootstrap_completion.digest(raw)
    require(render_sha == evidence["renderSHA256"], "RELEASE_SNAPSHOT_RENDER_DIGEST_MISMATCH")
    bootstrap_completion.verify_render_pin(completion, render_sha)
    resources = list(filter(None, yaml.safe_load_all(raw)))
    installation = verified_render_installation(resources)
    snapshot, lock = verify_package(evidence, installation["data"])
    verify_release_images(resources, lock)
    return VerifiedInstallationRelease(snapshot, resources, installation)


def read_installation_identity(state, release):
    """Закрепляет текущий объект профиля между двумя наблюдениями готовой установки."""
    actual = state.get(release.installation)
    require(actual is not None and actual.get("data") == release.installation["data"],
            "RELEASE_SNAPSHOT_INSTALLATION_DRIFT")
    verify_resource(release.installation, actual)
    metadata = actual["metadata"]
    revision = metadata.get("resourceVersion")
    require(not metadata.get("deletionTimestamp") and bootstrap_completion.uuid_value(metadata.get("uid")) and
            isinstance(revision, str) and 0 < len(revision) <= 128 and revision.isprintable(),
            "RELEASE_SNAPSHOT_INSTALLATION_IDENTITY_REQUIRED")
    return metadata["uid"], revision
