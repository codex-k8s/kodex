"""Снимает фактический профиль и версии схем для проверки обновлений."""
import argparse
import json
from pathlib import Path
import re
import subprocess

import yaml

import bootstrap_completion

from bootstrap_completion import digest, identity, uuid_value
from deployment_profile import Rejected, require
from portable_state import (
    SCHEMA_TARGETS, State, owner, read_schema_head, verify_readback, verify_workload_ready,
)
from portable_wizard import (
    Rejected as WizardRejected, lock_directory, path_of, private_directory, read_file,
    sealed_connection, write_json,
)
from verified_installed_release import (
    NAMESPACE, WORKLOADS, load_verified_release, read_installation_identity,
)

PROFILES = {"web-only", "web-with-mattermost"}


def read_workloads(state):
    """Сверяет готовые компоненты и закрепляет их версии до чтения схем."""
    rows = json.loads(state.call(["-n", NAMESPACE, "get", "deployments", *WORKLOADS, "-o", "json"]))
    require(isinstance(rows, dict) and rows.get("kind") == "List" and isinstance(rows.get("items"), list) and
            len(rows["items"]) == len(WORKLOADS), "RELEASE_SNAPSHOT_WORKLOAD_SET_REJECTED")
    profiles = set()
    observed = {}
    for resource in rows["items"]:
        metadata = resource["metadata"]
        name = metadata["name"]
        version = metadata.get("resourceVersion")
        require(resource["apiVersion"] == "apps/v1" and resource["kind"] == "Deployment" and
                metadata["namespace"] == NAMESPACE and name in WORKLOADS and name not in observed and
                owner(resource) and not metadata.get("deletionTimestamp") and
                uuid_value(metadata.get("uid")) and
                isinstance(version, str) and 0 < len(version) <= 128 and version.isprintable(),
                "RELEASE_SNAPSHOT_WORKLOAD_REJECTED")
        verify_workload_ready(resource)
        profile = metadata.get("labels", {}).get("kodex.dev/profile")
        template_profile = resource["spec"]["template"]["metadata"].get("labels", {}).get("kodex.dev/profile")
        require(resource["spec"].get("replicas", 1) > 0 and
                profile in PROFILES and template_profile == profile, "RELEASE_SNAPSHOT_PROFILE_REJECTED")
        profiles.add(profile)
        observed[name] = (metadata["uid"], version)
    require(len(profiles) == 1, "RELEASE_SNAPSHOT_PROFILE_MISMATCH")
    return profiles.pop(), observed


def capture(state, expected, release=None, completion=None):
    """Возвращает согласованные наблюдения, добавляя тег после штатного чтения выпуска."""
    require(identity(state) == expected, "RELEASE_SNAPSHOT_TARGET_MISMATCH")
    if release is not None:
        state.discover(release.resources)
        installation = read_installation_identity(state, release)
    workloads = read_workloads(state)
    first = {component: read_schema_head(state, component) for component in SCHEMA_TARGETS}
    if release is not None:
        require(release.snapshot["profile"] == workloads[0] and release.snapshot["schemaHeads"] == first,
                "RELEASE_SNAPSHOT_SIGNED_INSTALLATION_DRIFT")
        if completion is None:
            bootstrap_completion.verify_jobs(state, release.resources)
        verify_readback(state, release.resources, completion, require_workload_readiness=True)
    second = {component: read_schema_head(state, component) for component in SCHEMA_TARGETS}
    require(first == second and read_workloads(state) == workloads, "RELEASE_SNAPSHOT_CHANGED")
    if release is not None:
        require(read_installation_identity(state, release) == installation, "RELEASE_SNAPSHOT_CHANGED")
    require(identity(state) == expected, "RELEASE_SNAPSHOT_TARGET_MISMATCH")
    return release.snapshot if release is not None else {"profile": workloads[0], "schemaHeads": second, "tag": None}


def save_snapshot(path, snapshot):
    """Сохраняет новые байты и проверяет точный результат записи."""
    content = (json.dumps(snapshot, ensure_ascii=False, indent=2) + "\n").encode()
    if not path.exists() and not path.is_symlink():
        write_json(path, snapshot)
    require(read_file(path, 4096, private=True) == content, "RELEASE_SNAPSHOT_OUTPUT_CONFLICT")
    return digest(content)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--context", required=True)
    parser.add_argument("--kubeconfig", required=True)
    parser.add_argument("--cluster-uid", required=True)
    parser.add_argument("--namespace-uid", required=True)
    parser.add_argument("--output", required=True)
    parser.add_argument("--release-evidence")
    bootstrap_completion.add_arguments(parser)
    args = parser.parse_args()
    try:
        completion = bootstrap_completion.from_arguments(args)
        require(args.release_evidence or completion is None, "RELEASE_SNAPSHOT_EVIDENCE_REQUIRED")
        require(re.fullmatch(r"[a-zA-Z0-9][a-zA-Z0-9_.:@/-]{0,252}", args.context) and
                uuid_value(args.cluster_uid) and uuid_value(args.namespace_uid), "RELEASE_SNAPSHOT_SCOPE_REQUIRED")
        output = path_of(args.output)
        require(output.parent.resolve() == output.parent and output.name != ".operation.lock",
                "RELEASE_SNAPSHOT_OUTPUT_REJECTED")
        private_directory(output.parent)
        config = {"context": args.context, "kubeconfig": args.kubeconfig}
        expected = {"cluster_uid": args.cluster_uid, "namespace_uid": args.namespace_uid}
        with lock_directory(output.parent), sealed_connection(config) as (pinned, _):
            release = load_verified_release(args.release_evidence, completion) if args.release_evidence else None
            snapshot = capture(State(pinned["context"], Path(pinned["kubeconfig"])), expected, release, completion)
            sha = save_snapshot(output, snapshot)
        print(json.dumps({"status": "RELEASE_INSTALLATION_SNAPSHOT_CAPTURED",
                          "snapshotSHA256": sha, "profile": snapshot["profile"],
                          "schemaHeads": snapshot["schemaHeads"]}))
    except (Rejected, WizardRejected) as error:
        raise SystemExit(str(error)) from None
    except (OSError, ValueError, TypeError, KeyError, AttributeError, subprocess.SubprocessError, yaml.YAMLError):
        raise SystemExit("RELEASE_SNAPSHOT_INPUT_REJECTED") from None


if __name__ == "__main__":
    main()
