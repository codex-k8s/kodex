#!/usr/bin/env python3
"""Проверка попытки маршрута. Запись в Kubernetes остаётся в bootstrap.sh."""

import hashlib
import json
import os
from pathlib import Path
import re
import stat
import subprocess
import sys
import tempfile
import uuid


OBJECTS = (
    "namespace/teleport", "certificates.cert-manager.io/teleport-tls",
    "secret/teleport-host-internal-ca", "service/teleport-host", "endpointslices.discovery.k8s.io/teleport-host",
    "serverstransports.traefik.io/teleport-host", "ingress/teleport-host",
    "clusterrole/kodex-teleport-dev-observer", "clusterrolebinding/kodex-teleport-dev-observers",
)
MARK = "kodex.dev/teleport-publication"


def require(condition):
    if not condition:
        raise ValueError()


def checksum(value):
    return hashlib.sha256(json.dumps(value, sort_keys=True, separators=(",", ":")).encode()).hexdigest()


def read(path):
    info = path.lstat()
    require(stat.S_ISREG(info.st_mode) and info.st_nlink == 1 and info.st_uid == os.geteuid()
            and stat.S_IMODE(info.st_mode) == 0o600 and 0 < info.st_size <= 65536)
    return json.loads(path.read_bytes())


def save(path, value):
    with tempfile.NamedTemporaryFile(mode="w", dir=path.parent) as stream:
        json.dump(value, stream)
        stream.flush()
        os.fsync(stream.fileno())
        os.link(stream.name, path)
    fd = os.open(path.parent, os.O_DIRECTORY)
    try:
        os.fsync(fd)
    finally:
        os.close(fd)


def projected(value):
    # Поля серверного распределения адресов, стандартные параметры Service,
    # состояние и служебные поля cert-manager не входят в наш запрос.
    meta = value["metadata"]
    require(not meta.get("deletionTimestamp") and not meta.get("ownerReferences"))
    labels = dict(meta.get("labels", {}))
    annotations = dict(meta.get("annotations", {}))
    annotations.pop(MARK, None)
    if value["kind"] == "Namespace":
        labels.pop("kubernetes.io/metadata.name", None)
    result = dict(kind=value["kind"], name=meta["name"], namespace=meta.get("namespace"),
                  labels=labels, annotations=annotations)
    if value["kind"] == "Secret":
        require(value.get("type", "Opaque") == "Opaque" and set(value["data"]) == {"ca.crt"})
        result["data"] = value["data"]
    elif value["kind"] == "Service":
        spec = dict(value["spec"])
        require(spec.get("clusterIP") != "None" and spec.pop("internalTrafficPolicy", "Cluster") == "Cluster")
        for key in ("clusterIP", "clusterIPs", "ipFamilies", "ipFamilyPolicy"):
            spec.pop(key, None)
        require(spec.pop("sessionAffinity", "None") == "None" and spec.pop("type", "ClusterIP") == "ClusterIP")
        result["spec"] = spec
    elif value["kind"] != "Namespace":
        for key in ("spec", "rules", "subjects", "roleRef", "aggregationRule", "addressType", "ports", "endpoints"):
            if key in value:
                result[key] = value[key]
    return checksum(result)


def proof(item, intent, before):
    meta = item["metadata"]
    require(meta["annotations"][MARK] == intent["mark"] and projected(item) == intent["body"])
    require(before == "-" or meta["uid"] == before.split(":")[0])
    return {"uid": meta["uid"], "mark": intent["mark"], "body": intent["body"]}


def measure(folder, baseline, current, mode):
    # Нельзя пропускать запись в середине, заменять существующие UID или
    # считать присоединённым объект без намерения именно этой попытки.
    count = 0
    missing = []
    for i, name in enumerate(OBJECTS):
        intent_file = folder / f"{i}.intent.json"
        receipt = folder / f"{i}.ack.json"
        issued = os.path.lexists(intent_file)
        if not issued or current[i] == baseline[i]:
            # Отсутствие после отправки create не отличает отказ от удаления.
            require(not issued or (i == count and baseline[i] != "-"))
            require(not os.path.lexists(receipt) and current[i] == baseline[i])
            continue
        require(i == count and current[i] != "-")
        observed = subprocess.run(["kubectl", "-n", "teleport", "get", name, "-o", "json"],
                                  capture_output=True, stdin=subprocess.DEVNULL, check=True, timeout=30)
        value = json.loads(observed.stdout)
        meta = value["metadata"]
        require(current[i] == meta["uid"] + ":" + meta["resourceVersion"])
        actual = proof(value, read(intent_file), baseline[i])
        if os.path.lexists(receipt):
            require(read(receipt) == actual)
        else:
            missing.append((receipt, actual))
        count += 1
    # Секрет TLS принадлежит cert-manager. Он появляется только после Certificate.
    if count < 2:
        require(current[-1] == baseline[-1])
    require(mode != "complete" or count == len(OBJECTS))
    if mode == "seal":
        for path, actual in missing:
            save(path, actual)
    print(count)


def main():
    os.umask(0o077)
    mode, raw, target, ca = sys.argv[1:]
    folder = Path(raw)
    info = folder.lstat()
    require(folder.resolve(strict=True) == folder and stat.S_ISDIR(info.st_mode)
            and info.st_uid == os.geteuid() and stat.S_IMODE(info.st_mode) == 0o700)
    plan = read(folder / "plan.json")
    require(folder.name == "teleport-route-" + plan["attempt"] and re.fullmatch("[a-f0-9]{32}", plan["attempt"])
            and plan["ca"] == ca)
    baseline = plan["rows"].split(",")
    require(len(baseline) == len(OBJECTS) + 1)
    if mode in ("measure", "complete", "seal"):
        current = target.split(",")
        require(len(current) == len(baseline))
        return measure(folder, baseline, current, mode)
    i = OBJECTS.index(target)
    intent_file = folder / f"{i}.intent.json"
    item = json.load(sys.stdin)
    if mode == "intent":
        body = projected(item)
        if not os.path.lexists(intent_file):
            save(intent_file, {"mark": uuid.uuid4().hex, "body": body})
        intent = read(intent_file)
        require(intent["body"] == body and not os.path.lexists(folder / f"{i}.ack.json"))
        item["metadata"].setdefault("annotations", {})[MARK] = intent["mark"]
        print(json.dumps(item))
    else:
        require(mode == "ack")
        save(folder / f"{i}.ack.json", proof(item, read(intent_file), baseline[i]))


if __name__ == "__main__":
    try:
        main()
    except (OSError, ValueError, TypeError, KeyError, subprocess.SubprocessError):
        sys.exit("Teleport route checkpoint rejected")
