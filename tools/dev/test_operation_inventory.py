"""Проверка учёта новых режимов в консольных точках входа."""

from collections import Counter
import re
from types import SimpleNamespace
import unittest
from unittest.mock import patch

from operation_inventory import (
    AUTHORITY, BACKUP, CONTROL, MAIL, MODE_PROFILES, PORTABLE, PROFILES, REPORT, RESTORE_OPERATOR, ROOT, UPDATE,
    INTERNAL, PREFLIGHT, RESULT, UNPAIRED, comparison_index, group_modes, inventory, profile, report, scan, surface,
)


class InventoryTest(unittest.TestCase):
    def test_comparison_index_distinguishes_static_steps_from_real_gui_pairs(self):
        index = comparison_index()
        self.assertEqual(set(index), set(PROFILES))
        self.assertEqual([name for name, (level, _, _) in index.items() if level == UNPAIRED], [],
                         "Для самостоятельного профиля нужна парная проверка CLI и интерфейса")
        for name in ("состав установки", "поставка Actions", "GitHub и ARC", "материалы", "панели", "вход и сертификаты", "установка служб",
                     "подготовка хоста", "сборка образа", "продолжение", "восстановление установки"):
            self.assertEqual(index[name][0], RESULT, name)
        self.assertEqual(index["архив сессии"][0], INTERNAL)
        self.assertEqual(index["ключ SSH"][0], RESULT)
        tested = set()
        for level, scope, cases in index.values():
            self.assertIn(level, (UNPAIRED, INTERNAL, RESULT, PREFLIGHT))
            self.assertEqual(bool(scope and cases), level in (RESULT, PREFLIGHT))
            for case in cases:
                module, suite, method = case.split(".")
                self.assertRegex(method, r"^test_[a-z0-9_]+$")
                source = ROOT / "tools/install" / (module + ".py")
                self.assertIn("class " + suite + "(", source.read_text())
                tested.add(source)
        self.assertEqual(tested, set((ROOT / "tools/install").glob("test_portable_*_equivalence.py")))

    def test_dynamic_index_requires_every_case_and_propagates_shared_failure(self):
        from test_operation_equivalence import outcomes
        index = comparison_index()
        cases = set(index["состав установки"][2])
        shared = set(index["материалы"][2])
        self.assertTrue(shared < cases)
        self.assertEqual(index["миграция с резервом"][0], RESULT)
        self.assertTrue(cases.isdisjoint(index["миграция с резервом"][2]))
        rows = outcomes(index, cases - shared, set())
        self.assertEqual(rows["состав установки"]["state"], "NOT RUN")
        self.assertEqual(rows["материалы"]["state"], "NOT RUN")
        self.assertEqual(rows["вход и сертификаты"]["state"], "PASS")
        self.assertEqual(rows["архив сессии"]["state"], "N/A")
        rows = outcomes(index, cases - shared, shared)
        self.assertEqual(rows["состав установки"]["state"], "FAIL")
        self.assertEqual(rows["материалы"]["state"], "FAIL")

    def test_method_coverage_propagates_every_missing_or_failed_case_once(self):
        from test_operation_equivalence import coverage, groups
        index = comparison_index()
        owners = {}
        internal = set()
        for profile, (level, _, cases) in index.items():
            if level == INTERNAL:
                internal.add(profile)
            for case in cases:
                owners.setdefault(case, set()).add(profile)
        self.assertTrue(any(len(keys) > 1 for keys in owners.values()))
        self.assertEqual(Counter(case for group in groups(index).values() for case in group),
                         Counter(owners.keys()))
        # При поочерёдном пропуске и сбое каждого метода меняются только
        # связанные с ним профили. Пропущенный метод не считается успешным.
        for case, affected in owners.items():
            for state in ("NOT RUN", "FAIL"):
                with self.subTest(case=case, state=state):
                    failed = {case} if state == "FAIL" else set()
                    result = SimpleNamespace(passed=owners.keys() - {case}, failed=failed, testsRun=len(owners))
                    report = coverage(index, result, "fixture")
                    self.assertEqual(report["cases"], len(owners))
                    self.assertEqual(report["methodTotals"], {"PASS": len(owners) - 1, state: 1})
                    self.assertEqual(report["methods"][case], {"state": state, "profiles": sorted(affected)})
                    expected = {key: ("N/A" if key in internal else state if key in affected else "PASS")
                                for key in index}
                    self.assertEqual({key: row["state"] for key, row in report["profiles"].items()}, expected)
                    self.assertEqual(report["totals"], Counter(expected.values()))

    def test_selected_group_accounts_for_only_the_profiles_run(self):
        from test_operation_equivalence import groups, outcomes
        index = comparison_index()
        subset = groups(index)["tunnel"]
        rows = outcomes(index, subset, set())
        self.assertEqual({name for name, row in rows.items() if row["state"] == "PASS"},
                         {"вход клиента", "профиль туннеля", "локальный туннель"})
        self.assertEqual(rows["файл Kubernetes"]["state"], "NOT RUN")
        self.assertEqual(rows["архив сессии"]["state"], "N/A")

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
        for name in ("portable_availability", "provider_catalog_service", "portable_restore_targets"):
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

    def test_go_selector_and_bound_flags(self):
        modes, declared, other = scan("main.go", """
options := flag.NewFlagSet("secret-draft-keys", flag.ContinueOnError)
switch args[0] {
case "generate", "check":
    options.StringVar(&file, "output-file", "", "")
    options.Int64Var(&revision, "expected-revision", 0, "")
    options.Bool("confirm", false, "")
    options.Var(&custom, "custom-input", "")
    return run("git", "--porcelain")
}
switch failureClass(err) {
case "dns_temporary", "timeout":
    return errors.New("unavailable")
}
""")
        self.assertEqual(modes, ["check", "generate"])
        self.assertEqual(declared, ["-confirm", "-custom-input", "-expected-revision", "-output-file"])
        self.assertEqual(other, ["--porcelain"])

    def test_go_compound_dispatch_and_argument_validation(self):
        modes, declared, other = scan("main.go", """
if len(args)==2 && args[0]=="broker" && args[1]=="bootstrap" { return setup() }
if *mode != "apply" && strings.Contains(context,"prod") { return fail("invalid") }
if arguments[1] != "--proof-file" { return fail("rejected") }
""")
        self.assertEqual(modes, ["apply", "broker bootstrap"])
        self.assertEqual(declared, ["--proof-file"])
        self.assertEqual(other, [])

    def test_python_selectors_and_child_arguments(self):
        modes, declared, other = scan("tools/commands.py", """
PHASES = ("read", "restart")
for name in PHASES:
    child = sub.add_parser(name)
    child.add_argument("-p", "--plan")
    for flag in ('--context', '--receipt'):
        child.add_argument(flag)
if args.mode == "restart":
    run('helper', '--internal', 'utf8')
""")
        self.assertEqual(modes, ["read", "restart"])
        self.assertEqual(declared, ["--context", "--plan", "--receipt", "-p"])
        self.assertEqual(other, ["--internal"])

    def test_javascript_list_set_and_switch(self):
        modes, declared, other = scan("release.mjs", """
const late = ['verify', 'resume'];
const commands = new Set(['apply', ...late]);
const allowed = new Set(['--context', ...(command === 'resume' ? ['--pin'] : [])]);
if (!commands.has(command)) fail('invalid');
switch (args[0]) { case 'stop': break; case 'open': break; }
switch (state) { case 'unknown': break; }
run('--child');
""")
        self.assertEqual(modes, ["apply", "open", "resume", "stop", "verify"])
        self.assertEqual(declared, ["--context", "--pin"])
        self.assertEqual(other, ["--child"])

    def test_shell_groups_do_not_include_auxiliary_cases(self):
        modes, declared, other = scan("run.sh", """
case "$1" in --mode) shift 2 ;; --stage) shift 2 ;; esac
case "$mode" in apply|verify) run --child ;; esac
case "$stage" in data|network) step ;; esac
case "$result" in changed|unchanged) log ;; esac
""")
        self.assertEqual(modes, ["apply", "data", "network", "verify"])
        self.assertEqual(declared, ["--mode", "--stage"])
        self.assertEqual(other, ["--child"])

    def test_dispatcher_scope_does_not_conflate_internal_states(self):
        self.assertEqual(surface("cli.go", """
switch command {
case "plan",
     "apply":
    return nil
}
""")[0], ["apply", "plan"])
        self.assertEqual(surface("deploy.mjs", """
const mode=args.shift();
if (!["plan", "apply"].includes(mode)) fail("invalid");
const phase = isCurrent ? 'after' : 'before';
if (phase === 'before') read();
""")[0], ["apply", "plan"])
        self.assertEqual(surface("dev.sh", """
command_name=${1:-}
case "$command_name" in up|down) ;; esac
for stage in data network; do
    if [[ "$stage" == data ]]; then verify; fi
done
""")[0], ["down", "up"])

    def test_explicit_mappings_reject_unknown_and_removed_modes(self):
        for path, groups in MODE_PROFILES.items():
            modes = [name for names in groups.values() for name in names]
            with self.subTest(path=path):
                self.assertEqual(len(modes), len(set(modes)))
                with self.assertRaisesRegex(ValueError, "review command mapping"):
                    group_modes(path, [*modes, "new-action"])
                with self.assertRaisesRegex(ValueError, "review command mapping"):
                    group_modes(path, modes[1:])
        for path in ("tools/release/new.mjs", "tools/install/new.py", "infra/new.sh", "tools/dev/new.py", "services/internal/new/cmd/cli/main.go"):
            with self.subTest(path=path), self.assertRaises(ValueError):
                profile(path)

    def test_report_exposes_drift_in_commands_and_options(self):
        def render(modes, flags):
            row = ("tools/dev/example.sh", "стенд", modes, flags, [])
            with patch("operation_inventory.inventory", return_value=[row]):
                return report()
        before = render(["read"], ["--plan"])
        self.assertNotEqual(before, render(["read", "apply"], ["--plan"]))
        self.assertNotEqual(before, render(["read"], ["--plan", "--target"]))


class RepositoryInventoryTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.rows = list(inventory())
        cls.entries = {(path, mode): key for path, key, modes, _, _ in cls.rows for mode in modes}
        cls.flags = {path: set(declared) for path, _, _, declared, _ in cls.rows}
        cls.paths = {path: key for path, key, _, _, _ in cls.rows}

    def test_every_profile_has_sources_and_verification(self):
        self.assertEqual(set(PROFILES), {key for _, key, _, _, _ in self.rows})
        for key, fields in PROFILES.items():
            self.assertEqual(len(fields), 6, key)
            self.assertTrue(all(fields), key)
        for path, key, _, flags, other in self.rows:
            self.assertTrue((ROOT / path).is_file(), path)
            self.assertFalse(set(flags).intersection(other), path)
            self.assertIn(key, PROFILES)
        with patch("operation_inventory.inventory", return_value=self.rows):
            self.assertEqual(report(), REPORT.read_text(), "Review the CLI inventory and regenerate it")

    def test_availability_matrix_covers_every_profile(self):
        matrix = REPORT.with_name("api-release-drain-1229.md").read_text()
        rows = matrix.split("### Выпуск, обновление и первая установка", 1)[1].split(
            "### Дополнительные триггеры", 1)[0]
        sources = {key: set() for key in PROFILES}
        for path, key, *_ in self.rows:
            sources[key].add((ROOT / path).resolve())
        covered = set()
        matched = set()
        for row in rows.splitlines():
            if not row.startswith("| `"):
                continue
            fields = [cell.strip() for cell in re.split(r"(?<!\\)\|", row)[1:-1]]
            self.assertEqual(len(fields), 5, row[:140])
            self.assertTrue(all(fields), row[:140])
            profiles = set(re.findall(r"`([^`]+)`", fields[0]))
            covered.update(profiles)
            for link in re.findall(r"\]\(([^)]+)\)", fields[1]):
                if not link.startswith(("https://", "#")):
                    path = (REPORT.parent / link.split("#")[0]).resolve()
                    self.assertTrue(path.is_file(), link)
                    matched.update(key for key in profiles if path in sources.get(key, set()))
        self.assertEqual(set(PROFILES), covered)
        self.assertEqual(covered, matched, "Profile has no link to its own entry point")

    def test_report_links_and_columns(self):
        document = REPORT.read_text()
        for link in re.findall(r"\]\(([^)]+)\)", document):
            if not link.startswith(("https://", "#")):
                self.assertTrue((REPORT.parent / link).is_file(), link)
        profiles, entries = document.split("## Точки входа и обёртки")
        for table, separators in ((profiles, 9), (entries, 6)):
            for row in table.splitlines():
                if row.startswith("|"):
                    self.assertEqual(len(re.findall(r"(?<!\\)\|", row)), separators, row[:140])

    def test_service_go_dispatchers(self):
        self.assertEqual(self.entries[CONTROL, "broker bootstrap"], "потоки")
        self.assertEqual(self.entries[CONTROL, "up"], "миграция")
        self.assertEqual(self.entries[CONTROL, "up-personal-integrations"], "миграция профиля")
        self.assertEqual(self.entries[CONTROL, "up-workspace-backup-compatible"], "миграция с резервом")
        self.assertEqual(self.entries[CONTROL, "restore-workspace-backup-acl"], "ремонт прав копии")
        self.assertEqual(self.entries[MAIL, "status"], "проверка БД")
        self.assertEqual(self.entries[RESTORE_OPERATOR, "prepare"], "начало восстановления доверия")
        self.assertEqual(self.entries[RESTORE_OPERATOR, "complete"], "завершение восстановления доверия")
        for stage in ("prepare", "complete"):
            profile = self.entries[RESTORE_OPERATOR, stage]
            self.assertEqual(self.entries["tools/install/portable_authority_restore.py", stage], profile)
            self.assertEqual(self.entries[RESTORE_OPERATOR, stage + "-reviewed"], profile)
        self.assertEqual(self.entries[RESTORE_OPERATOR, "inspect-manifest"], "начало восстановления доверия")
        self.assertEqual(self.entries[AUTHORITY, "freshness-activate"], "активация доверия")
        self.assertEqual(self.entries[AUTHORITY, "rotation-abort"], "прерывание ротации")
        self.assertEqual(self.entries[AUTHORITY, "legacy-provenance-repair"], "происхождение")
        self.assertTrue({"--expected-version", "--intent-id", "--source-digest-sha256"} <= self.flags[AUTHORITY])
        draft = "services/internal/secret-broker/cmd/secret-draft-keys/main.go"
        self.assertEqual(self.entries[draft, "rotate"], "смена ключей")
        self.assertTrue({"-expected-revision", "-input-file", "-output-file"} <= self.flags[draft])
        runtime = "services/internal/control-plane/cmd/runtime-secret-maintenance/main.go"
        self.assertEqual({name for path, name in self.entries if path == runtime}, {"apply", "plan", "reset"})
        self.assertNotIn("--porcelain", self.flags[runtime])

    def test_release_download_desktop_and_cli_share_only_acquisition(self):
        source = "tools/install/portable_release_acquisition.py"
        acquire = self.entries[UPDATE, "acquire"]
        self.assertEqual(acquire, "получение выпуска")
        self.assertEqual(self.entries[UPDATE, "review"], acquire)
        self.assertEqual(self.entries["install.sh", "--signed-release"], acquire)
        for action in ("release-review", "release-save", "release-readback"):
            self.assertEqual(self.entries[source, action], acquire)
        for action in ("stage", "verify-stage"):
            self.assertEqual(self.entries[source, "release-stage"], self.entries[UPDATE, action])
        for action in ("prepare", "stage", "verify-stage"):
            self.assertNotEqual(self.entries[UPDATE, action], acquire)
        self.assertNotEqual(self.entries[PORTABLE, "upgrade"], acquire)
        with self.assertRaises(ValueError):
            group_modes(source, [*MODE_PROFILES[source][acquire], "release-upgrade"])

    def test_remote_backup_is_not_the_local_copy_action(self):
        self.assertEqual(sum(path == BACKUP for path, _ in self.entries), 21)
        for name in ("backup", "retain", "restore-drill"):
            command = name + "-reviewed"
            self.assertEqual(self.entries[BACKUP, name], self.entries[BACKUP, command])
            self.assertEqual(self.entries[BACKUP, command], self.entries["tools/install/portable_backup_run.py", command])
        self.assertEqual(self.paths["tools/install/portable_restore_authority.py"], self.entries[BACKUP, "restore-drill-reviewed"])
        self.assertEqual(self.entries[BACKUP, "serve"], "фоновый резерв")
        self.assertEqual(self.entries[BACKUP, "backup"], "резерв по запросу")
        self.assertEqual(self.entries[BACKUP, "inspect-verification"], "чтение резерва")
        self.assertEqual(self.entries[BACKUP, "verify"], "сверка резерва")
        self.assertEqual(self.entries[BACKUP, "fingerprint-targets"], "отпечаток целей")
        for action in ("targets-check", "targets-save", "targets-readback"):
            self.assertEqual(self.entries["tools/install/portable_restore_targets.py", action], "отпечаток целей")
        self.assertEqual(self.entries[BACKUP, "preflight-restore"], "готовность восстановления")
        for command in ("inspect-candidate", "verify-reviewed", "preflight-restore", "inspect-restore-targets", "inspect-restore-cleanup", "cleanup-restore-drill"):
            self.assertEqual(self.entries["tools/install/portable_backup_catalog.py", command],
                             self.entries[BACKUP, command])
        self.assertEqual(self.entries[BACKUP, "restore-drill"], "пробное восстановление")
        self.assertEqual(self.entries[BACKUP, "cleanup-restore-drill"], "очистка пробы")
        self.assertEqual(self.paths["tools/install/portable_rehearsal.py"], "копия базы")
        self.assertEqual(self.paths["tools/dev/restore-image-admission-script.mjs"], "диагностика стенда")
        self.assertEqual(self.paths["tools/release/pin-backup-controller-release.sh"], "сборка выпуска")
        self.assertEqual(self.paths["tools/release/generate-workspace-backup-compatibility.py"], "доказательства схемы")

    def test_wrappers_and_installation(self):
        self.assertEqual(self.entries["install.sh", "--signed-release"], self.entries[UPDATE, "acquire"])
        self.assertTrue({"--tag", "--public-key", "--state-dir", "--candidate-lock-sha256"} <= self.flags[UPDATE])
        self.assertNotIn("--profile", self.flags[UPDATE])
        self.assertEqual(self.entries[PORTABLE, "upgrade"], "обновление установки")
        self.assertEqual(self.entries[PORTABLE, "resume-authority-published"], "продолжение")
        self.assertEqual(self.entries[PORTABLE, "resume-authority-bootstrap"], "продолжение")
        self.assertEqual(self.entries[PORTABLE, "resume-workloads"], "восстановление установки")
        self.assertNotIn((PORTABLE, "prepare-preflight"), self.entries)
        self.assertIn("--resume-check-only", self.flags[PORTABLE])
        self.assertIn("--bootstrap-completion-receipt", self.flags["tools/install/bootstrap_upgrade.py"])
        self.assertEqual(self.entries["tools/install/deployment_profile.py", "render"], "профиль установки")
        self.assertEqual(self.paths["tools/install/maintenance_channel.py"], "канал")
        self.assertEqual(self.entries["tools/release/component-api-maintenance.mjs", "cancel"], "отмена остановки")
        self.assertEqual(self.entries["tools/release/authority-rotation-transition.mjs", "abort"], "прерывание ротации")
        self.assertEqual(self.entries[UPDATE, "verify"], "проверка выпуска в браузере")
        self.assertNotEqual(self.entries[UPDATE, "verify"], self.entries[UPDATE, "verify-stage"])
        self.assertIn(("dev.sh", "full-e2e"), self.entries)
        self.assertIn(("tools/dev/deploy-local.sh", "runtime-rbac"), self.entries)

    def test_graphical_release_discovery_preserves_official_source(self):
        for mode in ("discover", "poll", "record", "status"):
            self.assertEqual(self.entries["tools/install/portable_release_discovery.py", mode], self.entries[UPDATE, mode])
        self.assertIn("ReleaseTagPicker", PROFILES[self.entries[UPDATE, "select"]][3])

    def test_component_checkboxes_cover_installer_dependencies_and_separate_host_reset(self):
        desk = "tools/install/portable_components.py"
        self.assertIn("--check-configuration", self.flags["install.sh"])
        for mode in MODE_PROFILES["install.sh"]["состав установки"]:
            self.assertIn((desk, mode), self.entries)
        self.assertEqual(self.entries[desk, "reset-apply"], "сброс хоста")
        self.assertNotEqual(self.entries[desk, "host"], self.entries[desk, "reset-apply"])

    def test_release_steps_are_bound_to_actual_executor_profiles(self):
        desk = "tools/install/portable_release_steps.py"
        tools = {mode for path, mode in self.entries if path == desk} - {"plan", "apply", "status"}
        self.assertEqual(len(tools), 19)
        for tool in tools:
            path = "tools/" + ("deploy" if tool == "artifact-scanner-release" else "release") + "/" + tool + ".mjs"
            group = self.entries[desk, tool]
            self.assertEqual({name for entry, name, *_ in self.rows if entry == path}, {group})
            self.assertIn("Пошаговое обновление", PROFILES[group][2])

    def test_authority_desktop_scopes_match_job_and_cli(self):
        desk = "tools/install/portable_authority.py"
        for mode in ("freshness-status", "freshness-watch", "freshness-activate", "rotation-watch"):
            self.assertEqual(self.entries[desk, mode], self.entries[AUTHORITY, mode])
        self.assertEqual(self.entries[desk, "abort"], self.entries[AUTHORITY, "rotation-abort"])
        self.assertEqual(self.entries[desk, "repair"], self.entries[AUTHORITY, "legacy-provenance-repair"])
        for mode in ("outage", "readers", "watcher"):
            self.assertIn("Состояние и восстановление доверия", PROFILES[self.entries[desk, mode]][2])

    def test_migration_desktop_profiles_reach_native_dispatchers(self):
        desk = "tools/install/portable_maintenance.py"
        command = "tools/release/control-plane-migration.mjs"
        for mode in MODE_PROFILES[command]["управление миграцией"]:
            self.assertEqual(self.entries[desk, mode], self.entries[command, mode])
        for mode in MODE_PROFILES[command]["ремонт миграции"]:
            self.assertEqual(self.entries[desk, mode.split("-", 1)[1]], self.entries[command, mode])
        self.assertEqual(self.entries[desk, "personal-integrations"], self.entries[CONTROL, "up-personal-integrations"])
        self.assertEqual(self.entries[desk, "workspace-backup"], self.entries[CONTROL, "up-workspace-backup-compatible"])
        self.assertEqual(self.entries[desk, "api-cancel"], self.entries["tools/release/component-api-maintenance.mjs", "cancel"])
        self.assertEqual(self.entries[desk, "cancel-stop"], self.entries["tools/release/backup-controller-maintenance-cli.mjs", "cancel-stop"])

    def test_operator_diagnostics_share_their_cli_profiles(self):
        for panel, mode, cli in (("session_watch", "watch", "watch-session-archive.mjs"),
                                 ("image_evidence", "verify", "read-image-vulnerabilities.py")):
            key = self.entries[f"tools/install/portable_{panel}.py", mode]
            self.assertEqual(key, self.paths[f"tools/diagnostics/{cli}"])
            self.assertIn("Мастер → Доступность", PROFILES[key][2])

    def test_teleport_access_is_distinct_from_disposable_cluster_start(self):
        desk = "tools/install/portable_teleport.py"
        self.assertEqual(self.entries[desk, "route"], self.entries["tools/dev/remote-dev.sh", "teleport"])
        self.assertNotEqual(self.entries[desk, "route"], self.entries["tools/dev/remote-dev.sh", "up"])
        self.assertEqual(self.entries[desk, "resume"], self.paths["infra/teleport/host-checkpoint.sh"])
        for mode in ("inventory", "preflight", "apply", "readback"):
            self.assertEqual(self.entries[desk, "route"], self.entries["infra/teleport/bootstrap.sh", mode])
        for step, path in (("host", "infra/teleport/bootstrap-host.sh"), ("route", "infra/teleport/bootstrap.sh"),
                           ("client", "tools/dev/install-tsh-client.sh")):
            self.assertEqual(self.entries[desk, step], self.paths[path])

    def test_network_and_runner_panels_use_exact_operation_profiles(self):
        for panel, step, tool in (("ssh", "install", "tools/ssh-compose/bootstrap.py"),
                                  ("api_access", "policy", "tools/deploy/kubernetes-api-egress.sh"),
                                  ("public_edge", "rollback", "infra/public-ingress/edge-release.mjs"),
                                  ("runner_delivery", "policy", "tools/release/runner-policy-transition.mjs"),
                                  ("runner_delivery", "pause", "tools/release/image-admission-quiesce.mjs")):
            self.assertEqual(self.entries[f"tools/install/portable_{panel}.py", step], self.paths[tool])

    def test_change_delivery_and_upgrade_are_executable_subprofiles(self):
        desk = "tools/install/portable_change_delivery.py"
        for key, name in (("frontend", "frontend-dependency-transition"), ("registry", "stable-image-publication"),
                          ("components", "component-publication"), ("telegram", "telegram-resource-create"),
                          ("port", "telegram-port-repair"), ("egress", "telegram-egress-revision-candidate")):
            self.assertEqual(self.entries[desk, key], self.paths[f"tools/release/{name}.mjs"])
        upgrade = "tools/install/portable_upgrade_delivery.py"
        self.assertEqual(self.entries[upgrade, "resume"], self.entries[PORTABLE, "resume-workloads"])
        self.assertEqual(self.entries[upgrade, "observe"], self.entries[PORTABLE, "upgrade"])
        self.assertEqual(self.entries[upgrade, "capture"], self.entries[UPDATE, "verify-stage"])
        self.assertEqual(self.entries["tools/install/portable_local_transition.py", "proxy"],
                         self.paths["tools/dev/reconcile-local-proxy-session-store.mjs"])

    def test_installer_cleanup_caps_scope_and_distinguishes_developer_only_tools(self):
        for name in ("inventory", "cleanup", "apply", "images"):
            self.assertEqual(self.entries["tools/install/portable_cleanup.py", "storage"],
                             self.paths[f"tools/dev/installation_{name}.py"])
        for desk, step, name in (("local", "build", "local-build-cache"), ("node", "export", "node-runner-cache")):
            self.assertEqual(self.entries[f"tools/install/portable_{desk}_cache.py", step], self.paths[f"tools/dev/{name}.py"])
        for name in ("сборка", "стенд"):
            self.assertEqual(PROFILES[name][2], "Разработка и CI")

    def test_trust_delivery_and_local_secret_have_separate_roles(self):
        desk = "tools/install/portable_trust_delivery.py"
        for mode, name in (("schema", "authority-distribute-status-migration"), ("image", "authority-publisher-image"),
                           ("source", "authority-rotation-source-delivery"), ("sidecar", "authority-sidecar-rollout"),
                           ("migration", "artifact-retention-issuer-migration"), ("assets", "artifact-retention-issuer-assets"),
                           ("material", "artifact-retention-issuer-material")):
            self.assertEqual(self.entries[desk, mode], self.paths[f"tools/release/{name}.mjs"])
        for mode in ("orphan", "reset"):
            self.assertEqual(self.entries["tools/install/portable_local_secret.py", mode],
                             self.paths["tools/dev/runtime-secret-maintenance.sh"])

    def test_catalog_recovery_binds_both_paths_to_the_existing_migration(self):
        desk = "tools/install/portable_maintenance.py"
        cli = "tools/release/control-plane-migration.mjs"
        flag = "--artifact-grant-catalog-recovery-sha"
        mode = "apply-artifact-grant-catalog"
        self.assertIn(flag, surface(cli, (ROOT / cli).read_text())[1])
        self.assertIn(flag, scan(desk, (ROOT / desk).read_text())[2])
        self.assertEqual(self.entries[desk, "artifact-grant-catalog"], self.entries[cli, mode])

    def test_database_panel_covers_all_migration_identities_and_the_reviewed_acl(self):
        desk = "tools/install/portable_database.py"
        self.assertEqual(self.entries[desk, "check"], self.entries[CONTROL, "check"])
        for name, path in (("control-plane", CONTROL), ("email-bridge", MAIL), ("internal-rpc-authority", AUTHORITY)):
            self.assertEqual(self.entries[desk, name], self.entries[path, "status"])
        for mode in ("inspect-workspace-backup-acl", "restore-workspace-backup-acl-reviewed", "restore-workspace-backup-acl"):
            self.assertEqual(self.entries[desk, "repair"], self.entries[CONTROL, mode])

    def test_runtime_panel_links_the_controller_and_queue_profiles(self):
        desk = "tools/install/portable_runtime.py"
        self.assertEqual(self.entries[desk, "queue"], self.paths["tools/dev/queued-runtime-source-update.mjs"])
        for mode, source in (("component", "component-serving-readback"), ("handoff", "runtime-leader-handoff"),
                             ("pod", "runtime-pod-observe"), ("continuation", "runtime-continuation-content-readback"),
                             ("mcp", "managed-mcp-health-readback")):
            self.assertEqual(self.entries[desk, mode], self.paths[f"tools/release/{source}.mjs"])

    def test_local_capacity_panel_includes_recovery_and_preserves_operator_boundaries(self):
        for mode, source in (("cpu", "local-postgresql-cpu"), ("reserve", "local-root-reserve"),
                             ("resume", "local-node-storage"), ("rollback", "local-node-storage"),
                             ("repair-boot", "local-node-storage"), ("retire", "local-node-storage")):
            self.assertEqual(self.entries["tools/install/portable_capacity.py", mode], self.paths[f"tools/dev/{source}.py"])

    def test_session_transition_covers_store_cookies_and_ticket_window(self):
        profile = self.paths["tools/install/portable_sessions.py"]
        for name in ("proxy-session-store", "proxy-session-cookies", "websocket-transition"):
            self.assertEqual(self.paths[f"tools/release/{name}.mjs"], profile)
        self.assertIn("Сеансы и вход", PROFILES[profile][2])
        for command in ("plan-install", "install", "plan-cutover", "cutover", "backup", "readback"):
            self.assertEqual(self.entries["tools/release/proxy-session-store.mjs", command], profile)

    def test_drill_steps_are_bound_to_matching_operators(self):
        desk = "tools/install/portable_drill.py"
        for script, prefix, modes in (
                ("scoped_backup_reader", "reader-", "plan apply readback"),
                ("static_backup_identity_plan", "static-", "plan return-patch broken-pod-delete"),
                ("static_backup_identity_operator", "static-", "apply readback return recover-pod"),
                ("scoped_backup_drill", "", "render-pull render-backup render-readback render-restore render-approval "
                 "custody-plan custody-apply custody-readback restore-inputs restore-inputs-readback capture "
                 "cleanup-resource readback-absence")):
            for mode in modes.split():
                self.assertEqual(self.entries[desk, prefix + mode], self.paths["tools/dev/" + script + ".py"])

    def test_manual_provider_route_covers_all_isolated_steps(self):
        desk = "tools/install/portable_manual_route.py"
        executor = "tools/install/provider_catalog_rollout.py"
        for mode in MODE_PROFILES[executor]["ручной маршрут"]:
            self.assertEqual(self.entries[desk, mode], self.entries[executor, mode])
        self.assertEqual(self.entries[desk, "acknowledge"], self.entries[executor, "reconcile"])
        self.assertEqual(self.entries[desk, "tls"], self.paths["tools/install/model_provider_tls_proof.py"])

    def test_paired_release_only_offers_readback(self):
        desk = "tools/install/portable_paired_release.py"
        self.assertEqual({mode for path, mode in self.entries if path == desk}, {"plan", "status", "terminal-status"})
        for mode in ("plan", "status", "terminal-status"):
            self.assertEqual(self.entries[desk, mode], self.entries["tools/release/paired-token-release-cli.mjs", mode])

    def test_provider_setup_and_recovery_share_cli_profiles(self):
        for tool, actions in (("model-provider", ("validate", "preset-zai-coding-plan", "prepare-registration", "prepare-auth")),
                              ("provider-bootstrap", ("verify-metadata", "seed", "recover", "import"))):
            for mode in actions:
                self.assertEqual(self.entries["tools/install/portable_provider.py", mode],
                                 self.entries[f"tools/install/{tool}.py", mode])

    def test_graphical_provider_modes_have_one_guarded_executor(self):
        for mode in ("enable", "disable", "reconcile", "plan", "apply", "readback", "resume"):
            self.assertEqual(self.entries["tools/install/portable_sandbox.py", mode], "изоляция провайдера")

    def test_graphical_metadata_changes_separate_from_diagnostics(self):
        for profile, modes in (("параметры стенда", ("recovery", "bounded-qa", "prove")),
                               ("ремонт метаданных", ("plan", "apply", "status"))):
            for mode in modes:
                self.assertEqual(self.entries["tools/install/portable_diagnostics.py", mode], profile)

    def test_graphical_key_actions_share_operator_profiles(self):
        for profile, modes in (("ключ SSH", ("keygen", "verify")), ("смена ключей", ("prepare", "rotate")),
                               ("возврат ключей", ("state", "export", "restore", "preserve"))):
            for mode in modes:
                self.assertEqual(self.entries["tools/install/portable_keys.py", mode], profile)

    def test_graphical_kubernetes_modes_share_existing_constraints(self):
        for mode, expected in (("export", "файл Kubernetes"), ("inspect", "файл Kubernetes"),
                               ("upload", "загрузка Kubernetes"), ("observe", "загрузка Kubernetes"),
                               ("kubernetes.patch", "данные Secret")):
            self.assertEqual(self.entries["tools/install/portable_kubernetes.py", mode], expected)
        for mode, expected in (("login", "вход клиента"), ("next", "профиль туннеля"),
                               ("forward", "локальный туннель"), ("stop", "локальный туннель")):
            self.assertEqual(self.entries["tools/install/portable_kubernetes_tunnel.py", mode], expected)
        self.assertIn("--desktop-profile", self.flags["tools/dev/managed-kubernetes-port-forward.mjs"])

    def test_personal_actions_and_nonstandard_entrypoints(self):
        self.assertEqual(self.entries["tools/dev/managed-kubernetes-identity.py", "export"], "файл Kubernetes")
        self.assertEqual(self.entries["tools/dev/managed-kubernetes-resource-material.py", "upload"], "данные Secret")
        forwarding = "tools/dev/managed-kubernetes-port-forward.mjs"
        self.assertEqual(self.entries[forwarding, "forward"], "локальный туннель")
        self.assertIn("--map", self.flags[forwarding])
        self.assertIn(("tools/release/shims/docker", "build"), self.entries)
        self.assertEqual(self.entries["tools/dev/managed-kubernetes-file.mjs", "cleanup-repair"], "очистка файла")
        for path in ("tools/dev/provider-network-probe.go", "tools/release/validate-host-cidr.go", "tools/release/shims/docker"):
            self.assertIn(path, self.paths)
