"""Проверка учёта новых режимов в консольных точках входа."""

import unittest
from operation_inventory import surface


class InventoryTest(unittest.TestCase):
    def test_python_modes(self):
        modes, flags = surface("driver.py", """
for mode in ('plan', 'approve'):
    child = sub.add_parser(mode)
    child.add_argument('--profile', choices=('local','cloud'))
sub.add_parser('recover')
""")
        self.assertEqual(modes, ["approve", "cloud", "local", "plan", "recover"])
        self.assertEqual(flags, ["--profile"])

    def test_commands_in_helpers(self):
        modes, flags = surface("main.go", """
const restoreCommand = "restore-db"
    commandAbort command = "abort"
    case "check", "status", restoreCommand:
    flags.String("plan", "", "")
""")
        self.assertEqual(modes, ["abort", "check", "restore-db", "status"])
        self.assertEqual(flags, ["-plan"])

    def test_script(self):
        modes, flags = surface("install.sh", 'case "$mode" in plan|apply|resume) run --checked ;; esac')
        self.assertEqual(modes, ["apply", "plan", "resume"])
        self.assertEqual(flags, ["--checked"])
        self.assertEqual(surface("cli.mjs", 'if (action === "rollback") run("--target")'),
                         (["rollback"], ["--target"]))

    def test_desktop_actions_declared_by_separate_panels(self):
        for name in ("portable_availability", "provider_catalog_service"):
            self.assertEqual(surface(f"tools/install/{name}.py", 'ACTIONS = {"inspect": "Проверка", "apply": "Применить"}'),
                             (["apply", "inspect"], []))

    def test_independent_operator_actions(self):
        source = 'ACTIONS = {"copies-start": "Начать"}\nREADINESS = {"readiness-stop": "Остановить"}'
        self.assertEqual(surface("tools/install/maintenance_backup_service.py", source)[0],
                         ["copies-start", "readiness-stop"])

    def test_release_phase_lists_and_adjacent_literals(self):
        modes, flags = surface("release.mjs", """
const phase=args.shift();
requireValue(['plan', 'apply',
  'readback'].includes(phase) && options['--plan'], 'invalid');
if (options['--action']==='restore') run('utf8', 'true');
if (args[0] !== "resume") fail('unknown');
""")
        self.assertEqual(modes, ["apply", "plan", "readback", "restore", "resume"])
        self.assertEqual(flags, ["--action", "--plan"])

    def test_policy_substeps(self):
        modes, _ = surface("tools/install/portable_policy.py", """
ACTIONS = {"policy-plan": "План"}
PROFILES = {}
STEPS = {"close": "Закрыть", "isolate": "Изолировать", "project": "Сменить"}
""")
        self.assertEqual(modes, ["close", "isolate", "policy-plan", "project"])

    def test_build_wrappers(self):
        make = "A := x\n.PHONY: run\nrun check: tools\n\t@node cli.mjs --verify\n"
        self.assertEqual(surface("Makefile", make), (["check", "run"], ["--verify"]))
        package = '{"name": "tool", "scripts": {"test:all": "node task --quiet"}, "extra": "--ignored"}'
        self.assertEqual(surface("frontend/package.json", package), (["test:all"], ["--quiet"]))

    def test_policy_profiles(self):
        source = 'ACTIONS = {"policy-plan": "План"}\nSTEPS = {}\nPROFILES = {"INSTALLATION_BACKUP_127_128": "127 → 128"}'
        self.assertEqual(surface("tools/install/portable_policy.py", source)[0],
                         ["INSTALLATION_BACKUP_127_128", "policy-plan"])
