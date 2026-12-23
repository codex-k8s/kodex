"""Подготовка обновления без смены схемы с проверкой очереди у владельца состояния."""

from dataclasses import dataclass
import json
from pathlib import Path
import subprocess

import bootstrap_completion as completion
import installation_parked_queue as parked
import portable_wizard as wizard


@dataclass(frozen=True)
class Approval:
    cluster: str
    namespace: str
    version: int
    receipt: Path
    digest: str
    queue: Path
    queue_digest: str
    roots: int
    connection: tuple
    config_digest: str

    def summary(self):
        return "\n".join((
            f"Кластер  {self.cluster}  ·  kodex-system  {self.namespace}",
            f"Обслуживание  версия {self.version}  ·  Ожидающих работ  {self.roots}",
            f"Квитанция обновления  {self.digest}",
            f"Квитанция очереди  {self.queue_digest}",
        ))


def checked_queue(config, state, target, schema, version, receipt, digest, *, capture):
    """Сверяет подготовленный render и живое состояние без выдачи разрешения на запись в кластер."""
    attempt = state / "queue-upgrade"
    queue = attempt / "parked-queue.json"
    wizard.require(type(version) is int and 0 < version < 2**53 and
                   type(schema) is int and 0 < schema < 2**53 and
                   wizard.HEX.fullmatch(digest) and receipt.resolve() == receipt,
                   "UPGRADE_EVIDENCE_REQUIRED")
    identity = {"cluster_uid": target["clusterUID"], "namespace_uid": target["namespaceUID"]}
    try:
        proof = completion.load(receipt, digest, allow_reconciled=True)
        wizard.require(proof["origin"] == "SAME_SCHEMA_IMAGE_UPGRADE" and
                       all(proof[k] == v for k, v in identity.items()), "UPGRADE_EVIDENCE_REQUIRED")
        completion.verify_render_pin(proof, config["render_sha256"])
    except (parked.Rejected, OSError, ValueError, TypeError, KeyError) as error:
        raise wizard.Rejected("UPGRADE_EVIDENCE_REQUIRED") from error
    with wizard.sealed_connection(config) as (pinned, fingerprints):
        wizard.require(all(target[k] == v for k, v in fingerprints.items()), "CONNECTION_MATERIAL_CHANGED")
        try:
            live = parked.State(pinned["context"], pinned["kubeconfig"])
            snapshot = parked.observe(live, identity, version, schema)
        except (parked.Rejected, OSError, ValueError, subprocess.SubprocessError) as error:
            raise wizard.Rejected("UPGRADE_QUEUE_CHANGED") from error
    snapshot["renderSHA256"] = config["render_sha256"]
    if capture:
        wizard.require(not attempt.exists() and not attempt.is_symlink(), "UPGRADE_ATTEMPT_EXISTS")
        attempt.mkdir(mode=0o700)
        wizard.sync_directory(state)
        wizard.write_json(queue, snapshot)
    wizard.private_directory(attempt)
    wizard.require(not (attempt / "intent.json").exists(), "UPGRADE_ATTEMPT_EXISTS")
    raw = wizard.read_file(queue, 8192, private=True)
    observed = json.loads(raw, object_pairs_hook=wizard.unique_fields)
    wizard.require(json.dumps(observed, sort_keys=True) == json.dumps(snapshot, sort_keys=True),
                   "UPGRADE_QUEUE_CHANGED")
    return Approval(target["clusterUID"], target["namespaceUID"], version, receipt, digest, queue,
                    wizard.checksum(raw), snapshot["observation"]["parkedRoots"], tuple(sorted(fingerprints.items())),
                    wizard.checksum(json.dumps(config, sort_keys=True).encode()))


def apply(config, state, target, schema, approval):
    """Записывает намерение до единственного запуска установщика. Повтор возможен только как чтение."""
    current = checked_queue(config, state, target, schema, approval.version, approval.receipt,
                            approval.digest, capture=False)
    wizard.require(current == approval, "UPGRADE_QUEUE_CHANGED")
    attempt = current.queue.parent
    wizard.write_json(attempt / "intent.json", {
        "clusterUID": current.cluster, "namespaceUID": current.namespace,
        "maintenanceVersion": current.version, "context": config["context"],
        "renderSHA256": config["render_sha256"], "completionSHA256": current.digest,
        "queueSHA256": current.queue_digest,
    })
    proof = wizard.installer(config, "queue-upgrade", attempt, target=target,
                             completion=(current.receipt, current.digest), queue=(current.queue, current.queue_digest))
    wizard.require(proof["parkedRoots"] == current.roots, "UPGRADE_READBACK_FAILED")
    wizard.write_json(attempt / "verified.json", proof)
    return proof
