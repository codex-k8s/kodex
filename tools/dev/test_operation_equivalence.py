"""Запуск парных тестов в изоляции и сбор фактических результатов по профилям #2531."""

import argparse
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


def coverage(index, result, revision):
    """Общий тест учитывается один раз, даже если его результат нужен нескольким профилям."""
    profiles = outcomes(index, result.passed, result.failed)
    methods = {}
    for key, profile in profiles.items():
        for case in profile["tests"]:
            state = "FAIL" if case in result.failed else "PASS" if case in result.passed else "NOT RUN"
            methods.setdefault(case, {"state": state, "profiles": []})["profiles"].append(key)
    return {
        "revision": revision, "cases": result.testsRun,
        "totals": Counter(row["state"] for row in profiles.values()), "profiles": profiles,
        "methodTotals": Counter(row["state"] for row in methods.values()), "methods": methods,
    }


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


def groups(index):
    modules = {}
    for _, _, cases in index.values():
        for case in cases:
            module = case.split(".")[0]
            key = module.removeprefix("test_portable_").removesuffix("_equivalence")
            modules.setdefault(key, set()).add(case)
    return modules


def main():
    index = comparison_index()
    modules = groups(index)
    parser = argparse.ArgumentParser(description="Compare desktop and CLI operations in disposable fixtures")
    parser.add_argument("--group", choices=sorted(modules), help="Run one comparison group")
    group = parser.parse_args().group
    if not os.environ.get("DISPLAY"):
        raise SystemExit("Xvfb required")
    expected = modules[group] if group else set().union(*modules.values())
    revision = subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=ROOT, timeout=10).decode().strip()
    pattern = f"test_portable_{group or '*'}_equivalence.py"
    suite = unittest.defaultTestLoader.discover(str(ROOT / "tools/install"), pattern=pattern)
    actual = list(identifiers(suite))
    if sorted(expected) != sorted(actual):
        raise SystemExit(f"Comparison tests differ from inventory: {sorted(expected ^ set(actual))}")
    result = unittest.TextTestRunner(resultclass=Results, verbosity=2).run(suite)
    print(json.dumps(coverage(index, result, revision), ensure_ascii=False))
    return 0 if result.wasSuccessful() and result.passed == expected else 1


if __name__ == "__main__":
    sys.exit(main())
