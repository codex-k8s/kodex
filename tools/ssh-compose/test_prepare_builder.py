"""Проверки замкнутого контекста автономной сборки."""

import hashlib
import os
from pathlib import Path
import tarfile
import tempfile
import unittest

import prepare_builder


class BuilderContextTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.directory = Path(temp.name)
        self.root = self.directory / "fixture"
        self.root.mkdir()
        self.cache = self.directory / "module"
        self.output = self.directory / "context.tar"
        self.module = "example.invalid/example/@v/v1.0.0.mod"
        self.file = self.cache / "cache/download" / self.module
        self.file.parent.mkdir(parents=True)
        self.file.write_bytes(b"fixture")
        (self.file.parent / "extra.mod").write_bytes(b"excluded")
        for name in ("Dockerfile", "modules.mod", "modules.sum", "main.go.fixture"):
            (self.root / name).write_bytes(b"input")
        self.manifest = self.root / "modules.sha256"
        self.manifest.write_text(hashlib.sha256(b"fixture").hexdigest() + "  " + self.module + "\n")

    def test_exact_context(self):
        digest = prepare_builder.prepare(self.cache, self.output, self.root)
        os.utime(self.file, (1, 2))
        second = self.directory / "repeat.tar"
        self.assertEqual(prepare_builder.prepare(self.cache, second, self.root), digest)
        self.assertEqual(second.read_bytes(), self.output.read_bytes())
        self.assertEqual(self.output.stat().st_mode & 0o777, 0o600)
        with tarfile.open(self.output) as archive:
            self.assertEqual(archive.getnames(), ["Dockerfile", "go.mod", "go.sum", "main.go", "proxy/" + self.module])
        with self.assertRaises(FileExistsError):
            prepare_builder.prepare(self.cache, self.output, self.root)

    def test_reject_tampering(self):
        self.file.write_bytes(b"changed")
        with self.assertRaises(ValueError):
            prepare_builder.prepare(self.cache, self.output, self.root)
        self.assertFalse(self.output.exists())

    def test_reject_directory_link(self):
        parent = self.file.parent
        target = parent.rename(self.directory / "elsewhere")
        parent.symlink_to(target, target_is_directory=True)
        with self.assertRaises(OSError):
            prepare_builder.prepare(self.cache, self.output, self.root)
        self.assertFalse(self.output.exists())

    def test_reject_duplicate_and_parent(self):
        wire = self.manifest.read_text()
        for malformed in (wire + wire, wire.replace("example.invalid/", "../")):
            self.manifest.write_text(malformed)
            with self.assertRaises(ValueError):
                prepare_builder.prepare(self.cache, self.output, self.root)
            self.assertFalse(self.output.exists())

    def test_pinned_sqlite_closure(self):
        root = prepare_builder.ROOT
        names = {line.split()[1] for line in (root / "modules.sha256").read_text().splitlines()}
        versions = [line.split()[:2] for line in (root / "modules.sum").read_text().splitlines()]
        expected = {f"{name}/@v/{version}.{suffix}" for name, version in versions if "/" not in version
                    for suffix in ("mod", "zip", "info")}
        self.assertEqual(expected, names)
        self.assertIn("modernc.org/sqlite/@v/v1.54.0.zip", names)
