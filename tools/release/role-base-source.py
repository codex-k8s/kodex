#!/usr/bin/env python3
"""Проецирует публичный Dockerfile подтверждённой базы, не читая рабочую копию."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import stat
import subprocess


SOURCE = "services/jobs/agent-runner/Dockerfile"
CONTRACT = "contracts/runtime-controller/v10/agent-runner-input.schema.json"
# JSON пересылается в yq отдельным аргументом окружения, под лимитом execve.
MAX_JSON_BYTES = 110_000


def local_metadata(path, digest):
    if path.parent.resolve() != path.parent:
        return None
    directory = path.parent.stat()
    if directory.st_uid != os.getuid() or stat.S_IMODE(directory.st_mode) != 0o700:
        return None
    fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
    with os.fdopen(fd, "rb") as stream:
        attrs = os.fstat(fd)
        if (not stat.S_ISREG(attrs.st_mode) or attrs.st_uid != os.getuid() or attrs.st_nlink != 1
                or stat.S_IMODE(attrs.st_mode) != 0o600 or attrs.st_size > 512):
            return None
        value = json.loads(stream.read(513))
    if (not isinstance(value, dict) or set(value) != {"imageDigest", "sourceRevision", "target", "dockerfileSha256"}
            or value["imageDigest"] != digest or value["target"] not in ("local-runtime", "full-runtime")
            or not re.fullmatch("[a-f0-9]{64}", value["dockerfileSha256"])):
        return None
    return value


def snapshot(args):
    if not re.fullmatch("sha256:[a-f0-9]{64}", args.image_digest):
        return {}
    if args.local_pin:
        data = local_metadata(args.local_pin, args.image_digest)
        if not data:
            return {}
    else:
        data = {"imageDigest": args.image_digest, "sourceRevision": args.revision,
                "target": "default-runtime", "dockerfileSha256": args.dockerfile_sha256}
    revision = data["sourceRevision"]
    if not re.fullmatch("[a-f0-9]{40}", revision):
        return {}

    def git(*command):
        return subprocess.run(["git", "--no-replace-objects", "-C", str(args.source_root), *command],
                              env={"PATH": os.defpath, "GIT_NO_LAZY_FETCH": "1", "GIT_TERMINAL_PROMPT": "0"},
                              check=True, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, timeout=10).stdout

    def blob(path, limit):
        entry = git("ls-tree", "-l", revision, "--", path).split()
        if (len(entry) != 5 or entry[0] != b"100644" or entry[1] != b"blob"
                or entry[4].decode() != path or not 0 < int(entry[3]) < limit):
            raise ValueError("Invalid source blob")
        return git("cat-file", "blob", entry[2].decode())

    raw = blob(SOURCE, MAX_JSON_BYTES)
    checksum = hashlib.sha256(raw).hexdigest()
    if data["dockerfileSha256"] is not None and checksum != data["dockerfileSha256"]:
        return {}
    text = raw.decode("utf-8")
    if not re.search(r"^FROM .+ AS " + re.escape(data["target"]) + r"$", text, re.MULTILINE):
        return {}
    result = {"baseDockerfile": {**data, "dockerfileSha256": checksum, "dockerfile": text}}
    if args.runner_contract_from_source:
        if not args.local_pin or git("cat-file", "-t", revision) != b"commit\n":
            return {}
        contract = blob(CONTRACT, 1 << 20)
        schema = json.loads(contract)
        if (not isinstance(schema, dict) or schema.get("$id") != "urn:kodex:contract:runtime:agent-runner-input:v10"
                or schema.get("properties", {}).get("schema", {}).get("const") != "kodex.agent-runner-input.v10"):
            return {}
        # Один формат с render-local.sh и render-web-only.sh, включая последний LF.
        canonical = subprocess.run(["jq", "-cS", "."], input=contract, env={"PATH": os.defpath},
                                   stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, check=True, timeout=5).stdout
        if not canonical.endswith(b"\n") or canonical.count(b"\n") != 1:
            return {}
        result["roleRuntimeContractSHA256"] = hashlib.sha256(canonical).hexdigest()
    return result


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--source-root", required=True, type=Path)
    parser.add_argument("--image-digest", required=True)
    source = parser.add_mutually_exclusive_group(required=True)
    source.add_argument("--local-pin", type=Path)
    source.add_argument("--revision")
    parser.add_argument("--dockerfile-sha256")
    parser.add_argument("--runner-contract-from-source", action="store_true")
    args = parser.parse_args()
    try:
        text = json.dumps(snapshot(args), ensure_ascii=False, separators=(",", ":"))
        print(text if len(text.encode()) < MAX_JSON_BYTES else "{}")
    except (OSError, ValueError, TypeError, AttributeError, RecursionError, subprocess.SubprocessError):
        # Старый образ, отсутствующая Git-история или иная база. Доступ не расширяем.
        print("{}")


if __name__ == "__main__":
    main()
