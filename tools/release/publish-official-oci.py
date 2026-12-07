"""Доставка проверенных OCI layout из черновика выпуска в официальный GHCR."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import tarfile
import tempfile


REPOSITORY = "codex-k8s/kodex"
REGISTRY = "ghcr.io"
PREFIX = f"{REGISTRY}/{REPOSITORY}/"
INDEX = "oci-staging-index.json"
LOCK = "oci-staging-lock.json"
MAX_METADATA = 128 * 1024
MAX_ARCHIVE = (2 << 30) - 1
SHA256 = re.compile(r"[a-f0-9]{64}")
TAG = re.compile(r"v(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)(?:-(?:prealpha|rc)\.[1-9][0-9]*)?")
COMPONENT = re.compile(r"[a-z0-9]+(?:-[a-z0-9]+)*")


class Rejected(ValueError):
    """Проверка точного входа отклонила публикацию."""


def require(condition, message):
    if not condition:
        raise Rejected(message)


def unique_object(values):
    result = dict(values)
    require(len(result) == len(values), "Duplicate JSON fields")
    return result


def read_json(path):
    require(0 < path.stat().st_size <= MAX_METADATA, "Invalid metadata size")
    return json.loads(path.read_bytes(), object_pairs_hook=unique_object)


def file_digest(path):
    with path.open("rb") as stream:
        return hashlib.file_digest(stream, "sha256").hexdigest()


def command(arguments, *, timeout=60, **kwargs):
    return subprocess.run(arguments, timeout=timeout, check=True, **kwargs)


def source_revision(tag, *, verify_signature=False):
    rows = command(
        ["git", "ls-remote", "--tags", f"https://github.com/{REPOSITORY}.git",
         f"refs/tags/{tag}", f"refs/tags/{tag}^{{}}"], capture_output=True, text=True,
    ).stdout.splitlines()
    require(len(rows) == 2, "Exact annotated release tag required")
    revisions = dict(tuple(reversed(row.split("\t"))) for row in rows)
    source = revisions.get(f"refs/tags/{tag}^{{}}", "")
    require(re.fullmatch(r"[a-f0-9]{40}", source), "Exact source revision required")
    if verify_signature:
        object_sha = revisions.get(f"refs/tags/{tag}", "")
        require(re.fullmatch(r"[a-f0-9]{40}", object_sha), "Exact tag object required")
        metadata = json.loads(command(["gh", "api", f"repos/{REPOSITORY}/git/tags/{object_sha}"],
                                      capture_output=True).stdout)
        require(metadata["sha"] == object_sha and metadata["tag"] == tag and
                metadata["object"]["sha"] == source and metadata["object"]["type"] == "commit" and
                metadata["verification"]["verified"] is True, "Verified Git tag signature required")
    return source


def download(assets, name, size_limit, working):
    asset = assets.get(name, {})
    size, reference = asset.get("size"), asset.get("id")
    require(type(size) is int and 0 < size <= size_limit, f"Invalid asset size for {name}")
    require(type(reference) is int and reference > 0 and asset.get("state") == "uploaded",
            f"Missing immutable asset for {name}")
    path = working / name
    download_command = ["timeout", "240s", "gh", "api", "-H", "Accept: application/octet-stream",
                        f"repos/{REPOSITORY}/releases/assets/{reference}"]
    with path.open("xb") as stream, subprocess.Popen(download_command, stdout=subprocess.PIPE) as process:
        try:
            while chunk := process.stdout.read(1 << 20):
                require(stream.tell() + len(chunk) <= size, f"Asset exceeds registered size for {name}")
                stream.write(chunk)
            require(process.wait() == 0, f"Asset download failed for {name}")
        finally:
            if process.poll() is None:
                process.kill()
    require(path.stat().st_size == size, f"Asset size mismatch for {name}")
    return path


def image_digests(lock):
    require(lock["registry"] == {"push": REGISTRY, "node_pull": REGISTRY, "repository_prefix": REPOSITORY},
            "Registry namespace rejected")
    entries = [(image["component"], image["digest"], image["pull_ref"]) for image in lock["images"]]
    require(len(lock["external_images"]) == 1, "External image set changed")
    tooling = lock["external_images"][0]
    role = lock["role_image_input"]
    entries.extend((
        ("image-admission-tools", tooling["digest"], tooling["pull_ref"]),
        ("role-image-inputs", role["manifest_digest"], role["pull_ref"]),
    ))
    result = {}
    for component, digest, reference in entries:
        require(COMPONENT.fullmatch(component) and component not in result, "Invalid image component")
        require(digest.startswith("sha256:") and SHA256.fullmatch(digest[7:]) and
                reference == f"{PREFIX}{component}@{digest}", "Exact image reference required")
        result[component] = digest
    return result


def extract_layout(archive, destination):
    """Читает только обычные файлы OCI layout в закрытом подмножестве USTAR."""
    with archive.open("rb") as stream:
        end = archive.stat().st_size
        seen = set()
        while True:
            header = stream.read(512)
            require(len(header) == 512, "Incomplete archive header")
            if header == bytes(512):
                require(stream.read(512) == bytes(512), "Incomplete archive trailer")
                while chunk := stream.read(65536):
                    require(not any(chunk), "Unexpected archive trailer content")
                break
            name = header[:100].partition(b"\0")[0].decode("ascii")
            require(header[257:265] == b"ustar\x0000" and not any(header[345:500]) and header[156:157] == b"0",
                    "Archive extensions, links and directories are rejected")
            require(name in {"oci-layout", "index.json"} or re.fullmatch(r"blobs/sha256/[a-f0-9]{64}", name),
                    "Archive filename rejected")
            require(name not in seen and len(seen) < 1024, "Duplicate or excessive archive members")
            seen.add(name)
            size_field = header[124:136].strip(b"\0 ")
            require(re.fullmatch(rb"[0-7]{1,11}", size_field), "Invalid member size")
            size = int(size_field, 8)
            padding = (-size) % 512
            require(0 < size <= MAX_ARCHIVE and stream.tell() + size + padding + 1024 <= end,
                    "Archive member exceeds file bounds")
            target = destination / name
            target.parent.mkdir(parents=True, exist_ok=True)
            with target.open("xb") as output:
                remaining = size
                while remaining:
                    data = stream.read(min(remaining, 1 << 20))
                    require(data, "Truncated OCI member")
                    output.write(data)
                    remaining -= len(data)
            require(not any(stream.read(padding)), "Invalid member padding")
            if name.startswith("blobs/"):
                require(file_digest(target) == target.name, "OCI blob digest mismatch")
    require({"oci-layout", "index.json"} <= seen, "Incomplete OCI layout")


def publish_image(regctl, component, digest, archive, tag, temporary, environment):
    source = f"ocidir://{temporary}:pinned"
    remote = f"{PREFIX}{component}:{tag}"
    extract_layout(archive, temporary)
    content = command([regctl, "manifest", "get", source, "--format", "raw-body"],
                      capture_output=True, env=environment).stdout
    require(hashlib.sha256(content).hexdigest() == digest[7:], "OCI root digest mismatch")
    inspect = [regctl, "manifest", "head", remote, "--format", "{{.Digest}}"]
    observed = subprocess.run(inspect, capture_output=True, text=True, timeout=60, env=environment)
    if observed.returncode == 0:
        require(observed.stdout.strip() == digest, "Published release tag already has a different digest")
    else:
        require("http 404" in observed.stderr.lower(), "Could not check the existing release tag")
        command([regctl, "image", "copy", source, remote], timeout=480, env=environment)
    observed = command(inspect, capture_output=True, text=True, env=environment).stdout.strip()
    require(observed == digest, "Remote OCI readback digest mismatch")
    print(f"{component} {digest}", flush=True)


def publish(args, working):
    require(TAG.fullmatch(args.tag) and len(args.tag) <= 64 and SHA256.fullmatch(args.stage_sha256) and
            re.fullmatch(r"[1-9][0-9]{0,15}", args.release_id), "Invalid publication inputs")
    source = source_revision(args.tag, verify_signature=True)
    workflow = ".github/workflows/publish-official-oci.yml"
    command([str(Path(__file__).with_name("verify-github-owner-gate.sh")), "--workflow", workflow,
             "--environment", "production-build", "--workflow-sha", os.environ["GITHUB_SHA"],
             "--owner-actor-id", os.environ["KODEX_BUILD_OWNER_ACTOR_ID"], "--source-sha", source,
             "--mode", "publish", "--output", str(working / "owner-gate.json")])
    release = json.loads(command(["gh", "api", f"repos/{REPOSITORY}/releases/{args.release_id}"],
                                 capture_output=True).stdout)
    require(release["tag_name"] == args.tag and release["draft"] is True, "Exact draft release required")
    assets = {asset["name"]: asset for asset in release["assets"]}
    require(len(assets) == len(release["assets"]), "Duplicate draft assets")
    stage = download(assets, INDEX, MAX_METADATA, working)
    require(file_digest(stage) == args.stage_sha256, "Stage index digest mismatch")
    index = read_json(stage)
    require(index["schema"] == "kodex.official-oci-stage/v1" and index["tag"] == args.tag and
            index["source_sha"] == source and SHA256.fullmatch(index["lock_sha256"]), "Stage identity mismatch")
    lock_path = download(assets, LOCK, MAX_METADATA, working)
    require(file_digest(lock_path) == index["lock_sha256"], "Staged lock digest mismatch")
    lock = read_json(lock_path)
    command([str(Path(__file__).with_name("validate-release-lock.sh")), "--lock", str(lock_path),
             "--sha256", index["lock_sha256"], "--source-sha", source, "--profile", lock["profile"]])
    expected = image_digests(lock)
    archives = index["archive_sha256"]
    require(set(archives) == set(expected) and all(SHA256.fullmatch(value) for value in archives.values()) and
            set(assets) == {INDEX, LOCK, *(f"oci-staging-{component}.tar" for component in expected)},
            "Unexpected staged image or asset set")
    require(source_revision(args.tag) == source, "Release source changed before publication")
    environment = {**os.environ, "REGCTL_CONFIG": str(working / "regctl.json"), "DOCKER_CONFIG": str(working)}
    command([args.regctl, "registry", "login", REGISTRY, "-u", os.environ["GITHUB_ACTOR"], "--pass-stdin"],
            input=os.environ["GH_TOKEN"].encode() + b"\n", env=environment)
    for component, digest in expected.items():
        name = f"oci-staging-{component}.tar"
        archive = download(assets, name, MAX_ARCHIVE, working)
        require(file_digest(archive) == archives[component], f"Staged archive digest mismatch for {component}")
        layout = working / "layout"
        publish_image(args.regctl, component, digest, archive, args.tag, layout, environment)
        shutil.rmtree(layout)
        archive.unlink()
    require(source_revision(args.tag) == source, "Release source changed during publication")



def stage_archive(layout, archive):
    markers = [layout / "oci-layout", layout / "index.json"]
    blobs = sorted((layout / "blobs" / "sha256").iterdir())
    require(0 < len(blobs) <= 1022 and all(SHA256.fullmatch(blob.name) for blob in blobs),
            "Invalid local OCI blob set")
    files = markers + blobs
    require(all(path.is_file() and not path.is_symlink() for path in files), "OCI files must be regular files")
    approximate_size = sum(path.stat().st_size + 1024 for path in files) + 10240
    require(approximate_size <= MAX_ARCHIVE, "OCI layout exceeds GitHub asset size limit")
    with tarfile.open(archive, "x", format=tarfile.USTAR_FORMAT, dereference=True) as payload:
        for path in files:
            payload.add(path, arcname=str(path.relative_to(layout)), recursive=False)


def prepare(args):
    require(TAG.fullmatch(args.tag) and len(args.tag) <= 64, "Invalid release tag")
    source = source_revision(args.tag)
    lock = read_json(args.lock)
    lock_hash = file_digest(args.lock)
    command([str(Path(__file__).with_name("validate-release-lock.sh")), "--lock", str(args.lock),
             "--sha256", lock_hash, "--source-sha", source, "--profile", lock["profile"]])
    expected = image_digests(lock)
    args.output.mkdir(mode=0o700)
    archives = {}
    for component, digest in expected.items():
        local = args.oci_root / component
        require(local.is_dir() and not local.is_symlink(), "Invalid local OCI directory")
        manifest = command([args.regctl, "manifest", "get", f"ocidir://{local}:pinned", "--format", "raw-body"],
                           capture_output=True).stdout
        require(hashlib.sha256(manifest).hexdigest() == digest[7:], "Local OCI root digest mismatch")
        archive = args.output / f"oci-staging-{component}.tar"
        stage_archive(local, archive)
        archives[component] = file_digest(archive)
    shutil.copyfile(args.lock, args.output / LOCK)
    require(source_revision(args.tag) == source, "Release source changed during staging")
    index = args.output / INDEX
    index.write_text(json.dumps({
        "schema": "kodex.official-oci-stage/v1", "tag": args.tag, "source_sha": source,
        "lock_sha256": lock_hash, "archive_sha256": archives,
    }) + "\\n")
    print(f"Stage SHA-256 {file_digest(index)}", flush=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    modes = parser.add_subparsers(dest="mode", required=True)
    for mode in ("prepare", "publish"):
        entry = modes.add_parser(mode)
        entry.add_argument("--tag", required=True)
        entry.add_argument("--regctl", required=True)
        if mode == "prepare":
            for flag in ("oci-root", "lock", "output"):
                entry.add_argument("--" + flag, type=Path, required=True)
        else:
            for flag in ("release-id", "stage-sha256"):
                entry.add_argument("--" + flag, required=True)
    args = parser.parse_args()
    os.umask(0o077)
    try:
        if args.mode == "prepare":
            prepare(args)
        else:
            with tempfile.TemporaryDirectory(prefix="kodex-official-oci-") as directory:
                publish(args, Path(directory))
    except (OSError, ValueError, TypeError, KeyError, subprocess.SubprocessError) as error:
        parser.exit(1, f"Official OCI publication rejected: {error}\\n")


if __name__ == "__main__":
    main()
