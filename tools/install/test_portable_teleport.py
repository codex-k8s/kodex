"""Проверка полномочий, подтверждения и сверки на макетах отдельной установки."""

from contextlib import contextmanager, nullcontext
import json
import os
from pathlib import Path
import shutil
import subprocess
from types import SimpleNamespace
from unittest.mock import patch

import portable_teleport as panel
from test_portable_kubernetes import DesktopFixture


class TeleportFixture(DesktopFixture):
    def setUp(self):
        super().setUp()
        self.fields = dict(directory=str(self.root), step=panel.STEPS["host"], host="access.fixture.test",
                           uid="uid-fixture-dev", context="default", revision="a"*40, team="fixture", organization="operator",
                           app=str(self.root / "app"), secret=str(self.root / "secret"), ipv4="8.8.8.8", ipv6="")
        self.scope = ({"kubeconfigSHA256": "b"*64}, self.fields["uid"], self.fields["revision"])
        self.inventory = "c"*64
        self.calls = []
        self.failure = False

    def fake(self, command, *args, **kwargs):
        self.calls.append(command)
        if command[0] == "git":
            return b"https://github.com/codex-k8s/kodex.git\n"
        if command[0] == "dig":
            return b"8.8.8.8\n" if command[-2] == "A" else b""
        self.assertIn("--mode", command)
        mode = command[2]
        name = "host" if command[0].endswith("bootstrap-host.sh") else "route"
        self.assertIn("--new-host-only" if name == "host" else "--preserve-existing", command)
        if mode == "preflight":
            inventory = f"Kodex Teleport route identity: {self.inventory}\n" if name == "route" else ""
            return (inventory + f"Kodex Teleport {name} preflight completed\n").encode()
        if mode == "apply" and self.failure:
            raise TimeoutError
        return f"Kodex Teleport {name} bootstrap completed: {mode}\n".encode()

    @contextmanager
    def host(self):
        with patch.object(panel, "os", wraps=os) as operating, patch.object(panel, "K3S", self.root), \
                patch.object(panel, "private", return_value=(0, 1, 2, 3)) as pins, \
                patch.object(panel, "invoke", side_effect=self.fake), patch.object(panel, "verify_marker"), \
                patch.object(panel.wizard, "namespace_uid", return_value=self.fields["uid"]), \
                patch.object(panel, "target", return_value=nullcontext((dict(context="default", kubeconfig="pinned"), self.scope))):
            operating.getuid.return_value = operating.geteuid.return_value = 0
            operating.path = os.path
            yield pins


class TeleportTest(TeleportFixture):
    def test_uid_material_and_role_before_writes(self):
        with self.host() as pins:
            review = panel.execute("review", self.fields)
            self.assertIn("kodex-teleport", review.details)
            self.assertNotIn(self.fields["secret"], str(review))
            for changes in (dict(uid="other"), dict(revision="d"*40), dict(team="changed")):
                with self.assertRaises(panel.wizard.Rejected):
                    panel.execute("apply", self.fields | changes, review)
            pins.return_value = (1, 2, 3, 4)
            with self.assertRaises(panel.wizard.Rejected):
                panel.execute("apply", self.fields, review)
            self.assertFalse(any("apply" in cmd for cmd in self.calls))

    def test_effect_unknown_blocks_repetition_and_readback_resolves(self):
        with self.host():
            review = panel.execute("review", self.fields)
            self.failure = True
            with self.assertRaises(TimeoutError):
                panel.execute("apply", self.fields, review)
            with self.assertRaisesRegex(panel.wizard.Rejected, "OPERATION_READBACK_REQUIRED"):
                panel.execute("apply", self.fields, review)
            self.assertIn("подтвердил", panel.execute("readback", self.fields))
            self.assertIn("Повторный запуск", panel.execute("apply", self.fields, review))
            self.assertEqual(len([cmd for cmd in self.calls if "apply" in cmd]), 1)

    def test_route_before_and_after_submission(self):
        fields = dict(self.fields, step=panel.STEPS["route"])
        with self.host():
            review = panel.execute("review", fields)
            self.assertIn("letsdebug.net", review.details)
            self.inventory = "d"*64
            with self.assertRaises(panel.wizard.Rejected):
                panel.execute("apply", fields, review)
            review = panel.execute("review", fields)
            self.assertIn("Проверены", panel.execute("apply", fields, review))
        request, = (cmd for cmd in self.calls if "apply" in cmd)
        self.assertEqual(request[-2:], ["--reviewed-route-sha256", self.inventory])
        self.assertEqual(self.calls[-1][2], "readback")
        self.assertNotIn("--reviewed-route-sha256", self.calls[-1])
        self.assertFalse(any(self.fields["secret"] in cmd for cmd in self.calls if cmd[0].endswith("/bootstrap.sh")))

    def test_isolated_k3s_marker_and_certificate_must_match(self):
        path = self.root / "config"
        cluster = {"server": "https://fixture.test", "certificate-authority-data": "Y2E="}
        panel.wizard.write_json(path, dict(clusters=[dict(cluster=cluster)]))
        marker = self.root / "marker"
        with patch.object(panel, "MARKER", marker), patch.object(panel, "private"), \
                patch.object(Path, "stat", return_value=SimpleNamespace(st_gid=0)):
            with patch.object(panel.wizard, "read_json") as read:
                read.return_value = dict(version=1, apiEndpoint=cluster["server"], clusterUID="fixture",
                                         caSHA256=panel.wizard.checksum(b"ca"))
                panel.verify_marker({"kubeconfig": str(path)}, "fixture")
                with self.assertRaises(panel.wizard.Rejected):
                    panel.verify_marker({"kubeconfig": str(path)}, "another")
                read.return_value["caSHA256"] = "0"*64
                with self.assertRaises(panel.wizard.Rejected):
                    panel.verify_marker({"kubeconfig": str(path)}, "fixture")

    def test_client_is_unprivileged_and_requires_active_role(self):
        fields = dict(self.fields, step=panel.STEPS["client"])
        active = dict(profile_url="https://" + fields["host"] + ":443", cluster=fields["host"], roles=["kodex-dev-access"],
                      logins=[panel.LOGIN], valid_until="2080-01-01T22:17:00Z")
        with patch.object(panel, "os", wraps=os) as operating, \
                patch.object(panel.pwd, "getpwuid", return_value=SimpleNamespace(pw_dir=str(self.root))), \
                patch.object(panel, "client_call") as client, patch.object(panel, "login") as login, \
                patch.object(panel, "invoke", side_effect=lambda *a, **k: json.dumps(dict(active=active)).encode()):
            operating.getuid.return_value = operating.geteuid.return_value = 1001
            review = panel.execute("review", fields)
            self.assertIn("клиент", panel.STEPS["client"])
            panel.execute("apply", fields, review)
            self.assertEqual([x.args[0] for x in client.call_args_list], ["apply", "readback"])
            fields.update(step=panel.STEPS["login"])
            review = panel.execute("review", fields)
            login.assert_not_called()
            self.assertIn("Сеанс", panel.execute("apply", fields, review))
            login.assert_called_once()
            for field, value in (("profile_url", "https://other.invalid"), ("roles", ["extra"]),
                                 ("logins", ["root"]), ("valid_until", "2000-01-01T12:23:00Z")):
                with patch.dict(active, {field: value}), self.assertRaises(panel.wizard.Rejected):
                    panel.execute("readback", fields)
            operating.getuid.return_value = 0
            with self.assertRaises(panel.wizard.Rejected):
                panel.execute("review", fields)

    def test_target_validation_and_cancellation(self):
        for value in ("operator@example.com", "127.0.0.1", "host:80", "host.tld --flag", "*.test"):
            with self.assertRaises(panel.wizard.Rejected):
                panel.domain(value)
        with patch.object(panel, "invoke", return_value=b"8.8.8.8\n"), self.assertRaises(panel.wizard.Rejected):
            panel.check_dns("fixture.test", "1.1.1.1", "")
        ui = panel.TeleportPanel(self.window())
        ui.values["step"].set(panel.STEPS["client"])
        ui.approved = panel.Review("client", "Проверка", ())
        with patch("tkinter.messagebox.askokcancel", return_value=False), patch.object(ui, "run") as worker:
            ui.start("apply")
            worker.assert_not_called()
        ui.values["step"].set(panel.STEPS["login"])
        self.assertIsNone(ui.approved)


class RouteShellTest(TeleportFixture):
    """Настоящий сценарий оболочки. Только локальные программы-заменители целевых служб."""

    def setUp(self):
        super().setUp()
        self.route = self.root / "infra/teleport/bootstrap.sh"
        self.route.parent.mkdir(parents=True)
        shutil.copyfile(panel.wizard.ROOT / "infra/teleport/bootstrap.sh", self.route)
        self.log = self.root / "seen"
        self.ca = self.root / "fixture.crt"
        self.ca.touch()
        self.tool("tools/dev/preflight-public-hosts.sh", 'echo challenge >>"$SEEN"; exit "${ACME_EXIT:-91}"')
        for tool in ("openssl", "curl", "yq"):
            self.tool(tool, "exit 0")
        self.tool("helm", '''case "$*" in
  "version --short") echo "${HELM_VERSION:-v4.2.4+g1234567}"; exit "${VERSION_EXIT:-0}" ;;
  "--namespace teleport list --filter ^teleport$ -o json") echo "$RELEASE"; exit "${HELM_EXIT:-0}" ;;
  *) echo forbidden-helm >>"$SEEN"; exit 80 ;;
esac''')
        self.tool("kubectl", '''case "$*" in
  "config current-context") echo default ;;
  *"get deployment,statefulset,service,ingress "*) echo "$LEGACY" ;;
  *"get namespace/teleport "*)
    if [[ -s "$SEEN" ]]; then
      echo "${AFTER_UID:-test-uid} ${AFTER_REVISION:-$REVISION} ${AFTER_MANAGER:-$MANAGER}"
    else
      echo "test-uid $REVISION $MANAGER"
    fi ;;
  *" get "*" --show-managed-fields=true "*) ;;
  *) echo forbidden-kubectl >>"$SEEN"; exit 80 ;;
esac''')

    def tool(self, name, body):
        path = self.root / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text("#!/bin/bash\nset -eu\n" + body + "\n")
        path.chmod(0o700)

    def run_route(self, args, **overrides):
        env = dict(PATH=f"{self.root}:/usr/bin:/bin", SEEN=str(self.log), REVISION="1",
                   RELEASE="[]", MANAGER="route", LEGACY='{"items":[]}')
        return subprocess.run(["bash", str(self.route), *args], timeout=20, capture_output=True,
                              env=env | overrides, check=False)

    def call(self, mode, *extra, direct=False, **overrides):
        review = [] if direct else ["--preserve-existing"]
        return self.run_route(["--mode", mode, *review, "--context", "default",
                               "--backend-address", "10.254.254.1", "--backend-ca-file", str(self.ca), "--host", "fixture.test",
                               "--ingress-class", "traefik", "--cluster-issuer", "fixture", *extra],
                              **overrides)

    def test_preview_has_no_challenge_or_writes_and_apply_guards_owner(self):
        result = self.call("preflight")
        self.assertEqual(result.returncode, 0, result.stderr)
        receipt = result.stdout.decode().splitlines()[0].split()[-1]
        self.assertRegex(receipt, r"^[0-9a-f]{64}$")
        for changed in (dict(REVISION="2"), dict(MANAGER="unknown"), dict(RELEASE='[{"name":"teleport"}]')):
            self.assertNotEqual(self.call("apply", "--reviewed-route-sha256", receipt, **changed).returncode, 0)
        self.assertNotEqual(self.call("apply").returncode, 0)
        self.assertFalse(self.log.exists())
        self.assertEqual(self.call("apply", "--reviewed-route-sha256", receipt).returncode, 91)
        self.assertEqual(self.log.read_text(), "challenge\n")

    def test_only_helm_four_supports_the_unfiltered_status_inventory(self):
        for case in (dict(HELM_VERSION="v3.18.6"), dict(HELM_VERSION="unknown"),
                     dict(VERSION_EXIT="1"), dict(HELM_VERSION="v40.0.0")):
            for mode in ("inventory", "preflight", "apply", "readback"):
                with self.subTest(case=case, mode=mode):
                    result = self.call(mode, direct=True, **case)
                    self.assertNotEqual(result.returncode, 0)
                    self.assertIn(b"Helm 4", result.stderr)
                    self.assertFalse(self.log.exists())
        for state in ("deployed", "pending-install", "failed", "uninstalled"):
            release = json.dumps([{"name": "teleport", "status": state}])
            with self.subTest(state=state):
                self.assertNotEqual(self.call("apply", direct=True, RELEASE=release).returncode, 0)
                self.assertFalse(self.log.exists())

    def test_direct_command_preserves_helm_and_foreign_objects_before_challenge(self):
        for case in (dict(RELEASE='[{"name":"teleport"}]'), dict(HELM_EXIT="1"),
                     dict(LEGACY='{"items":[{}]}'), dict(MANAGER="unknown"),
                     dict(MANAGER="route helm"), dict(MANAGER="route retiring")):
            for mode in ("inventory", "preflight", "apply"):
                with self.subTest(case=case, mode=mode):
                    self.assertNotEqual(self.call(mode, direct=True, **case).returncode, 0)
                    self.assertFalse(self.log.exists())

    def test_acme_window_rechecks_uid_revision_and_owner_before_writes(self):
        receipt = self.call("inventory", direct=True).stdout.decode().strip()
        self.assertRegex(receipt, r"^[0-9a-f]{64}$")
        for direct in (True, False):
            approval = [] if direct else ["--reviewed-route-sha256", receipt]
            for case in (dict(AFTER_UID="replacement"), dict(AFTER_REVISION="2"), dict(AFTER_MANAGER="unknown")):
                with self.subTest(direct=direct, case=case):
                    result = self.call("apply", *approval, direct=direct, ACME_EXIT="0", **case)
                    self.assertNotEqual(result.returncode, 0)
                    self.assertEqual(self.log.read_text(), "challenge\n")
                    self.log.unlink()

    def route_tools(self):
        self.fields.update(step=panel.STEPS["route"], host="fixture.test")
        self.overrides = {}
        self.route_calls = []
        # Реальный yq рендерит манифесты. Вместо API сохраняем тела в приватном каталоге.
        yq = self.root / "yq"
        yq.unlink()
        yq.symlink_to(shutil.which("yq"))
        objects = self.root / "objects"
        objects.mkdir()
        self.tool("curl", """if [[ -n "${DURING_PING:-}" ]]; then touch "$(dirname "$SEEN")/changed"; fi
echo '{"auth":{"type":"github"}}'""")
        self.tool("kubectl", r'''objects=$(dirname "$SEEN")/objects
if [[ "$1" == -n ]]; then shift 2; fi
case "$*" in
  "config current-context") echo default ;;
  "get deployment,statefulset,service,ingress "*) echo "$LEGACY" ;;
  "get "*" --show-managed-fields=true "*)
    kind=${2%%/*}
    kind=${kind%%.*}
    case "$kind" in certificates|endpointslices|serverstransports) kind=${kind%s} ;; esac
    if [[ "${MISSING:-}" == "$2" ]]; then exit 0; fi
    if [[ "${REPLACED:-}" == "$2" ]] && grep -q '^apply clusterrolebinding$' "$SEEN" 2>/dev/null; then
      if [[ "$2" == secret/teleport-tls ]]; then echo "renewed 8 issuer"; else echo "other 8 route"; fi
    elif [[ "$2" == secret/teleport-tls && -f "$objects/certificate" ]]; then
      echo "test-tls 7 ${TLS_OWNER:-issuer}"
    elif [[ -f "$objects/$kind" ]]; then
      if [[ "${FOREIGN:-}" == "$2" ]]; then echo "test-$kind 5 unknown"
      elif [[ "${RETIRING:-}" == "$2" ]]; then echo "test-$kind 5 route retiring"
      elif [[ "$kind" == service && -e "$(dirname "$SEEN")/changed" ]]; then echo "test-$kind 6 route"
      elif [[ "$kind" == certificate ]]; then echo "test-$kind 5 route issuer"
      else echo "test-$kind 5 route"; fi
    elif [[ "$kind" == clusterrole && "${FOREIGN_CLUSTER_ROLE:-}" == true ]]; then
      echo 'unknown-uid 3 unknown'
    elif [[ "$kind" != namespace && "$kind" != clusterrole* && ! -f "$objects/namespace" ]]; then
      echo forbidden-namespaced-read >>"$SEEN"; exit 81
    fi ;;
  "create namespace teleport --dry-run=client -o yaml")
    echo '{"kind":"Namespace","metadata":{"name":"teleport"}}' ;;
  "create secret generic teleport-host-internal-ca "*"--dry-run=client"*)
    echo '{"kind":"Secret","metadata":{"name":"teleport-host-internal-ca"}}' ;;
  "create --field-manager=kodex-teleport-route -f -"|"apply --server-side --field-manager=kodex-teleport-route -f -")
    record=$(yq -o=json -I=0 '.' -)
    kind=$(jq -er '.kind | ascii_downcase' <<<"$record")
    if [[ "$1" == create ]]; then
      [[ ! -e "$objects/$kind" ]]
    else
      [[ -f "$objects/$kind" ]]
      jq -e --arg uid "test-$kind" '.metadata.uid==$uid and .metadata.resourceVersion=="5"' <<<"$record" >/dev/null
    fi
    echo "$1 $kind" >>"$SEEN"
    echo "$record" >"$objects/$kind" ;;
  "wait --for=condition=Ready certificate/teleport-tls --timeout=10m") ;;
  "get certificate teleport-tls -o json")
    jq --argjson observed "${OBSERVED:-null}" '.metadata.generation=3 |
      .status.conditions=[{"type":"Ready","status":"True","observedGeneration":$observed}]' "$objects/certificate" ;;
  "get service teleport-host -o json")
    jq '.spec.clusterIP="10.0.0.3"' "$objects/service" ;;
  "get "*" -o json") cat "$objects/$2" ;;
  *) echo forbidden-kubectl >>"$SEEN"; exit 80 ;;
esac''')

    def test_direct_creation_repeat_checked_apply_and_readback(self):
        self.route_tools()
        self.ca.unlink()
        self.assertNotEqual(self.call("inventory", direct=True, FOREIGN_CLUSTER_ROLE="true").returncode, 0)
        empty = self.call("inventory", direct=True)
        self.assertRegex(empty.stdout.strip(), rb"^[0-9a-f]{64}$")
        self.assertNotEqual(self.call("apply", direct=True).returncode, 0)
        self.assertFalse(self.log.exists())
        self.ca.touch()
        for verb, direct in (("create", True), ("apply", True), ("apply", False)):
            with self.subTest(verb=verb, direct=direct):
                receipt = self.call("inventory", direct=True).stdout.decode().strip()
                approval = [] if direct else ["--reviewed-route-sha256", receipt]
                result = self.call("apply", *approval, direct=direct, ACME_EXIT="0")
                self.assertEqual(result.returncode, 0, result.stderr)
                writes = self.log.read_text().splitlines()
                self.assertEqual(writes[0], "challenge")
                self.assertEqual(len(writes[1:]), 9)
                self.assertTrue(all(line.startswith(verb + " ") for line in writes[1:]))
                self.log.unlink()
                self.assertEqual(self.call("readback", direct=direct).returncode, 0)
                self.assertFalse(self.log.exists())
        self.assertNotEqual(self.call("apply", "--reviewed-route-sha256", empty.stdout.decode().strip()).returncode, 0)
        self.assertFalse(self.log.exists())

    def test_published_route_needs_complete_owned_inventory_and_stable_ping(self):
        self.route_tools()
        self.assertEqual(self.call("apply", direct=True, ACME_EXIT="0").returncode, 0)
        self.log.unlink()
        for case in (dict(RELEASE='[{"name":"teleport"}]'), dict(LEGACY='{"items":[{}]}'),
                     dict(HELM_EXIT="1"), dict(OBSERVED="2"), dict(TLS_OWNER="route"), dict(MISSING="secret/teleport-tls"),
                     dict(MISSING="secret/teleport-host-internal-ca"), dict(FOREIGN="service/teleport-host"),
                     dict(RETIRING="ingress/teleport-host"), dict(DURING_PING="true")):
            with self.subTest(case=case):
                self.assertNotEqual(self.call("readback", **case).returncode, 0)
                self.assertFalse(self.log.exists())

    def test_only_the_issued_tls_secret_may_rotate_during_publication(self):
        self.route_tools()
        self.assertEqual(self.call("apply", direct=True, ACME_EXIT="0").returncode, 0)
        for kind, allowed in (("secret/teleport-tls", True), ("service/teleport-host", False)):
            self.log.unlink()
            result = self.call("apply", direct=True, ACME_EXIT="0", REPLACED=kind)
            self.assertEqual(result.returncode == 0, allowed, result.stderr)
            self.assertEqual(len(self.log.read_text().splitlines()), 10)

    def fake(self, command, *args, **kwargs):
        if not command[0].endswith("/bootstrap.sh"):
            return super().fake(command, *args, **kwargs)
        result = self.run_route(command[1:], ACME_EXIT="0", **self.overrides)
        self.route_calls.append((command[2], result.returncode))
        if result.returncode:
            raise panel.wizard.Rejected("ROUTE_REFUSED")
        return result.stdout

    def test_wizard_reads_published_route_and_resolves_uncertain_write_without_replay(self):
        self.route_tools()
        with self.host(), patch.object(panel, "CA", self.ca):
            review = panel.execute("review", self.fields)
            self.overrides = dict(MISSING="secret/teleport-tls")
            with self.assertRaisesRegex(panel.wizard.Rejected, "ROUTE_REFUSED"):
                panel.execute("apply", self.fields, review)
            self.assertEqual(self.route_calls[-1][0], "apply")
            writes = self.log.read_text().splitlines()
            self.assertEqual(len(writes), 10)
            with self.assertRaisesRegex(panel.wizard.Rejected, "ROUTE_REFUSED"):
                panel.execute("readback", self.fields)
            self.overrides = {}
            self.assertIn("подтвердил", panel.execute("readback", self.fields))
            self.assertEqual(self.log.read_text().splitlines(), writes)

    def test_wizard_uses_review_hash_only_for_apply(self):
        self.route_tools()
        with self.host(), patch.object(panel, "CA", self.ca):
            review = panel.execute("review", self.fields)
            self.assertIn("Проверены", panel.execute("apply", self.fields, review))
            self.assertEqual(self.route_calls[-2:], [("apply", 0), ("readback", 0)])
            self.assertEqual(self.log.read_text().splitlines().count("challenge"), 1)
