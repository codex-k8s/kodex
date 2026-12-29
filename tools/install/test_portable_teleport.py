"""Проверка полномочий, подтверждения и сверки на макетах отдельной установки."""

from contextlib import contextmanager, nullcontext
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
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
        if mode == "inventory":
            self.assertEqual(name, "route")
            return (self.inventory + "\n").encode()
        if mode == "preflight":
            inventory = (f"Kodex Teleport route baseline: -,-,-,-,-,-,-,-,-,- {'a'*64} 0\n"
                         f"Kodex Teleport route identity: {self.inventory}\n") if name == "route" else ""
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
    def test_inventory_accepts_only_kubernetes_helm_storage(self):
        with self.host():
            for driver in ("memory", "sql", "unknown-driver"):
                with self.subTest(driver=driver), patch.dict(os.environ, HELM_DRIVER=driver):
                    for step in ("host", "resume", "route"):
                        with self.assertRaisesRegex(panel.wizard.Rejected, "^HELM_STORAGE_UNSUPPORTED$"):
                            panel.execute("review", self.fields | dict(step=panel.STEPS[step]))
            self.assertFalse(self.calls)
            for driver in ("secret", "secrets", "configmap", "configmaps"):
                with self.subTest(driver=driver), patch.dict(os.environ, HELM_DRIVER=driver):
                    self.assertIn("kodex-teleport", panel.execute("review", self.fields).details)

    def test_inventory_forwards_only_supported_driver(self):
        command = [sys.executable, "-IS", "-c",
                   "import os, sys\n"
                   "expected = {'HELM_DRIVER': 'configmap'} if sys.argv[1] == 'route' else {}\n"
                   "assert {k:v for k,v in os.environ.items() if k.startswith('HELM_')} == expected"]
        with patch.dict(os.environ, HELM_DRIVER="configmaps", HELM_DRIVER_SQL_CONNECTION_STRING="unused",
                        HELM_KUBEAPISERVER="https://unused.invalid", HELM_KUBEASUSER="unused"):
            self.assertEqual(panel.invoke([*command, "route"], 5, helm_inventory=True), b"")
            self.assertEqual(panel.invoke([*command, "other"], 5), b"")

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

    def test_prepared_route_needs_unchanged_plan_and_fresh_confirmation(self):
        fields = dict(self.fields, step=panel.STEPS["route"])
        with self.host():
            review = panel.execute("review", fields)
            self.failure = True
            with self.assertRaises(TimeoutError):
                panel.execute("apply", fields, review)
            self.failure = False
            self.inventory = "d"*64
            with self.assertRaises(panel.wizard.Rejected):
                panel.execute("review", fields)
            self.inventory = "c"*64
            with self.assertRaises(panel.wizard.Rejected):
                panel.execute("apply", fields, review)
            pin = self.scope[0]["kubeconfigSHA256"]
            self.scope[0]["kubeconfigSHA256"] = "e"*64
            with self.assertRaises(panel.wizard.Rejected):
                panel.execute("review", fields)
            self.scope[0]["kubeconfigSHA256"] = pin
            continuation = panel.execute("review", fields)
            self.assertIn("Проверено 0 из 9", continuation.details)
            self.assertIn("подтвердил", panel.execute("apply", fields, continuation))
            first, second = [cmd for cmd in self.calls if "apply" in cmd]
            self.assertEqual(first, second)

    def test_legacy_route_without_plan_allows_only_full_readback(self):
        def interrupted():
            raise TimeoutError

        fields = dict(self.fields, step=panel.STEPS["route"])
        with self.host():
            review = panel.execute("review", fields)
            scope = review.binding[2]
            with self.assertRaises(TimeoutError):
                panel.perform(self.root, scope, review, review, interrupted)
            with self.assertRaises(panel.wizard.Rejected):
                panel.execute("review", fields)
            self.assertIn("подтвердил", panel.execute("readback", fields))
            self.assertFalse(any("apply" in cmd or "--route-checkpoint" in cmd for cmd in self.calls))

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
        shutil.copyfile(panel.wizard.ROOT / "infra/teleport/route-checkpoint.py", self.route.with_name("route-checkpoint.py"))
        self.log = self.root / "seen"
        self.ca = self.root / "fixture.crt"
        self.ca.write_text("synthetic-public-ca\n")
        self.tool("tools/dev/preflight-public-hosts.sh", 'echo challenge >>"$SEEN"; exit "${ACME_EXIT:-91}"')
        for tool in ("openssl", "curl", "yq"):
            self.tool(tool, "exit 0")
        self.tool("helm", '''[[ "$HELM_KUBECONTEXT" == default && -z "${HELM_KUBEAPISERVER:-}" ]] || exit 81
case "$*" in
  "version --short") echo "${HELM_VERSION:-v4.2.4+g1234567}"; exit "${VERSION_EXIT:-0}" ;;
  "--namespace teleport list --filter ^teleport$ -o json") echo "$RELEASE"; exit "${HELM_EXIT:-0}" ;;
  *) echo forbidden-helm >>"$SEEN"; exit 80 ;;
esac''')
        self.tool("kubectl", '''case "$*" in
  "config current-context") echo default ;;
  *"get secrets,configmaps -l owner=helm,name=teleport -o name") echo "${HISTORY:-}"; exit "${HISTORY_EXIT:-0}" ;;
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
        receipt = result.stdout.decode().splitlines()[-2].split()[-1]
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
                     dict(HISTORY="secret/sh.helm.release.v1.teleport.v1"), dict(HISTORY_EXIT="1"),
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
  "get secrets,configmaps -l owner=helm,name=teleport -o name") echo "${HISTORY:-}"; exit "${HISTORY_EXIT:-0}" ;;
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
      revision=5
      if [[ -f "$objects/$kind.updated" ]]; then revision=6; fi
      if [[ "${FOREIGN:-}" == "$2" ]]; then echo "test-$kind 5 unknown"
      elif [[ "${RETIRING:-}" == "$2" ]]; then echo "test-$kind 5 route retiring"
      elif [[ "$kind" == service && -e "$(dirname "$SEEN")/changed" ]]; then echo "test-$kind 6 route"
      elif [[ "$kind" == certificate ]]; then echo "test-$kind $revision route issuer"
      else echo "test-$kind $revision route"; fi
    elif [[ "$kind" == clusterrole && "${FOREIGN_CLUSTER_ROLE:-}" == true ]]; then
      echo 'unknown-uid 3 unknown'
    elif [[ "$kind" != namespace && "$kind" != clusterrole* && ! -f "$objects/namespace" ]]; then
      echo forbidden-namespaced-read >>"$SEEN"; exit 81
    fi ;;
  "create namespace teleport --dry-run=client -o yaml")
    echo '{"kind":"Namespace","metadata":{"name":"teleport"}}' ;;
  "create secret generic teleport-host-internal-ca "*"--dry-run=client"*)
    jq -nc --rawfile ca "$(dirname "$SEEN")/fixture.crt" '{kind:"Secret", type:"Opaque",
      metadata:{name:"teleport-host-internal-ca",namespace:"teleport"}, data:{"ca.crt":($ca|@base64)}}' ;;
  "create --field-manager=kodex-teleport-route -f -"*|"apply --server-side --field-manager=kodex-teleport-route -f -"*)
    record=$(yq -o=json -I=0 '.' -)
    kind=$(jq -er '.kind | ascii_downcase' <<<"$record")
    if [[ "$1" == create ]]; then
      [[ ! -e "$objects/$kind" ]]
    else
      [[ -f "$objects/$kind" ]]
      jq -e --arg uid "test-$kind" '.metadata.uid==$uid and .metadata.resourceVersion=="5"' <<<"$record" >/dev/null
    fi
    echo "$1 $kind" >>"$SEEN"
    revision=5
    if [[ "$1" == apply && "$*" == *" -o json" ]]; then
      revision=6
      touch "$objects/$kind.updated"
    fi
    jq --arg uid "test-$kind" --arg rv "$revision" '.metadata.uid=$uid | .metadata.resourceVersion=$rv' \
      <<<"$record" >"$objects/$kind"
    if [[ "${LOSE_ON:-}" == "$kind" ]]; then exit 90; fi
    if [[ "$*" == *" -o json" ]]; then cat "$objects/$kind"; fi ;;
  "wait --for=condition=Ready certificate/teleport-tls --timeout=10m") ;;
  "get certificate teleport-tls -o json")
    jq --argjson observed "${OBSERVED:-null}" '.metadata.generation=3 |
      .status.conditions=[{"type":"Ready","status":"True","observedGeneration":$observed}]' "$objects/certificate" ;;
  "get service teleport-host -o json")
    jq '.spec.clusterIP="10.0.0.3"' "$objects/service" ;;
  "get "*" -o json")
    kind=${2%%/*}
    kind=${kind%%.*}
    case "$kind" in certificates|endpointslices|serverstransports) kind=${kind%s} ;; esac
    cat "$objects/$kind" ;;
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
        self.ca.write_text("synthetic-public-ca\n")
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

    def test_public_ping_cannot_confirm_another_backend_ca(self):
        self.route_tools()
        self.assertEqual(self.call("apply", direct=True, ACME_EXIT="0").returncode, 0)
        self.log.unlink()
        path = self.root / "objects/secret"
        secret = json.loads(path.read_bytes())
        secret["data"]["ca.crt"] = "d3JvbmctY2E="
        path.write_text(json.dumps(secret))
        for direct in (True, False):
            result = self.call("readback", direct=direct)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn(b"backend CA readback failed", result.stderr)
            self.assertNotIn(b"d3JvbmctY2E=", result.stderr + result.stdout)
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
            with self.assertRaisesRegex(panel.wizard.Rejected, "OPERATION_READBACK_REQUIRED"):
                panel.execute("review", self.fields)
            self.assertIn("подтвердил", panel.execute("readback", self.fields))
            self.assertEqual(self.log.read_text().splitlines(), writes)

    def test_wizard_checks_history_before_host_and_continuation(self):
        self.overrides = {}
        self.route_calls = []
        resume = self.fields | dict(step=panel.STEPS["resume"])
        root = self.window()
        with self.host():
            plan = panel.execute("review", self.fields)
            self.overrides = dict(REVISION="2")
            with self.assertRaises(panel.wizard.Rejected):
                panel.execute("apply", self.fields, plan)
            self.overrides = dict(HISTORY="configmap/sh.helm.release.v1.teleport.v1")
            with self.assertRaises(panel.wizard.Rejected):
                panel.execute("apply", self.fields, plan)
            self.assertFalse(any("apply" in cmd for cmd in self.calls))
            self.overrides = {}
            self.failure = True
            with self.assertRaises(TimeoutError):
                panel.execute("apply", self.fields, plan)
            for fields in (self.fields, resume):
                ui = panel.TeleportPanel(root)
                for name, value in fields.items():
                    ui.values[name].set(value)
                self.overrides = dict(RELEASE='[{"name":"teleport"}]')
                self.route_calls.clear()
                ui.action_buttons["review"].invoke()
                self.idle(ui)
                self.assertIsNone(ui.approved)
                self.assertEqual(self.route_calls, [("inventory", 1)])
                ui.close()
            self.assertEqual(len([cmd for cmd in self.calls if "apply" in cmd]), 1)
            self.assertIn("подтвердил", panel.execute("readback", self.fields))
            self.assertFalse(self.log.exists())

    def test_preexisting_route_does_not_confirm_partial_update_or_accept_changed_remainder(self):
        self.route_tools()
        self.assertEqual(self.call("apply", direct=True, ACME_EXIT="0").returncode, 0)
        self.log.unlink()
        with self.host(), patch.object(panel, "CA", self.ca):
            plan = panel.execute("review", self.fields)
            self.overrides = dict(LOSE_ON="certificate")
            with self.assertRaises(panel.wizard.Rejected):
                panel.execute("apply", self.fields, plan)
            self.overrides = {}
            with self.assertRaises(panel.wizard.Rejected):
                panel.execute("readback", self.fields)
            remainder = panel.execute("review", self.fields)
            self.assertIn("Проверено 2 из 9", remainder.details)
            self.ca.write_text("changed-ca")
            with self.assertRaises(panel.wizard.Rejected):
                panel.execute("apply", self.fields, remainder)
            self.ca.write_text("synthetic-public-ca\n")
            (self.root / "changed").touch()
            with self.assertRaises(panel.wizard.Rejected):
                panel.execute("review", self.fields)
            (self.root / "changed").unlink()
            self.assertEqual(self.log.read_text().splitlines(), ["challenge", "apply namespace", "apply certificate"])
            self.assertIn("подтвердил", panel.execute("apply", self.fields, remainder))
            writes = self.log.read_text().splitlines()
            self.assertEqual(len(writes), 11)
            self.assertEqual(writes.count("apply certificate"), 1)

    def test_wizard_resumes_only_owned_prefix_after_service_reply_loss(self):
        self.route_tools()
        root = self.window()

        def reopen():
            window = panel.TeleportPanel(root)
            for name, value in self.fields.items():
                window.values[name].set(value)
            return window

        def click(action, confirm=True):
            with patch("tkinter.messagebox.askokcancel", return_value=confirm):
                ui.action_buttons[action].invoke()
                self.idle(ui)

        with self.host(), patch.object(panel, "CA", self.ca):
            ui = reopen()
            click("review")
            original = ui.approved
            self.overrides = dict(LOSE_ON="service")
            click("apply")
            self.assertNotEqual(self.route_calls[-1][1], 0)
            ui.close()
            partial = self.log.read_text().splitlines()
            self.assertEqual(partial, ["challenge", "create namespace", "create certificate",
                                       "create secret", "create service"])
            checkpoint, = self.root.glob("teleport-route-*/plan.json")
            self.assertFalse(checkpoint.with_name("3.ack.json").exists())
            self.assertTrue(checkpoint.with_name("3.intent.json").exists())
            ui = reopen()
            self.overrides = {}
            click("readback")
            self.assertNotIn("подтвердил", ui.status.get())
            with self.assertRaises(panel.wizard.Rejected):
                panel.execute("apply", self.fields, original)
            for case in (dict(HISTORY="configmap/sh.helm.release.v1.teleport.v1"), dict(HISTORY_EXIT="1")):
                self.overrides = case
                click("review")
                self.assertIsNone(ui.approved)
                self.assertEqual(self.route_calls[-1], ("preflight", 1))
                self.assertEqual(self.log.read_text().splitlines(), partial)
            for case in (dict(RELEASE='[{"name":"teleport"}]'), dict(FOREIGN="service/teleport-host"),
                         dict(MISSING="service/teleport-host"), dict(MISSING="secret/teleport-host-internal-ca")):
                self.overrides = case
                with self.assertRaises(panel.wizard.Rejected):
                    panel.execute("review", self.fields)
            self.overrides = {}
            service = self.root / "objects/service"
            body = json.loads(service.read_bytes())
            for replacement in (dict(body, spec=dict(body["spec"], selector={"unsafe": "replacement"})),
                                dict(body, metadata=dict(body["metadata"], annotations={}))):
                service.write_text(json.dumps(replacement))
                with self.assertRaises(panel.wizard.Rejected):
                    panel.execute("review", self.fields)
            service.write_text(json.dumps(body))
            click("review")
            self.assertIn("Проверено 4 из 9", ui.status.get())
            click("apply", confirm=False)
            self.assertIsNotNone(ui.approved)
            tail = self.root / "objects/clusterrole"
            tail.write_text("{}")
            click("apply")
            self.assertIsNone(ui.approved)
            tail.unlink()
            self.assertEqual(self.log.read_text().splitlines(), partial)
            click("review")
            click("apply")
            self.assertIn("подтвердил", ui.status.get())
            self.assertTrue(checkpoint.with_name("3.ack.json").is_file())
            click("readback")
            self.assertIn("подтвердил", ui.status.get())
            self.assertEqual(self.log.read_text().splitlines(), partial + [
                "challenge", "create endpointslice", "create serverstransport", "create ingress",
                "create clusterrole", "create clusterrolebinding"])

    def test_wizard_uses_review_hash_only_for_apply(self):
        self.route_tools()
        with self.host(), patch.object(panel, "CA", self.ca):
            review = panel.execute("review", self.fields)
            self.assertIn("Проверены", panel.execute("apply", self.fields, review))
            self.assertEqual(self.route_calls[-2:], [("apply", 0), ("readback", 0)])
            self.assertEqual(self.log.read_text().splitlines().count("challenge"), 1)
