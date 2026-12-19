#!/usr/bin/env python3
"""Подготовить согласованные пакеты рабочей области без передачи доступа к зеркалу в образ."""
import argparse
import base64
import hashlib
import http.client
import json
import os
from pathlib import Path
import re
import signal
import ssl
import stat
import sys
import tarfile
import tempfile
import time

SHA = r"[0-9a-f]{64}"
HOST = r"[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)*"
MIRROR = re.compile(r"https://(" + HOST + r")(?::([1-9][0-9]{0,4}))?((?:/[a-zA-Z0-9_-]+)*)")
BASE = HOST + r"(?::[0-9]{1,5})?(?:/[a-z0-9][a-z0-9._-]*)+@sha256:" + SHA
WHEEL = re.compile(r"([a-zA-Z0-9][a-zA-Z0-9._]*)-([0-9][a-zA-Z0-9._+!]*)(?:-[0-9][a-zA-Z0-9_]*)?(?:-[a-zA-Z0-9_.]+){3}\.whl")
NPM_NAME = r"(?:@[a-z0-9][a-z0-9._-]*/)?[a-z0-9][a-z0-9._-]*"
VERSION = r"(?:0|[1-9][0-9]*)(?:\.(?:0|[1-9][0-9]*)){2}(?:-[a-zA-Z0-9.-]+)?"
LIMIT = 128 << 20


class Rejected(Exception):
    """Фиксированная диагностика без адресов и содержимого профиля или ответа."""


def require(condition, reason="invalid package approval"):
    if not condition:
        raise Rejected(reason)


def unique(pairs):
    result = dict(pairs)
    require(len(pairs) == len(result))
    return result


def read_private(path):
    fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
    with os.fdopen(fd, "rb") as stream:
        info = os.fstat(fd)
        require(stat.S_ISREG(info.st_mode) and info.st_nlink == 1 and
                info.st_uid == os.getuid() and stat.S_IMODE(info.st_mode) == 0o600,
                "private input must be an owned 0600 regular file")
        data = stream.read((1 << 20) + 1)
        require(0 < len(data) <= 1 << 20)
        return data


def matches(pattern, value):
    return isinstance(value, str) and len(value) <= 1024 and re.fullmatch(pattern, value) is not None


def approval(profile, catalog):
    config = json.loads(read_private(profile), object_pairs_hook=unique)
    require(isinstance(config, dict) and set(config) == {
        "mirror", "certificateSha256", "catalogSha256", "base", "sourceRevision"})
    require(matches(MIRROR, config["mirror"]) and matches(SHA, config["certificateSha256"])
            and matches(BASE, config["base"]) and matches(r"[a-f0-9]{40}", config["sourceRevision"]))
    host, port, prefix = MIRROR.fullmatch(config["mirror"]).groups()
    require(int(port or 443) <= 65535)
    data = read_private(catalog)
    require(hashlib.sha256(data).hexdigest() == config["catalogSha256"], "catalog digest mismatch")
    plan = json.loads(data, object_pairs_hook=unique)
    require(isinstance(plan, dict) and set(plan) == {"pip", "npm"}
            and all(isinstance(items, list) for items in plan.values())
            and 0 < len(plan["pip"]) + len(plan["npm"]) <= 512)
    entries = []
    names = set()
    for manager in ("pip", "npm"):
        for item in plan[manager]:
            require(isinstance(item, dict) and matches(SHA, item.get("sha256")))
            if manager == "pip":
                require(set(item) == {"wheel", "sha256"} and matches(WHEEL, item["wheel"]))
                filename = item["wheel"]
                name, version = WHEEL.fullmatch(filename).groups()
                name = re.sub(r"[._]+", "-", name.lower())
                remote = "/wheels/" + filename
            else:
                require(set(item) == {"name", "version", "sha256"}
                        and matches(NPM_NAME, item["name"]) and matches(VERSION, item["version"]))
                name, version = item["name"], item["version"]
                remote = f"/npm/{name}/-/{name.split('/')[-1]}-{version}.tgz"
                filename = item["sha256"] + ".tgz"
            require((manager, name) not in names and len(filename) <= 225 and len(remote) < 512)
            names.add((manager, name))
            entries.append((manager, name, version, prefix + remote, filename, item["sha256"]))
    return config, host, int(port or 443), entries


def fetch(context, host, port, certificate, remote, destination, expected, remaining, deadline):
    # Ровно один запрос по уже проверенному соединению. Нет redirect, proxy, netrc и cookie jar.
    conn = http.client.HTTPSConnection(host, port, timeout=15, context=context)
    conn.auto_open = False
    try:
        conn.connect()
        require(hashlib.sha256(conn.sock.getpeercert(binary_form=True)).hexdigest() == certificate,
                "mirror certificate mismatch")
        conn.request("GET", remote, headers={"Accept-Encoding": "identity", "Connection": "close"})
        with conn.getresponse() as response:
            require(response.status == 200 and not response.getheader("Content-Encoding")
                    and not response.getheader("Location"), "mirror response rejected")
            sha256, sha512, count = hashlib.sha256(), hashlib.sha512(), 0
            with destination.open("xb") as target:
                while block := response.read1(65536):
                    count += len(block)
                    require(time.monotonic() < deadline and count <= min(LIMIT, remaining),
                            "mirror download budget exceeded")
                    sha256.update(block)
                    sha512.update(block)
                    target.write(block)
            require(count and sha256.hexdigest() == expected and response.length in (0, None),
                    "package digest mismatch")
            return count, "sha512-" + base64.b64encode(sha512.digest()).decode("ascii")
    finally:
        conn.close()


def write_json(path, value):
    path.write_text(json.dumps(value, sort_keys=True, indent=2) + "\n", encoding="ascii")


def prepare(profile, catalog, output, ca=None):
    config, host, port, entries = approval(profile, catalog)
    require(not os.path.lexists(output), "output already exists")
    context = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
    if ca:
        context.load_verify_locations(cafile=ca)
    else:
        context.load_default_certs()
    context.hostname_checks_common_name = False
    context.minimum_version = ssl.TLSVersion.TLSv1_3
    with tempfile.TemporaryDirectory(dir=output.parent) as temp:
        result = Path(temp) / "prepared"
        cache = result / "offline"
        result.mkdir(mode=0o700)
        cache.mkdir(mode=0o700)
        requirements, packages, dependencies = [], {}, {}
        remaining, deadline = 480 << 20, time.monotonic() + 300
        for manager, name, version, remote, filename, digest in entries:
            require(time.monotonic() < deadline, "mirror download budget exceeded")
            size, integrity = fetch(context, host, port, config["certificateSha256"], remote,
                                    cache / filename, digest, remaining, deadline)
            remaining -= size
            if manager == "pip":
                requirements.append(f"{name}=={version} --hash=sha256:{digest}\n")
            else:
                dependencies[name] = "file:" + filename
                packages["node_modules/" + name] = {
                    "version": version, "resolved": dependencies[name], "integrity": integrity}
        if requirements:
            (cache / "requirements.txt").write_text("".join(requirements), encoding="ascii")
        if packages:
            root = {"name": "workspace-offline", "version": "1.0.0", "dependencies": dependencies}
            write_json(cache / "package.json", dict(root, private=True))
            write_json(cache / "package-lock.json", {"name": root["name"], "version": root["version"],
                                                     "lockfileVersion": 3, "requires": True,
                                                     "packages": {"": root, **packages}})
        create_recipe(result, cache, config)
        require(not os.path.lexists(output), "output already exists")
        result.rename(output)


def create_recipe(result, cache, config):
    scripts = Path(__file__).with_name("workspace-packages")
    (cache / "install.sh").write_bytes((scripts / "install.sh").read_bytes())
    files = sorted(cache.iterdir())
    sums = "".join(hashlib.sha256(path.read_bytes()).hexdigest() + "  " + path.name + "\n" for path in files)
    manifest = cache / "SHA256SUMS"
    manifest.write_text(sums, encoding="ascii")
    seal = hashlib.sha256(manifest.read_bytes()).hexdigest()
    recipe = (scripts / "Dockerfile.in").read_text(encoding="utf-8")
    (result / "Dockerfile").write_text(recipe.replace("@BASE@", config["base"]).replace("@SEAL@", seal),
                                       encoding="utf-8")
    source = hashlib.sha256(config["sourceRevision"].encode("ascii")).hexdigest()
    binding = result / "source.sha256"
    binding.write_text(source, encoding="ascii")
    archive = result / "context.tar"
    with tarfile.open(archive, "x", format=tarfile.GNU_FORMAT) as tar:
        for path in [binding, manifest, *files]:
            member = ".kodex/source.sha256" if path == binding else "offline/" + path.name
            info = tarfile.TarInfo(member)
            info.size = path.stat().st_size
            with path.open("rb") as stream:
                tar.addfile(info, stream)
    with archive.open("rb") as stream:
        digest = hashlib.file_digest(stream, "sha256").hexdigest()
    write_json(result / "pins.json", {"sourceRevision": config["sourceRevision"], "sourceSha256": source,
                                      "contextSha256": digest, "catalogSha256": config["catalogSha256"]})


class Options(argparse.ArgumentParser):
    def error(self, message):
        self.exit(2, "Invalid workspace package options. Use --help.\n")


def expired(*_):
    raise Rejected("package preparation deadline exceeded")


def main():
    parser = Options(description=__doc__, allow_abbrev=False)
    for name in ("profile", "catalog", "output"):
        parser.add_argument("--" + name, type=Path, required=True)
    parser.add_argument("--ca", type=Path)
    try:
        options = parser.parse_args()
        signal.signal(signal.SIGALRM, expired)
        signal.alarm(360)
        prepare(**vars(options))
    except Rejected as error:
        sys.exit("Workspace packages rejected: " + str(error))
    except (OSError, ValueError, http.client.HTTPException, RecursionError, tarfile.TarError):
        sys.exit("Workspace packages unavailable: check local inputs, TLS or mirror")
    finally:
        signal.alarm(0)


if __name__ == "__main__":
    main()
