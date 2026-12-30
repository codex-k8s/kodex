"""Готовит замкнутый контекст сборки из доверенной ревизии и локального Go cache."""

import argparse
import hashlib
import io
import os
from pathlib import Path
import re
import stat
import tarfile
import tempfile


ROOT = Path(__file__).resolve().with_name("application-builder")
MAXIMUM_FILE = 32 << 20
MAXIMUM_CONTEXT = 64 << 20
FILE_PATH = re.compile(r"[a-z0-9._/-]+/@v/v[a-z0-9.-]+\.(?:info|mod|zip)")


def read_regular(directory, name):
    """Читает ограниченный обычный файл, запретив ссылки на всех уровнях."""
    parts = name.split("/")
    if any(part in {"", ".", ".."} for part in parts):
        raise ValueError
    current = os.open(directory, os.O_DIRECTORY | os.O_NOFOLLOW)
    try:
        for component in parts[:-1]:
            child = os.open(component, os.O_DIRECTORY | os.O_NOFOLLOW, dir_fd=current)
            os.close(current)
            current = child
        fd = os.open(parts[-1], os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK, dir_fd=current)
        with os.fdopen(fd, "rb") as source:
            meta = os.fstat(source.fileno())
            if not stat.S_ISREG(meta.st_mode) or not 0 < meta.st_size <= MAXIMUM_FILE:
                raise ValueError
            result = source.read(MAXIMUM_FILE + 1)
            if len(result) != meta.st_size:
                raise ValueError
            return result
    finally:
        os.close(current)


def entries(cache, root):
    """Переносит только зафиксированные публичные файлы без исходников пользователя."""
    for name, source in (
        ("Dockerfile", "Dockerfile"),
        ("go.mod", "modules.mod"),
        ("go.sum", "modules.sum"),
        ("main.go", "main.go.fixture"),
    ):
        yield name, read_regular(root, source)
    previous = ""
    for record in read_regular(root, "modules.sha256").decode("ascii").splitlines():
        digest, name = record.split("  ")
        if name <= previous or not FILE_PATH.fullmatch(name):
            raise ValueError
        previous = name
        raw = read_regular(cache, "cache/download/" + name)
        if hashlib.sha256(raw).hexdigest() != digest:
            raise ValueError
        yield "proxy/" + name, raw
    if not previous:
        raise ValueError


def prepare(cache, output, root=ROOT):
    """Публикует только полный tar с воспроизводимыми метаданными, без перезаписи."""
    total = 0
    with tempfile.TemporaryDirectory(dir=output.parent) as temp:
        path = Path(temp) / "build.tar"
        with path.open("xb") as target:
            os.fchmod(target.fileno(), 0o600)
            with tarfile.open(fileobj=target, mode="w", format=tarfile.USTAR_FORMAT) as archive:
                for name, raw in entries(cache, root):
                    total += len(raw)
                    if total > MAXIMUM_CONTEXT:
                        raise ValueError
                    metadata = tarfile.TarInfo(name)
                    metadata.size = len(raw)
                    archive.addfile(metadata, io.BytesIO(raw))
            target.flush()
            os.fsync(target.fileno())
        with path.open("rb") as content:
            digest = hashlib.file_digest(content, "sha256").hexdigest()
        os.link(path, output)
        return digest


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--gomodcache", type=Path, required=True)
    parser.add_argument("--output", type=Path, required=True)
    args = parser.parse_args()
    try:
        digest = prepare(args.gomodcache, args.output)
    except (OSError, ValueError, tarfile.TarError):
        parser.exit(1, "Application builder context rejected\n")
    print("Application builder context SHA256", digest)


if __name__ == "__main__":
    main()
