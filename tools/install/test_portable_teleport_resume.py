"""Возобновление своей установки Teleport на модели локального узла без прав root."""

import fcntl
import shutil
import subprocess
from unittest.mock import patch

import portable_teleport as panel
from test_portable_teleport import TeleportFixture


class ResumeTest(TeleportFixture):
    phase = 1

    def test_inventory_must_still_match_after_host_preflight(self):
        invoke = self.fake
        changed = False

        def mutate(command, *args, **kwargs):
            nonlocal changed
            result = invoke(command, *args, **kwargs)
            if "preflight" in command:
                changed = True
            if "inventory" in command and changed:
                return ("a" * 64 + "\n").encode()
            return result

        resume = self.fields | dict(step=panel.STEPS["resume"])
        for fields, expected in ((self.fields, 0), (resume, 1)):
            with self.host():
                plan = panel.execute("review", fields)
            changed = False
            with patch.object(self, "fake", side_effect=mutate), self.host(), self.assertRaises(panel.wizard.Rejected):
                panel.execute("apply", fields, plan)
            self.assertTrue(changed)
            self.assertEqual(len([c for c in self.calls if "apply" in c]), expected)
            if not expected:
                self.failure = True
                with self.host(), self.assertRaises(TimeoutError):
                    panel.execute("apply", fields, plan)
                self.failure = False

    def fake(self, command, *args, **kwargs):
        if "--resume-host" in command and "preflight" in command:
            self.calls.append(command)
            return (f"Kodex Teleport host checkpoint: {self.phase} {self.inventory}\n"
                    "Kodex Teleport host preflight completed\n").encode()
        return super().fake(command, *args, **kwargs)

    def test_exact_unresolved_attempt_and_explicit_review_required(self):
        resume = self.fields | dict(step=panel.STEPS["resume"])
        with self.host():
            with self.assertRaises(panel.wizard.Rejected):
                panel.execute("review", resume)
            plan = panel.execute("review", self.fields)
            self.failure = True
            with self.assertRaises(TimeoutError):
                panel.execute("apply", self.fields, plan)
            initial, = [c for c in self.calls if "apply" in c]
            attempt = initial[initial.index("--host-attempt") + 1]
            for changed in (dict(team="other"), dict(uid="other"), dict(host="other.test")):
                with self.assertRaises(panel.wizard.Rejected):
                    panel.execute("review", resume | changed)
            with patch.object(panel.os, "geteuid", return_value=1000), self.assertRaises(panel.wizard.Rejected):
                panel.execute("review", resume)
            review = panel.execute("review", resume)
            self.assertIn(attempt, review.details)
            self.assertNotIn("создать пользователя", review.details)
            self.assertNotIn(self.fields["secret"], str(review))
            self.inventory = "f"*64
            with self.assertRaises(panel.wizard.Rejected):
                panel.execute("apply", resume, review)
            self.assertEqual(len([c for c in self.calls if "apply" in c]), 1)
            with self.assertRaises(TimeoutError):
                panel.execute("apply", resume, panel.execute("review", resume))
            self.phase = 5
            self.failure = False
            result = panel.execute("apply", resume, panel.execute("review", resume))
            self.assertIn("подтвер", result)
            for cmd in [c for c in self.calls if "apply" in c][1:]:
                self.assertIn("--resume-host", cmd)
                self.assertIn("--new-host-only", cmd)
                self.assertIn(attempt, cmd)
                self.assertEqual(cmd[-2:], ["--reviewed-host-sha256", self.inventory])
            with self.assertRaises(panel.wizard.Rejected):
                panel.execute("review", resume)


class HostFixture(TeleportFixture):
    """Только копии сценариев в каталоге теста. Пути узла и системные вызовы заменены."""

    attempt = "a"*32

    def setUp(self):
        super().setUp()
        self.cli = self.root / "bootstrap-host.sh"
        self.checkpoint = self.root / "var/lib/kodex-teleport-setup/state"
        for directory in ("etc/systemd/system", "run/systemd/system", "var/lib/kodex-dev", "home"):
            (self.root / directory).mkdir(parents=True)
        for file in ("bootstrap-host.sh", "host-checkpoint.sh"):
            source = (panel.wizard.ROOT / "infra/teleport" / file).read_text()
            source = source.replace("((EUID == 0))", "true")
            for path in ("/etc/teleport.yaml", "/etc/systemd/system", "/var/lib/", "/run/", "/home/", "/etc/machine-id", "/usr/local/bin/teleport"):
                source = source.replace(path, str(self.root) + path)
            source = source.replace("/usr/bin/sudo", str(self.root / "sudo"))
            self.assertNotIn("/usr/bin/sudo", source)
            (self.root / file).write_text(source)
        (self.root / "etc/machine-id").write_text("fixture-host")
        for file in ("app", "secret", "cluster", "var/lib/kodex-dev/cluster-identity.json"):
            path = self.root / file
            path.write_text('{"clusters":[{"name":"old","cluster":{}}],"contexts":[{"context":{}}],"users":[{}]}'
                            if file == "cluster" else "synthetic-" + file)
            path.chmod(0o600)
        (self.root / "yq").symlink_to(shutil.which("yq"))
        self.tool("sudo", r'''root=${0%/*}
[[ "$#" == 4 && "$*" == '-n -l -U kodex-teleport' && "$LC_ALL" == C ]] || exit 80
echo list >>"$root/policy-log"
policy=deny
if [[ -f "$root/policy" ]]; then policy=$(cat "$root/policy"); fi
denial="User kodex-teleport is not allowed to run sudo on $(hostname)."
case "$policy" in
  deny) echo "$denial" ;;
  explicit) echo 'User kodex-teleport may run the following commands:'; echo '    (ALL) NOPASSWD: synthetic-private'; exit 0 ;;
  malformed) echo "$denial"; echo 'synthetic-private' >&2 ;;
  missing) exit 1 ;;
  error) echo 'sudo: synthetic-private' >&2 ;;
  wrong-user) echo "${denial/kodex-teleport/other}" ;;
  wrong-host) echo 'User kodex-teleport is not allowed to run sudo on foreign.fixture.invalid.' ;;
  wrong-status) echo "$denial"; exit 0 ;;
  after-start) if [[ -f "$root/running" ]]; then exit 0; else echo "$denial"; fi ;;
  *) exit 83 ;;
esac
exit 1''')
        self.tool("install", r'''opts=()
while (($#)); do
  case "$1" in -o|-g) shift 2 ;; *) opts+=("$1"); shift ;; esac
done
exec /usr/bin/install "${opts[@]}"''')
        self.tool("stat", r'''if [[ "$3" == "$FIX/home/kodex-teleport" && "$2" == %u:%g ]]; then
  echo 1001:1001
else
  format=${2//%u/0}; format=${format//%g/0}
  exec /usr/bin/stat -c "$format" "$3"
fi''')
        self.tool("useradd", r'''echo useradd >>"$FIX/actions"
mkdir "$FIX/home/kodex-teleport"
printf '%s' "${@: -2:1}" >"$FIX/account"''')
        self.tool("cmp", r'''if [[ -n "${BAD_CMP:-}" && ! -e "$FIX/compared" ]]; then
  touch "$FIX/compared"
  exit 2
fi
exec /usr/bin/cmp "$@"''')
        self.tool("getent", r'''[[ -f "$FIX/account" ]] || exit 2
if [[ "$1" == passwd ]]; then
  echo "kodex-teleport:x:1001:1001:$(cat "$FIX/account"):$FIX/home/kodex-teleport:/bin/bash"
else echo 'kodex-teleport:x:1001:'; fi''')
        self.tool("id", r'''case "$1" in
  -u) echo "${ACCOUNT_UID:-1001}" ;;
  -g) echo 1001 ;;
  -Gn) echo "kodex-teleport${EXTRA_GROUP:-}" ;;
  *) exit 85 ;;
esac''')
        self.tool("passwd", r'''[[ "$1" == -S && -z "${BAD_PASSWD:-}" ]]
echo "kodex-teleport ${LOCK_STATUS:-L} fixture"''')
        self.tool("teleport", r'''[[ "$1" == configure && "${FAIL_CONFIG:-}" != true ]]''')
        self.tool("openssl", r'''[[ "${FAIL_CERT:-}" != true ]] || exit 89
exec /usr/bin/openssl "$@"''')
        self.tool("curl", """echo '{"auth":{"type":"github"}}'""")
        binary = self.root / "usr/local/bin/teleport"
        binary.parent.mkdir(parents=True)
        binary.touch()
        self.tool("systemctl", r'''case "$1" in
 show)
  if [[ "$2" == --timestamp=us ]]; then
    [[ -s "$FIX/started" ]]
    if [[ -n "${BAD_TIME:-}" ]]; then echo unknown; exit 0; fi
    if [[ -n "${STALE_SERVICE:-}" ]]; then echo "Mon 2000-01-03 00:00:00.000000 UTC"
    else cat "$FIX/started"; fi
    exit 0
  fi
  if [[ "$2" == -p ]]; then
    case "$3" in
      ActiveState)
        [[ -z "${BUS_FAILURE:-}" ]] || exit 1
        if [[ -f "$FIX/running" ]]; then echo active; else echo inactive; fi; exit 0 ;;
      FragmentPath) echo "$FIX/etc/systemd/system/teleport.service"; exit 0 ;;
      DropInPaths) echo "${OVERRIDE:-}"; exit 0 ;;
      LoadState) echo not-found; exit 4 ;;
      *) exit 83 ;;
    esac
  fi
  echo "FragmentPath=$FIX/etc/systemd/system/teleport.service"
  echo "DropInPaths=${OVERRIDE:-}"
  echo "NeedDaemonReload=no"
  echo "LoadState=loaded"
  echo "UnitFileState=enabled"
  if [[ -f "$FIX/running" ]]; then echo ActiveState=active; else echo ActiveState=inactive; fi
  printf 'InvocationID=%032d\n' "${SERVICE_ID:-1}" ;;
 start|restart)
  echo "$1" >>"$FIX/actions"
  touch "$FIX/running"
  LC_ALL=C date -u '+%a %Y-%m-%d %H:%M:%S.%6N UTC' >"$FIX/started" ;;
 is-active|is-enabled) [[ -z "${BUS_FAILURE:-}" && -f "$FIX/running" ]] ;;
 enable|daemon-reload) true ;;
 *) exit 81 ;;
esac''')
        self.tool("tctl", r'''case "$2" in
  status) true ;;
  create)
    if [[ "$3" == -f ]]; then
      kind=$(jq -er .kind "$4")
      echo "upsert-$kind" >>"$FIX/actions"
      cp "$4" "$FIX/$kind"
      exit 0
    fi
    kind=$(jq -er .kind "$3")
    [[ "$kind" != "${FAIL_KIND:-}" && ! -e "$FIX/$kind" ]]
    echo "$kind" >>"$FIX/actions"
    cp "$3" "$FIX/$kind" ;;
  get)
    [[ "$3" != "${FAIL_GET:-}" ]] || exit 87
    if [[ "$3" == "${EMPTY_READ:-}" ]]; then echo '[]'; exit 0; fi
    case "$3" in
      github|roles)
        if [[ "$3" == roles && "${POLICY_CHANGE:-}" == true ]]; then echo explicit >"$FIX/policy"; fi
        if [[ "$3" == "${FOREIGN_OBJECT:-}" ]]; then echo '[{"metadata":{"name":"kodex-dev-access"}}]'
        elif [[ "$3" == roles && -s "$FIX/role" ]]; then jq '[.]' "$FIX/role"
        elif [[ "$3" == github && -s "$FIX/github" ]]; then jq '[.]' "$FIX/github"
        else echo '[]'; fi ;;
      role/*) jq '[. | .spec.allow.kubernetes_resources=[{"api_group":"*","kind":"*","name":"*","namespace":"*","verbs":["*"]}] |
       .spec.deny={} | .spec.options.create_db_user=false | .spec.options.create_desktop_user=false]' "$FIX/role" ;;
      github/github) jq '[. | .spec.endpoint_url="" | .spec.api_endpoint_url=""]' "$FIX/github" ;;
      *) exit 82 ;;
    esac ;;
  *) exit 83 ;;
esac''')

    def tool(self, name, body):
        path = self.root / name
        path.write_text("#!/bin/bash\nset -eu\n" + body + "\n")
        path.chmod(0o700)

    def call(self, mode, *, resume=False, seal=None, attempt=attempt, ok=False, legacy=False, **env):
        guard = [] if legacy else ["--new-host-only", "--host-attempt", attempt]
        args = ["bash", str(self.cli), "--mode", mode, *guard,
                "--host", "fixture.test", "--backend-address", "10.254.254.1", "--kubeconfig", str(self.root / "cluster"),
                "--github-organization", "org", "--github-team", "fixture", "--github-client-id-file", str(self.root / "app"),
                "--github-client-secret-file", str(self.root / "secret")]
        if resume:
            args.append("--resume-host")
        if seal:
            args.extend(["--reviewed-host-sha256", seal])
        result = subprocess.run(args, cwd=self.root, timeout=30, umask=0o077, capture_output=True,
                                env=dict(FIX=str(self.root), TMPDIR=str(self.root), HOME=str(self.root),
                                         PATH=f"{self.root}:/usr/bin:/bin", **env))
        self.assertNotIn(b"synthetic-", result.stdout + result.stderr)
        self.assertEqual(result.returncode == 0, ok, result.stderr[-350:])
        return result.stdout.decode()

    def review(self, phase):
        data = self.call("preflight", resume=True, ok=True)
        self.assertRegex(data, rf"^Kodex Teleport host checkpoint: {phase} [a-f0-9]{{64}}\n")
        return data.splitlines()[0].split()[-1]

    def test_continuation_across_account_config_role_and_connector(self):
        self.call("apply", FAIL_CERT="true")
        seal = self.review(1)
        for drift in (dict(attempt="d"*32), dict(ACCOUNT_UID="1002"), dict(EXTRA_GROUP=" docker"), dict(LOCK_STATUS="P")):
            self.call("apply", resume=True, seal=seal, **drift)
        self.call("apply", resume=True, seal="a"*64)
        self.call("apply")
        with (self.root / "run/kodex-teleport-setup.lock").open() as lock:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
            self.call("apply", resume=True, seal=seal)
        self.call("apply", resume=True, seal=seal, FAIL_CONFIG="true")
        next_seal = self.review(2)
        self.assertNotEqual(seal, next_seal)
        self.call("apply", resume=True, seal=seal)
        foreign = self.root / "var/lib/teleport/backend"
        foreign.mkdir()
        self.call("preflight", resume=True)
        foreign.rmdir()
        self.call("apply", resume=True, seal=next_seal, POLICY_CHANGE="true")
        self.assertFalse((self.root / "role").exists())
        (self.root / "policy").write_text("deny")
        self.call("apply", resume=True, seal=self.review(5), FAIL_KIND="role")
        self.call("preflight", resume=True, SERVICE_ID="2")
        self.call("preflight", resume=True, OVERRIDE="external.conf")
        for kind in ("github", "roles"):
            self.call("apply", resume=True, seal=self.review(5), FOREIGN_OBJECT=kind)
        self.call("apply", resume=True, seal=self.review(5), FAIL_KIND="github")
        final = self.review(6)
        role = self.root / "role"
        saved = role.read_text()
        role.write_text(saved.replace('"version": "v8"', '"version": "v7"'))
        self.call("apply", resume=True, seal=final)
        role.write_text(saved)
        self.call("apply", resume=True, seal=final, ok=True)
        self.call("readback", ok=True)
        self.call("readback", legacy=True, ok=True)
        (self.root / "policy").write_text("explicit")
        self.call("readback", legacy=True)
        self.call("apply", legacy=True)
        self.call("readback")
        (self.root / "policy").write_text("deny")
        self.call("preflight", resume=True)
        self.assertEqual((self.root / "actions").read_text().splitlines(), ["useradd", "start", "role", "github"])

    def test_legacy_reapply_after_route_interruption_preserves_running_service(self):
        self.call("apply", ok=True)
        actions = self.root / "actions"
        previous = actions.read_bytes()
        seal = self.checkpoint.read_bytes()
        for attempt in range(2):
            with self.subTest(attempt=attempt):
                self.call("apply", legacy=True, ok=True)
                self.assertEqual(actions.read_bytes(), previous)
                self.assertEqual(self.checkpoint.read_bytes(), seal)
                self.call("readback", ok=True)
        self.call("apply", legacy=True, OVERRIDE="external.conf")
        self.call("apply", legacy=True, FAIL_GET="github/github")
        self.assertEqual(actions.read_bytes(), previous)
        (self.root / "secret").write_text("synthetic-renewed")
        self.call("apply", legacy=True, ok=True)
        self.assertEqual(actions.read_bytes(), previous + b"upsert-github\n")

    def test_legacy_changed_cluster_or_unloaded_material_requires_activation(self):
        self.call("apply", ok=True)
        cluster = self.root / "cluster"
        cluster.write_text(cluster.read_text().replace('"users":[{}]', '"users":[{"name":"new"}]'))
        self.call("apply", legacy=True, ok=True)
        actions = self.root / "actions"
        self.assertEqual(actions.read_text().splitlines().count("restart"), 1)
        self.assertIn("new", (self.root / "var/lib/teleport/kubeconfig").read_text())
        self.call("apply", legacy=True, ok=True)
        self.assertEqual(actions.read_text().splitlines().count("restart"), 1)
        self.call("apply", legacy=True, ok=True, STALE_SERVICE="yes")
        self.assertEqual(actions.read_text().splitlines().count("restart"), 2)

    def test_legacy_partial_install_only_creates_missing_connector(self):
        self.call("apply", ok=True)
        actions = self.root / "actions"
        previous = actions.read_bytes()
        (self.root / "github").unlink()
        self.call("apply", legacy=True, FAIL_GET="github")
        self.assertEqual(actions.read_bytes(), previous)
        self.call("apply", legacy=True, ok=True)
        self.assertEqual(actions.read_bytes(), previous + b"github\n")

    def test_legacy_rejects_bad_ownership_or_unknown_service_and_reconciles_role(self):
        self.call("apply", ok=True)
        actions = self.root / "actions"
        previous = actions.read_bytes()
        for directory in ("var/lib/teleport", "var/lib/teleport/certs"):
            with self.subTest(directory=directory):
                path = self.root / directory
                path.chmod(0o777)
                try:
                    self.call("apply", legacy=True)
                    self.call("readback", legacy=True)
                finally:
                    path.chmod(0o700)
        for failure in ("BUS_FAILURE", "BAD_TIME", "BAD_CMP", "BAD_PASSWD", "FAIL_CERT"):
            with self.subTest(failure=failure):
                self.call("apply", legacy=True, **{failure: "true"})
        for target in ("role/kodex-dev-access", "github/github"):
            with self.subTest(target=target):
                self.call("apply", legacy=True, EMPTY_READ=target)
        with self.subTest(state="unknown"):
            self.assertEqual(actions.read_bytes(), previous)
        role = self.root / "role"
        saved = role.read_text()
        role.write_text(saved.replace('"version": "v8"', '"version": "v7"'))
        self.call("apply", legacy=True, ok=True)
        self.assertEqual(role.read_text(), saved)
        self.assertEqual(actions.read_bytes(), previous + b"upsert-role\n")

    def test_effective_sudo_denial_is_required_before_grants_resume_and_readback(self):
        policy = self.root / "policy"
        actions = self.root / "actions"
        policy.write_text("explicit")
        self.call("apply")
        self.call("preflight", legacy=True)
        self.assertEqual(actions.read_text().splitlines(), ["useradd"])
        self.assertFalse((self.root / "var/lib/teleport").exists())
        policy.write_text("deny")
        seal = self.review(1)
        for response in ("explicit", "missing", "malformed", "error", "wrong-user", "wrong-host", "wrong-status"):
            with self.subTest(response=response):
                policy.write_text(response)
                self.call("apply", resume=True, seal=seal)
                self.assertEqual(actions.read_text().splitlines(), ["useradd"])
        policy.write_text("after-start")
        self.call("apply", resume=True, seal=seal)
        self.assertEqual(actions.read_text().splitlines(), ["useradd", "start"])
        self.assertFalse((self.root / "role").exists())

    def test_existing_or_concurrent_material_is_not_adopted(self):
        self.call("preflight", resume=True)
        self.call("apply", FAIL_CERT="true")
        seal = self.review(1)
        foreign = self.root / "etc/teleport.yaml"
        foreign.write_text("external")
        self.call("apply", resume=True, seal=seal)
        self.assertEqual(foreign.read_text(), "external")
        foreign.unlink()
        (self.root / "secret").write_text("changed")
        self.call("preflight", resume=True)
        self.assertEqual((self.root / "actions").read_text().splitlines(), ["useradd"])

    def test_gui_recovers_the_real_shell_attempt_in_the_same_journal(self):
        def run(command, *args, **kwargs):
            if command[0] == "git" or "inventory" in command:
                return super(HostFixture, self).fake(command, *args, **kwargs)
            self.assertIn("--new-host-only", command)
            self.assertTrue(command[0].endswith("/bootstrap-host.sh"))
            argv = ["bash", str(self.cli), *command[1:]]
            argv[argv.index("--kubeconfig") + 1] = str(self.root / "cluster")
            result = subprocess.run(argv, cwd=self.root, timeout=30, umask=0o077, capture_output=True,
                                    env=dict(FIX=str(self.root), TMPDIR=str(self.root), HOME=str(self.root),
                                             PATH=f"{self.root}:/usr/bin:/bin", FAIL_CERT=str(self.failure).lower()))
            if result.returncode:
                raise panel.wizard.Rejected("OPERATION_UNCONFIRMED")
            return result.stdout

        fields = self.fields | dict(step=panel.STEPS["resume"])
        with patch.object(self, "fake", side_effect=run), self.host():
            self.failure = True
            plan = panel.execute("review", self.fields)
            with self.assertRaises(panel.wizard.Rejected):
                panel.execute("apply", self.fields, plan)
            with self.assertRaises(panel.wizard.Rejected):
                panel.execute("readback", self.fields)
            self.failure = False
            plan = panel.execute("review", fields)
            panel.execute("apply", fields, plan)
            self.assertIn("подтвер", panel.execute("readback", self.fields))
        self.assertEqual((self.root / "actions").read_text().splitlines(), ["useradd", "start", "role", "github"])
