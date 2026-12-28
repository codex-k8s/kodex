"""Запуск парных тестов в изоляции и сбор фактических результатов по профилям #2531."""

from collections import Counter
import json
import os
import subprocess
import sys
import unittest

from operation_inventory import INTERNAL, ROOT, comparison_index


def outcomes(index, passed, failed):
    profiles = {}
    for key, (level, scope, cases) in index.items():
        state = "N/A" if level == INTERNAL else "NOT RUN"
        if failed.intersection(cases):
            state = "FAIL"
        elif cases and passed.issuperset(cases):
            state = "PASS"
        profiles[key] = {"state": state, "level": level, "scope": scope, "tests": cases}
    return profiles


class Results(unittest.TextTestResult):
    def __init__(self, *args, **kwargs):
        super().__init__(*args, **kwargs)
        self.passed = set()
        self.failed = set()

    def addSuccess(self, test):
        super().addSuccess(test)
        self.passed.add(test.id())

    def addFailure(self, test, err):
        super().addFailure(test, err)
        self.failed.add(test.id())

    def addError(self, test, err):
        super().addError(test, err)
        self.failed.add(test.id())

    def addSubTest(self, test, subtest, err):
        super().addSubTest(test, subtest, err)
        if err is not None:
            self.failed.add(test.id())


def identifiers(suite):
    for item in suite:
        if isinstance(item, unittest.TestSuite):
            yield from identifiers(item)
        else:
            yield item.id()


def main():
    if not os.environ.get("DISPLAY"):
        raise SystemExit("Xvfb required")
    index = comparison_index()
    expected = {name for _, _, cases in index.values() for name in cases}
    revision = subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=ROOT, timeout=10).decode().strip()
    suite = unittest.defaultTestLoader.discover(str(ROOT / "tools/install"), pattern="test_portable_*_equivalence.py")
    actual = list(identifiers(suite))
    if sorted(expected) != sorted(actual):
        raise SystemExit(f"Comparison tests differ from inventory: {sorted(expected ^ set(actual))}")
    result = unittest.TextTestRunner(resultclass=Results, verbosity=2).run(suite)
    profiles = outcomes(index, result.passed, result.failed)
    print(json.dumps({"revision": revision, "cases": result.testsRun,
                      "totals": Counter(row["state"] for row in profiles.values()), "profiles": profiles},
                     ensure_ascii=False))
    return 0 if result.wasSuccessful() and result.passed == expected else 1


if __name__ == "__main__":
    sys.exit(main())
