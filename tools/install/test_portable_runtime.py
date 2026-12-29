"""Синтетические проверки операций исполнения без обращения к установке."""

from contextlib import contextmanager
import json
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import portable_runtime as panel

CLUSTER = "11111111-1111-4111-8111-111111111111"
NAMESPACE = "22222222-2222-4222-8222-222222222222"
DEPLOYMENT = "33333333-3333-4333-8333-333333333333"
POD = "44444444-4444-4444-8444-444444444444"
HASH = "a" * 64
OLD = "1" * 40
NEW = "2" * 40


@contextmanager
def target(fields):
    yield {"context": fields["context"], "kubeconfig": "private-snapshot"}, ({"hash": HASH}, CLUSTER, NEW)


class RuntimeTest(unittest.TestCase):
    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.directory = Path(folder.name)
        binary = self.directory / "fixture"
        binary.write_bytes(b"synthetic")
        self.inputs = dict(directory=folder.name, context="k3d-kodex", source=folder.name, hot=folder.name,
                           binary=str(binary), previous=OLD, target=NEW)
        self.metadata = dict(metadata=dict(uid=NAMESPACE, labels={"kodex.dev/environment": "staging"}))
        self.info = dict(clusterUID=CLUSTER, namespaceUID=NAMESPACE, uid=DEPLOYMENT, status="PLANNED", planSHA256=HASH)
        self.queue = dict(self.info, previous=OLD, target=NEW, servingELF=HASH, template=HASH,
                          queueSHA256=HASH, pins=HASH, queuedNodes=3)
        self.effects = 0
        self.lost = False
        for stub in (patch.object(panel, "target", target),
                     patch.object(panel.wizard, "kubectl", return_value=self.metadata)):
            stub.start()
            self.addCleanup(stub.stop)

    def call(self, step, action="review", approved=None, **extra):
        return panel.execute(action, self.inputs | {"step": panel.STEPS[step]} | extra, approved)

    def queue_cli(self, config, argv, *_):
        self.assertEqual(config["kubeconfig"], "private-snapshot")
        self.assertEqual(argv[0], panel.QUEUED)
        if argv[-1] == "--inspect":
            return self.queue.copy()
        if argv[-1] == "--readback":
            return dict(self.queue, status="OBSERVED")
        self.assertEqual(argv[-3:-1], ["--reviewed-plan-sha256", HASH])
        self.effects += 1
        panel.wizard.write_json(argv[-1], dict(self.queue, status="DRAINED"))
        if self.lost:
            raise TimeoutError()
        return dict(status="PASS")

    def test_queue_recovery_pins_attempt_without_repeating_scale(self):
        with patch.object(panel, "run", self.queue_cli):
            approved = self.call("queue")
            self.assertIn("Заданий в очереди · 3", approved.details)
            self.lost = True
            with self.assertRaises(TimeoutError):
                self.call("queue", "apply", approved)
            with self.assertRaises(panel.wizard.Rejected):
                self.call("queue", "apply", approved)
            with self.assertRaises(panel.wizard.Rejected):
                self.call("queue", "readback", target=OLD)
            self.assertIn(NEW, self.call("queue", "readback"))
            self.assertIn("Повторный запуск не выполнялся", self.call("queue", "apply", approved))
            self.assertEqual(self.effects, 1)

    def test_queue_requires_review_and_exact_state(self):
        with patch.object(panel, "run", self.queue_cli):
            approved = self.call("queue")
            self.queue["queueSHA256"] = "b" * 64
            for ticket in (None, approved):
                with self.assertRaises(panel.wizard.Rejected):
                    self.call("queue", "apply", ticket)
            with self.assertRaises(panel.wizard.Rejected):
                self.call("queue", context="other")
            self.assertEqual(self.effects, 0)
            self.assertFalse(list(self.directory.glob("*.json")))

    def test_handoff_readback_requires_same_proof(self):
        plan = dict(self.info, leaderUID=POD, pods=[dict(uid=POD, startTicks=12), dict(uid=DEPLOYMENT, startTicks=24)])
        proof = dict(id=POD)

        def cli(config, argv, *_):
            self.assertEqual(argv[0].name, "runtime-leader-handoff.mjs")
            if "--inspect" in argv:
                return plan.copy()
            if "--readback" in argv:
                return dict(status="PASS", proofSHA256=panel.fingerprint(proof), id=POD, planSHA256=HASH)
            self.assertEqual(argv[-1], "OBSERVE-IDLE-RUNTIME-LEADER-HANDOFF")
            self.assertIn(HASH, argv)
            panel.wizard.write_json(argv[argv.index("--output") + 1], proof)
            self.effects += 1
            return dict(status="PASS")

        with patch.object(panel, "run", cli):
            approved = self.call("handoff")
            self.assertIn(POD, approved.details)
            self.assertIn("возвращено", self.call("handoff", "apply", approved))
            self.assertIn("возвращено", self.call("handoff", "readback"))
            path = next(self.directory.glob("*.proof.json"))
            panel.wizard.write_json(path, dict(id=CLUSTER), replace=True)
            with self.assertRaises(panel.wizard.Rejected):
                self.call("handoff", "readback")
            self.assertEqual(self.effects, 1)

    def test_component_requires_uid_and_exact_spec(self):
        deployment = dict(metadata=dict(uid=DEPLOYMENT), spec=dict(replicas=2))
        result = dict(deploymentUID=DEPLOYMENT, mode="ready", confirmed=True, activePods=2)
        with patch.object(panel.wizard, "kubectl", return_value=deployment), patch.object(panel, "run", return_value=result) as cli:
            with self.assertRaises(panel.wizard.Rejected):
                self.call("component", mode="Готовы", spec=HASH)
            cli.assert_not_called()
            self.assertIn("Активных Pod · 2", self.call("component", mode="Готовы", spec=""))
            self.assertEqual(json.loads(cli.call_args.kwargs["payload"]), dict(spec=deployment["spec"]))
            result["deploymentUID"] = CLUSTER
            with self.assertRaises(panel.wizard.Rejected):
                self.call("component", mode="Готовы", spec="")

    def test_pod_requires_host_owner_and_exact_revision(self):
        binding = dict(clusterUID=CLUSTER, namespaceUID=NAMESPACE, revisionDigest=HASH)
        path = self.directory / "binding.json"
        panel.wizard.write_json(path, binding)
        proof = dict(bindingSHA256=panel.fingerprint(binding), revisionDigest=HASH, podUID=POD, status="PASS")

        def cli(argv, *args, **kwargs):
            self.assertEqual(kwargs["kubeconfig"], "private-snapshot")
            panel.wizard.write_json(Path(argv[argv.index("--output") + 1]), proof)
            return ("Runtime Pod proof: " + panel.fingerprint(proof)).encode()

        with patch.object(panel.os, "geteuid", return_value=1000), patch.object(panel, "invoke") as denied:
            with self.assertRaises(panel.wizard.Rejected):
                self.call("pod", timeout="2000", binding=str(path))
            denied.assert_not_called()
        with patch.object(panel.os, "geteuid", return_value=0), patch.object(panel, "invoke", cli):
            self.assertIn(POD, self.call("pod", timeout="2000", binding=str(path)))
            proof["revisionDigest"] = "b" * 64
            with self.assertRaises(panel.wizard.Rejected):
                self.call("pod", timeout="2000", binding=str(path))

    def test_database_reads_use_native_cli_and_closed_projection(self):
        # Подменяется только psql. Схему запроса и отсутствие содержимого проверяет настоящий CLI.
        stub = self.directory / "psql"
        stub.write_text("""#!/bin/sh
[ -z "$PGOPTIONS" ] && [ -z "$PRIVATE_CANARY" ] || exit 4
case "$*" in
  *runtime-continuation-content-readback.sql*) echo '{"version":1,"kind":"RUNTIME_CONTINUATION_CONTENT_READBACK","status":"OBSERVED","organizationRef":"org_12345678","runRef":"run_12345678","revisionRef":"rev_12345678","revisionVersion":1,"sessionRef":"ses_12345678","turnRef":"trn_12345678","attempt":1,"role":"USER","bytes":12,"codepoints":8,"trimEmpty":false,"hasNUL":false,"validUTF8":true,"noticeCount":1,"noticeContentMatches":true,"noticeDigestMatches":true}' ;;
  *managed-mcp-health-readback.sql*) echo '{"connectionRef":"con_12345678","agentRef":"agt_12345678","expectedConnectionVersion":1,"observedAt":"2026-01-01T00:00:00Z","connectionState":null,"definitionVersion":null,"connectionVersion":null,"requiredGrantCount":2,"matchedGrantCount":0,"receipts":[],"scopeFound":false,"connectionVersionMatches":false,"connectionEnabled":false,"connectionActive":false,"agentEnabled":false,"definitionReady":false,"credentialConfigured":false,"freshHealthReceipt":false,"refreshEligible":false,"pendingChainComplete":false,"pendingWithinWindow":false}' ;;
  *) exit 5 ;;
esac
""")
        stub.chmod(0o700)
        refs = {"organization-ref": "org_12345678", "run-ref": "run_12345678", "revision-ref": "rev_12345678",
                "revision-version": "1", "revision-digest": HASH, "session-ref": "ses_12345678",
                "turn-ref": "trn_12345678", "attempt": "1"}
        grants = {"connection-ref": "con_12345678", "agent-ref": "agt_12345678", "connection-version": "1",
                  "resolve-ref": "res_12345678", "resolve-version": "1", "query-ref": "qry_12345678", "query-version": "1"}
        env = dict(PATH=str(self.directory) + os.pathsep + os.environ["PATH"], PGHOST="/synthetic", PGUSER="test",
                   PGDATABASE="fixture", PGOPTIONS="private", PRIVATE_CANARY="do-not-forward")
        with patch.dict(os.environ, env, clear=True):
            self.assertIn("Уведомлений · 1", self.call("continuation", **refs))
            self.assertIn("CURRENT_SCOPE_NOT_FOUND", self.call("mcp", **grants))
            os.environ["PGHOST"] = "unencrypted.invalid"
            with self.assertRaises(panel.subprocess.CalledProcessError):
                self.call("continuation", **refs)
            with self.assertRaises(panel.wizard.Rejected):
                self.call("mcp", "apply", **grants)

    def test_denial_stops_before_operation(self):
        self.metadata["metadata"]["labels"]["kodex.dev/environment"] = "production"
        with patch.object(panel, "run") as cli:
            for step in ("handoff", "queue", "pod"):
                with self.assertRaises(panel.wizard.Rejected):
                    self.call(step)
            cli.assert_not_called()
