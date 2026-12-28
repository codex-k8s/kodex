"""Штатные три CLI с изолированной подменой Kubernetes и проверкой журнала мастера."""

from contextlib import contextmanager
from datetime import datetime, timedelta, timezone
import json
import os
from pathlib import Path
import re
import sys
import uuid
from unittest.mock import patch

import portable_sessions as panel
from test_portable_kubernetes import DesktopFixture

KUBECTL = r"""
from pathlib import Path
import json, sys, uuid
root = Path(__file__).parent
args = sys.argv[1:]
op = next(i for i,s in enumerate(args) if s in ("create", "get", "exec", "patch", "rollout"))
action = args[op]
if action == "create":
    obj = json.load(sys.stdin)
    meta = obj["metadata"]
    meta.update(uid=str(uuid.uuid4()), generation=1, resourceVersion="1")
    if obj["kind"] == "Secret":
        obj = dict(metadata=meta, immutable=obj["immutable"])
    obj["status"] = dict(readyReplicas=1, observedGeneration=1,conditions=[dict(type="Ready",status="True")])
    path = root / (("secret" if obj.get("immutable") and "kind" not in obj else obj["kind"].lower()) + "-" + meta["name"])
    with path.open("x") as stream:
        json.dump(obj,stream)
elif action == "exec":
    assert args[op+1]=="proxy-session-store-0" and args[-3:]==["sh","/config/ops.sh","backup"]
    sys.stdout.buffer.write(b"REDIS-private-test")
elif action == "rollout":
    assert args[op+1] == "status"
else:
    kind,name=args[op+1:op+3]
    path=root/(kind.lower()+"-"+name)
    if not path.exists() and "--ignore-not-found" in args:
        sys.exit(0)
    obj=json.loads(path.read_text())
    if action=="get":
        if args[-1]=="jsonpath={.metadata}":
            obj=obj["metadata"]
        elif args[-1]=="jsonpath={.immutable}":
            obj=obj["immutable"]
        print(json.dumps(obj))
    else:
        changes=json.loads(Path(args[-1].split("=")[-1]).read_text())
        for change in changes:
            parent=obj
            *fields,key=change["path"].split("/")[1:]
            for field in fields:
                parent=parent[int(field) if field.isnumeric() else field]
            if change["op"]=="test":
                assert parent[key]==change["value"]
            else:
                parent[key]=change["value"]
        path.write_text(json.dumps(obj))
"""


class SessionTests(DesktopFixture):
    def setUp(self):
        super().setUp()
        cli = self.root / "kubectl"
        cli.write_text("#!" + sys.executable + "\n" + KUBECTL)
        cli.chmod(0o700)
        self.enterContext(patch.dict(os.environ, {"PATH": str(self.root) + ":" + os.environ["PATH"]}))
        self.fields = dict(context="k3d-synthetic", kubeconfig=str(self.root/"kube"), directory=str(self.root))
        self.cluster = str(uuid.uuid4())
        self.namespace = str(uuid.uuid4())
        @contextmanager
        def target(fields):
            yield self.fields, ({}, self.cluster, "a"*40)
        self.enterContext(patch.object(panel, "target", target))
        self.labels = {"kodex.dev/environment": "staging", "app.kubernetes.io/part-of":"kodex"}
        for name, value in (("kube-system", self.cluster), ("kodex-system", self.namespace)):
            self.save("namespace", name, dict(kind="Namespace",metadata=dict(name=name, uid=value, labels=self.labels)))
        self.pod = dict(metadata=dict(uid=str(uuid.uuid4()),resourceVersion="1"),
                        status=dict(conditions=[dict(type="Ready",status="True")]))
        self.save("pod", panel.POD, self.pod)

    def save(self, kind, name, value):
        (self.root / (kind + "-" + name)).write_text(json.dumps(value))

    def deployment(self, name):
        metadata = dict(name=name, uid=str(uuid.uuid4()), resourceVersion="1", namespace=panel.NAMESPACE,
                        labels=self.labels, generation=1)
        container = dict(name=name, image="unchanged", env=[])
        if name == "oauth2-control-center":
            source = (panel.wizard.ROOT/"tools/release/proxy-session-store.mjs").read_text()
            container.update(image=re.search(r'quay.io/oauth2-proxy/[^"]+', source)[0],
                             args=["--cookie-expire=8h","--cookie-refresh=1h","--provider=keycloak-oidc",
                                   "--cookie-secure=true","--cookie-httponly=true"])
        return dict(apiVersion="apps/v1",kind="Deployment",metadata=metadata,
                    spec=dict(replicas=2,strategy=dict(type="RollingUpdate",rollingUpdate=dict(maxUnavailable=0,maxSurge=1)),
                              template=dict(spec=dict(containers=[container]))),
                    status=dict(observedGeneration=1,updatedReplicas=2,availableReplicas=2,replicas=2))

    def apply(self, step):
        self.fields["step"] = panel.STEPS[step]
        plan = panel.execute("review", self.fields)
        self.fields.update(review_file=str(self.root/(plan.binding[-1]+".review.json")))
        return panel.execute("apply", self.fields, plan)

    def test_create_and_cutover_wait_for_readback_with_exact_uid(self):
        self.assertIsInstance(self.apply("install"), panel.Pending)
        path = self.root/"statefulset-proxy-session-store"
        actual = json.loads(path.read_text())
        self.save("statefulset", "proxy-session-store", dict(actual,metadata=dict(actual["metadata"], uid=str(uuid.uuid4()))))
        with self.assertRaises(panel.wizard.Rejected):
            panel.execute("readback", self.fields)
        path.write_text(json.dumps(actual))
        self.assertIn("Готовность", panel.execute("readback", self.fields))
        name = "oauth2-control-center"
        self.save("deployment", name, self.deployment(name))
        self.assertIsInstance(self.apply("cutover"), panel.Pending)
        self.assertIn("всех реплик", panel.execute("readback", self.fields))

    def test_fresh_profile_only_installs(self):
        self.labels.pop("kodex.dev/environment")
        self.save("namespace","kodex-system",dict(kind="Namespace",metadata=dict(name="kodex-system",uid=self.namespace,labels=self.labels)))
        with self.assertRaises(panel.wizard.Rejected):
            self.apply("install")
        self.assertIsInstance(self.apply("fresh"), panel.Pending)
        self.assertIn("Готовность", panel.execute("readback", self.fields))

    def test_backup_cannot_switch_pod_and_verifies_private_copy(self):
        self.fields["step"] = panel.STEPS["backup"]
        review = panel.execute("review",self.fields)
        self.pod["metadata"]["uid"] = str(uuid.uuid4())
        self.save("pod",panel.POD,self.pod)
        with self.assertRaises(panel.wizard.Rejected):
            panel.execute("apply", self.fields, review)
        self.assertFalse(list(self.root.glob("*.rdb")))
        message = self.apply("backup")
        self.assertNotIn("REDIS", message)
        self.assertIn(".rdb",panel.execute("readback", self.fields))
        next(self.root.glob("*.rdb")).write_bytes(b"REDIS-altered")
        with self.assertRaises(panel.wizard.Rejected):
            panel.execute("readback", self.fields)

    def test_cookie_and_websocket_window_retirement(self):
        name = "oauth2-control-center-auth"
        self.save("middleware", name, dict(apiVersion="traefik.io/v1alpha1",kind="Middleware",
                  metadata=dict(name=name,namespace=panel.NAMESPACE,uid=str(uuid.uuid4()),resourceVersion="1"),
                  spec=dict(forwardAuth=dict(address="http://oauth2-control-center.kodex-system.svc.cluster.local/oauth2/auth",
                     trustForwardHeader=True, authResponseHeaders=["X-Auth-Request-User","X-Auth-Request-Email","X-Auth-Request-Groups"]))))
        self.assertIn("cookies", self.apply("cookies"))
        name = "control-api-gateway"
        self.save("deployment", name, self.deployment(name))
        self.fields["until"] = (datetime.now(timezone.utc)+timedelta(hours=1)).strftime("%Y-%m-%dT%H:%M:%SZ")
        self.assertIn("реплик", self.apply("window"))
        self.assertIn("реплик", self.apply("retire"))
        with self.assertRaises(panel.wizard.Rejected):
            self.apply("window")

    def test_lost_ack_recovers_by_saved_plan_and_exact_file_only(self):
        run = panel.run
        def lost(*args):
            run(*args)
            raise TimeoutError
        with patch.object(panel, "run", side_effect=lost), self.assertRaises(TimeoutError):
            self.apply("backup")
        review = panel.execute("review", self.fields)
        with self.assertRaises(panel.wizard.Rejected):
            panel.execute("apply", self.fields, review)
        path = Path(self.fields["review_file"])
        other = self.root / ("sessions-backup-" + uuid.uuid4().hex + ".review.json")
        panel.wizard.write_json(other, panel.wizard.read_json(path))
        with self.assertRaises(panel.wizard.Rejected):
            panel.execute("readback", dict(self.fields, review_file=str(other)))
        self.assertIn("подтвердил", panel.execute("readback", self.fields))
        self.assertIn("не выполнялся", panel.execute("apply", self.fields, review))
        self.assertEqual(len(list(self.root.glob("*.rdb"))), 1)

    def test_tk_cancel_and_denied_access(self):
        dialog = panel.SessionPanel(self.window(), self.fields["context"], self.fields["kubeconfig"])
        dialog.values["directory"].set(str(self.root))
        dialog.values["step"].set(panel.STEPS["backup"])
        dialog.start("review")
        self.idle(dialog)
        self.assertIn("RDB",dialog.status.get())
        with patch("tkinter.messagebox.askokcancel",return_value=False):
            dialog.start("apply")
        self.assertFalse(list(self.root.glob("*.rdb")))
        with patch.object(panel.wizard,"kubectl",side_effect=PermissionError), self.assertRaises(PermissionError):
            self.apply("backup")
