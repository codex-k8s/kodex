"""Два синтетических кластера. Ни один исполнитель не обращается к настоящим службам."""

from contextlib import contextmanager
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest
from unittest.mock import patch

import portable_public_edge as panel
from test_portable_kubernetes import DesktopFixture

SOURCE = "11111111-1111-4111-8111-111111111111"
EDGE = "22222222-2222-4222-8222-222222222222"
HASH = "a" * 64


@contextmanager
def target(fields):
    name = fields["context"]
    hashes = dict(kubeconfigSHA256="d" * 64, resolvedKubeconfigSHA256="b" * 64)
    yield dict(context=name, kubeconfig="snapshot-" + name), (hashes, SOURCE if name == "kodex" else EDGE, "a"*40)


class EdgeTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.folder = Path(temp.name)
        self.fields = dict(context="kodex", uid=SOURCE, entry="external", edgeuid=EDGE, directory=temp.name,
                           kubeconfig=str(self.folder / "source"), edgeconfig=str(self.folder / "external"),
                           namespace="gateway", deployment="traefik", role="traefik", config=str(self.folder / "config"),
                           node="k3d-other-server-0", plan="", journal="", peers="", boot="")
        self.root = self.folder / "edge/plan.json"
        self.effects = []
        self.pin = HASH
        self.lost = False
        for stub in (patch.object(panel, "target", target),
                     patch.object(panel, "invoke", side_effect=self.cli)):
            stub.start()
            self.addCleanup(stub.stop)

    def cli(self, argv, timeout, *, kubeconfig, **kwargs):
        def arg(key):
            return argv[argv.index(key) + 1]

        if argv[0] == "bash":
            self.assertEqual(kubeconfig, "snapshot-external")
            mode = arg("--mode")
            if mode == "preflight":
                return json.dumps(dict(pin=self.pin, deployment=dict(uid="controller"), role=dict(uid="role"))).encode()
            if mode == "apply":
                self.assertEqual(arg("--reviewed-state-sha256"), self.pin)
                self.effects.append(mode)
            return b"ok"
        tool = Path(argv[1]).stem
        if tool == "edge-boot-recovery":
            self.assertNotIn("--source-kubeconfig-snapshot", argv)
        else:
            self.assertEqual(arg("--source-kubeconfig-snapshot"), "snapshot-kodex")
            self.assertEqual(arg("--source-connection-sha256"), panel.fingerprint(
                [self.fields["kubeconfig"], "kodex", "d" * 64, "b" * 64]))
        output = Path(arg("--output"))
        if tool == "edge-plan":
            self.assertEqual(arg("--cluster-pair-sha256"), panel.fingerprint([EDGE, SOURCE]))
        if tool == "edge-plan" or argv[2] == "plan":
            if tool == "edge-plan":
                self.assertEqual(arg("--kodex-kubeconfig"), self.fields["kubeconfig"])
                data = dict(schema="kodex.public-edge-plan/v2", context="external", clusterUID=EDGE,
                            source=dict(clusterUID=SOURCE, context="kodex", kubeconfig=self.fields["kubeconfig"]),
                            config=dict(platformHost="test.example", oidcHost="oidc.example", relayPorts=[8100, 8101],
                                        bridgeIP="192.0.2.1", backendIP="127.0.0.1", allowedPeers=["192.0.2.2"],
                                        namespace="gateway"))
                if "--edge-node" in argv:
                    data["edgeNode"] = dict(name=arg("--edge-node"))
                else:
                    self.assertEqual(kubeconfig, "snapshot-external")
                output.mkdir()
                output = output / "plan.json"
            elif tool == "edge-rebind":
                data = dict(sourcePlan=arg("--source-plan"), sourceJournal=arg("--source-journal"),
                            sourceSHA256=panel.fingerprint(panel.load(self.root)), peers=[dict(peerIP="192.0.2.3")])
            else:
                data = dict(peerPlan=arg("--peer-plan"), peerPlanSHA256=panel.fingerprint(panel.load(Path(arg("--peer-plan")))))
            panel.wizard.write_json(output, data)
            return json.dumps(dict(status="PASS", phase="PLAN_ONLY", planSHA256=panel.fingerprint(data))).encode()
        mode = argv[2]
        if mode in ("readback", "rollback-readback"):
            self.assertNotIn("--approved-plan-sha", argv)
        else:
            self.assertEqual(arg("--approved-plan-sha"), panel.fingerprint(panel.load(Path(arg("--plan")))))
            self.effects.append(mode)
        self.assertFalse(output.exists())
        panel.wizard.write_json(output, dict(status="PASS"))
        if mode == "apply" and self.lost:
            raise TimeoutError()
        phase = "EDGE_REMOVED" if mode.startswith("rollback") else panel.PHASES[tool.removeprefix("edge-")]
        return json.dumps(dict(status="PASS", phase=phase)).encode()

    def call(self, step, action="review", approval=None):
        return panel.execute(action, dict(self.fields, step=panel.STEPS[step]), approval)

    def test_graph(self):
        for step in ("bootstrap", "plan", "apply", "recover", "peer-plan", "rebind", "boot-plan", "boot", "reconcile"):
            review = self.call(step)
            if step not in panel.PLANS:
                self.call(step, "apply", review)
                self.call(step, "readback")
        self.assertEqual(self.effects, ["apply", "apply", "recover", "apply", "apply", "reconcile"])

    def test_lost_reply_and_rollback_proof(self):
        self.fields["node"] = ""
        self.call("plan")
        approval = self.call("apply")
        self.lost = True
        with self.assertRaises(TimeoutError):
            self.call("apply", "apply", approval)
        with self.assertRaises(panel.wizard.Rejected):
            self.call("apply", "apply", approval)
        self.call("apply", "readback")
        self.call("rollback", "apply", self.call("rollback"))
        self.call("rollback", "readback")
        self.assertEqual(self.effects, ["apply", "rollback"])

    def test_roles_and_plan_drift(self):
        approval = self.call("bootstrap")
        self.pin = "b" * 64
        with self.assertRaises(panel.wizard.Rejected):
            self.call("bootstrap", "apply", approval)
        self.call("plan")
        approval = self.call("apply")
        plan = panel.load(self.root)
        plan["config"]["relayPorts"] = [9001, 9002]
        panel.wizard.write_json(self.root, plan, replace=True)
        with self.assertRaises(panel.wizard.Rejected):
            self.call("apply", "apply", approval)
        self.assertFalse(self.effects)

    def test_denied_and_wrong_clusters(self):
        with patch.object(panel, "invoke", side_effect=PermissionError()):
            with self.assertRaises(PermissionError):
                self.call("plan")
        self.fields["edgeuid"] = SOURCE
        with self.assertRaises(panel.wizard.Rejected):
            self.call("plan")
        self.assertFalse(self.effects)

    @unittest.skipUnless(shutil.which("jq"), "requires jq")
    def test_bootstrap_refuses_replaced_role_before_download(self):
        cli = panel.wizard.ROOT / "infra/public-ingress/bootstrap.sh"
        kube = self.folder / "kubectl"
        kube.write_text("""#!/bin/sh
case "$*" in
 'config current-context') echo edge;;
 '-n gateway get deployment traefik -o json')
 echo '{"metadata":{"uid":"controller","resourceVersion":"1"},"spec":{"template":{"spec":{"serviceAccountName":"traefik","containers":[{}]}}}}';;
 'get clusterrole traefik -o json') echo '{"metadata":{"uid":"role","resourceVersion":"2"}}';;
 *) exit 5;;
esac
""")
        kube.chmod(0o700)
        curl = self.folder / "curl"
        curl.write_text('#!/bin/sh\ntouch "$HOME/downloaded"\nexit 1\n')
        curl.chmod(0o700)

        def run(mode, *args):
            return subprocess.run(["bash", str(cli), "--context", "edge", "--namespace", "gateway",
                                   "--deployment", "traefik", "--cluster-role", "traefik", "--mode", mode, *args],
                                  env={"HOME": str(self.folder), "PATH": str(self.folder) + ":" + os.environ["PATH"]},
                                  capture_output=True, timeout=5)

        check = run("preflight")
        self.assertEqual(check.returncode, 0)
        data = json.loads(check.stdout.splitlines()[0])
        self.assertEqual(data["deployment"]["uid"], "controller")
        self.assertNotEqual(run("apply", "--reviewed-state-sha256", HASH).returncode, 0)
        self.assertFalse((self.folder / "downloaded").exists())


class LocalOperationsDialogTest(DesktopFixture):
    def test_invalidate_review_and_cancel_before_effect(self):
        import portable_api_access as api
        import portable_local_cache as cache
        import portable_local_secret as secrets
        import portable_local_transition as transition
        import portable_node_cache as nodes
        import portable_runtime as runtime

        root = self.window()
        for module, dialog_type in ((panel, panel.PublicEdgePanel), (api, api.ApiAccessPanel),
                                    (cache, cache.LocalCachePanel), (nodes, nodes.NodeCachePanel),
                                    (transition, transition.LocalTransitionPanel), (secrets, secrets.LocalSecretPanel),
                                    (runtime, runtime.RuntimePanel)):
            with self.subTest(panel=dialog_type.__name__):
                dialog = dialog_type(root, "fixture", "fixture")
                dialog.window.withdraw()
                try:
                    for step in module.STEPS.values():
                        dialog.values["step"].set(step)
                        self.assertTrue(dialog.action_buttons["apply"].instate(["disabled"]))
                    dialog.values["step"].set(next(iter(module.STEPS.values())))
                    review = nodes.Plan("synthetic", "Синтетический план", (), ("Строка",))
                    with patch.object(dialog, "execute", return_value=review) as execute, \
                            patch("tkinter.messagebox.askokcancel", return_value=False) as confirm:
                        dialog.action_buttons["review"].invoke()
                        self.idle(dialog)
                        self.assertEqual(dialog.approved, review)
                        dialog.action_buttons["apply"].invoke()
                        self.assertEqual(confirm.call_args.kwargs["default"], "cancel")
                        execute.assert_called_once()
                        dialog.values["directory"].set(str(self.root))
                        self.assertIsNone(dialog.approved)
                        self.assertTrue(dialog.action_buttons["apply"].instate(["disabled"]))
                finally:
                    dialog.window.destroy()
