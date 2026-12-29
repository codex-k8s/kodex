"""Проверки выбора записей и файлового плана без обращения к настоящим каталогам."""

import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import portable_local_cache as cache


class LocalCacheTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.folder = Path(temp.name)
        self.fields = dict(directory=temp.name, builder="default", age="4", profile="shared", goage="72",
                           step=cache.STEPS["build"], selected=["record"])
        self.actions = []
        self.remaining = True
        self.lost = False
        self.pin = "1" * 64
        self.file = self.folder / "ab" / "sample"
        self.file.parent.mkdir()
        self.file.touch()
        stub = patch.object(cache, "invoke", side_effect=self.cli)
        stub.start()
        self.addCleanup(stub.stop)

    def cli(self, argv, *args, **kwargs):
        tool, mode, *flags = argv[2:]
        if mode == "prune":
            self.actions.append(flags)
            if self.lost:
                raise TimeoutError()
            if "go-build" in tool or "material-install" in tool:
                self.file.unlink()
                return b'{"status":"PASS","removedCount":1}'
            self.remaining = False
            if "local-build" in tool:
                return b'{"status":"PASS","outcomes":[{"id":"record","effect":"ABSENT_AFTER"}]}'
            removed = ["record"] if "host" in tool else [{"name": "record"}]
            return json.dumps(dict(mode="PRUNE", removed=removed)).encode()
        self.assertEqual(mode, "audit")
        if "--output-plan" in flags:
            def identity(folder):
                stat = folder.stat()
                return [stat.st_dev, stat.st_ino, stat.st_uid, stat.st_gid, stat.st_mode]

            plan = dict(root=str(self.folder), ageHours=72, rootIdentity=identity(self.folder),
                        shards={"ab": identity(self.file.parent)}, totalBytes=5, records=[{"path": "ab/sample"}])
            path = Path(flags[-1])
            pin = cache.digest(plan)
            cache.wizard.write_json(path, dict(plan, fingerprint=pin))
            return json.dumps(dict(outputPlan=str(path), fingerprint=pin, status="PASS",
                                   recordCount=1, totalBytes=5)).encode()
        row = dict(id="record", name="record", fingerprint=self.pin, manifestDigest="sha256:" + self.pin,
                   size="4kB", state="OBSOLETE")
        rows = [row] if self.remaining else []
        return json.dumps(dict(mode="audit", status="PASS", records=rows, images=rows + [{"id": "used", "state": "KEEP"}],
                               archives=rows, allRecordIDs=[r["id"] for r in rows])).encode()

    def test_exact_pins_and_reread(self):
        for step, expected in (("build", ["--builder", "default", "--minimum-age-hours", "4", "--targetid",
                                          "record", "--expected-fingerprint", self.pin]),
                               ("host", ["--target", "record"]), ("oci", ["--target", "record@sha256:" + self.pin])):
            self.fields["step"] = cache.STEPS[step]
            self.remaining = True
            self.assertEqual(cache.execute("list", self.fields), [("record", "4kB")])
            review = cache.execute("review", self.fields)
            cache.execute("apply", self.fields, review)
            self.assertEqual(self.actions[-1], expected)
            self.assertIn("отсутствуют", cache.execute("readback", self.fields))

    def test_drift_occupied_and_denied_before_effect(self):
        review = cache.execute("review", self.fields)
        self.pin = "2" * 64
        with self.assertRaises(cache.wizard.Rejected):
            cache.execute("apply", self.fields, review)
        with self.assertRaises(cache.wizard.Rejected):
            cache.execute("review", dict(self.fields, step=cache.STEPS["host"], selected=["used"]))
        with patch.object(cache, "invoke", side_effect=PermissionError()):
            with self.assertRaises(PermissionError):
                cache.execute("review", self.fields)
        self.assertFalse(self.actions)

    def test_unknown_does_not_allow_blind_retry(self):
        review = cache.execute("review", self.fields)
        self.lost = True
        with self.assertRaises(TimeoutError):
            cache.execute("apply", self.fields, review)
        with self.assertRaises(cache.wizard.Rejected):
            cache.execute("apply", self.fields, review)
        self.assertIn("Сохранилось", cache.execute("readback", self.fields))
        self.assertEqual(len(self.actions), 1)

    def test_reuses_exact_file_plan_and_verifies_absence(self):
        for step in cache.FILES:
            self.file.touch()
            self.fields["step"] = cache.STEPS[step]
            review = cache.execute("review", self.fields)
            cache.execute("apply", self.fields, review)
            self.assertIn("--expected-fingerprint", self.actions[-1])
            self.assertEqual("--apply" in self.actions[-1], step == "material")
            self.assertIn("отсутствуют", cache.execute("readback", self.fields))

    def test_file_replacement_rejected_and_idle_limited(self):
        self.fields["step"] = cache.STEPS["go"]
        review = cache.execute("review", self.fields)
        next(self.folder.glob("*.cache-plan.json")).write_text('{"fingerprint":"unknown"}')
        with self.assertRaises(cache.wizard.Rejected):
            cache.execute("apply", self.fields, review)
        with self.assertRaises(cache.wizard.Rejected):
            cache.execute("review", dict(self.fields, goage="Без ограничения"))
        self.assertFalse(self.actions)
