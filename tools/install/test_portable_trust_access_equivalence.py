"""Проверка политики API и перехода билетов WebSocket с двумя независимыми запусками исполнителя."""

from datetime import datetime, timedelta, timezone
import hashlib
import json
import os
import shutil
import subprocess
import sys
import unittest
from unittest.mock import patch

import yaml
import portable_api_access as api
import portable_sessions as sessions
from test_portable_trust_fixture import BASE, CLIENT, CONTEXT, DesktopPair
from test_portable_trust_equivalence import uid, write

GATEWAY = "control-api-gateway"
POLICY = "control-plane-kubernetes-api-current"
CLI = "tools/deploy/kubernetes-api-egress.sh"
POLICY_ARGS = ["--context", CONTEXT, "--namespace", "kodex-system", "--policy", POLICY,
               "--pod-selector", "app.kubernetes.io/name=control-plane"]
MUTATION = BASE / "effect"

STUB = CLIENT + r'''
if a == ["get","service","kubernetes","-n","default","-o","json"]:
    if mode == "broken":
        print("private-diagnostic")
        print("private-diagnostic", file=sys.stderr)
        sys.exit(7)
    emit(dict(spec=dict(clusterIP="10.43.0.1",ports=[dict(protocol="TCP",port=443)])))
if a == ["get","endpointslice","-n","default","-l","kubernetes.io/service-name=kubernetes","-o","json"]:
    items = [dict(addresses=["10.42.0.1"],conditions=dict(ready=mode!="drift")),
             dict(addresses=["10.42.0.9"],conditions=dict(ready=False))]
    emit(dict(items=[dict(addressType="IPv4",endpoints=items,ports=[dict(port=6443)])]))
effect = root / "effect"
name = "control-plane-kubernetes-api-current"
if a == ["-n",ns,"get","networkpolicy",name,"--ignore-not-found","-o","json"]:
    emit("")
if a == ["get","networkpolicy",name,"-n",ns,"-o","name"] and effect.exists():
    emit("networkpolicy.networking.k8s.io/" + name)
if a[:-1] == ["apply","--server-side","--dry-run=server","-f"]:
    permission()
    (root/"preview").write_bytes(Path(a[-1]).read_bytes())
    emit("")
if a[:-1] == ["apply","--server-side","--field-manager=kodex-kubernetes-api-egress","-f"]:
    permission()
    if effect.exists():
        fail()
    effect.write_bytes(Path(a[-1]).read_bytes())
    emit("networkpolicy.networking.k8s.io/" + name + " serverside-applied")
if a[:-1] == ["diff","-f"] and effect.read_bytes() == Path(a[-1]).read_bytes():
    emit("")
gateway = "control-api-gateway"
target = root / "target"
if a == ["get","deployment",gateway,"-n",ns,"-o","json"]:
    emit(target.read_text())
if a[:2] == ["--namespace",ns]:
    permission()
    d = json.loads(target.read_bytes())
    if a[2:] == ["get","deployment",gateway,"-o","json"]:
        if mode == "drift":
            d["status"]["availableReplicas"] = 0
        emit(d)
    if a[2:-1] == ["patch","deployment",gateway,"--type=json","--patch-file"]:
        p = json.loads(Path(a[-1]).read_bytes())
        if len(p)!=5 or effect.exists():
            fail()
        for row in p:
            keys = row["path"].split("/")[1:]
            obj = d
            for key in keys[:-1]:
                obj = obj[int(key)] if isinstance(obj,list) else obj[key]
            if row["op"]=="test" and obj[keys[-1]] == row["value"]:
                continue
            if row["op"]!="add" or row["path"] not in ("/spec/template/spec/containers/0/env","/metadata/annotations"):
                fail()
            obj[keys[-1]] = row["value"]
        target.write_text(json.dumps(d))
        effect.write_text(json.dumps(p))
        emit("")
    if a[2:] == ["rollout","status","deployment/"+gateway,"--timeout=180s"] and effect.exists():
        emit("")
fail()
'''


@unittest.skipUnless(os.environ.get("DISPLAY"), "Xvfb required")
class AccessEquivalence(DesktopPair, unittest.TestCase):
    def test_api(self):
        mounts = []
        for name in ("bash", "jq", "yq", "sha256sum", "cut", "mktemp", "rm"):
            mounts.extend(("--ro-bind", shutil.which(name), BASE / name))
        self.sandbox(__file__, "api", STUB, mounts)

    def test_window(self):
        self.sandbox(__file__, "window", STUB)

    def test_retire(self):
        self.sandbox(__file__, "retire", STUB)

    def reject(self, args):
        for mode in ("deny", "drift"):
            self.mode(mode)
            if mode=="drift" and args[0]=="bash":
                result=subprocess.run(args, capture_output=True, timeout=15)
                self.assertEqual(result.returncode,5)
                self.assertIn(b"no exact ready IPv4 path",result.stderr)
            else:
                message=self.cli(args, ok=False)
                if args[0]=="bash":
                    self.assertIn("failed at validate (exit 1)",message)
            self.assertEqual((BASE / "denied").exists(), mode == "deny")
            self.mode(mode)
            self.assertIn("Проверьте права", self.invoke("review"))
            self.assertEqual((BASE / "denied").exists(), mode == "deny")
            self.assertFalse(MUTATION.exists())
            self.assertTrue(self.button("apply").instate(("disabled",)))
        self.mode("ready")

    def policy(self):
        self.fill("Ожидаемый UID kube-system", uid(1))
        self.fill("Планы и журнал (0700)", self.folder)
        command = lambda mode: ["bash", CLI, mode, *POLICY_ARGS]
        self.reject(command("validate"))
        self.mode("broken")
        failed=subprocess.run(command("render"),capture_output=True,timeout=15)
        self.assertEqual(failed.returncode,7)
        self.assertEqual(failed.stdout,b"")
        self.assertEqual(failed.stderr,b"Kubernetes API egress request failed at service (exit 7)\n")
        self.mode("ready")
        self.assertEqual(self.cli(command("validate")), "Kubernetes API egress policy passed server-side validation\n")
        raw = self.cli(command("render"))
        sha = hashlib.sha256(raw.encode()).hexdigest()
        flags = command("apply") + ["--reviewed-render-sha256", sha]
        self.assertIn("owner approval", self.cli(flags, ok=False))
        self.assertIn("недоступна без допуска", self.invoke("review"))
        self.assertTrue(self.button("apply").instate(("disabled",)))
        with patch.dict(os.environ, KODEX_OWNER_APPROVED="true"):
            self.assertEqual(self.cli(flags), "networkpolicy.networking.k8s.io/" + POLICY + " serverside-applied\n")
            self.assertEqual(MUTATION.read_text(), raw)
            self.assertIn(POLICY, self.cli(command("readback")))
            MUTATION.unlink()
            message = self.invoke("review")
            self.assertIn("10.42.0.1", message)
            self.assertNotIn("10.42.0.9", message)
            self.assertEqual((BASE / "preview").read_text(), raw)
            self.invoke("apply", False)
            self.assertFalse(MUTATION.exists())
            self.assertIn("Применение и проверка завершены", self.invoke("apply", True))
            self.assertEqual(MUTATION.read_text(), raw)
            self.assertIn("Состояние подтверждено", self.invoke("readback"))
        policy = yaml.safe_load(raw)
        self.assertEqual(policy["metadata"]["name"], POLICY)
        self.assertEqual([rule["to"] for rule in policy["spec"]["egress"]],
                         [[dict(ipBlock=dict(cidr=ip+"/32"))] for ip in ("10.43.0.1", "10.42.0.1")])

    def tickets(self):
        step = sys.argv[1]
        cutoff = (datetime.now(timezone.utc) + timedelta(hours=2)).strftime("%Y-%m-%dT%H:%M:%SZ")
        until = "retire" if step == "retire" else cutoff
        labels = {"app.kubernetes.io/part-of":"kodex","kodex.dev/environment":"staging"}
        target = dict(apiVersion="apps/v1", kind="Deployment",
                      metadata=dict(name=GATEWAY, namespace="kodex-system", uid=uid(4), resourceVersion="7",
                                    generation=2, labels=labels),
                      spec=dict(replicas=2,strategy=dict(type="RollingUpdate",rollingUpdate=dict(maxUnavailable=0,maxSurge=1)),
                                template=dict(spec=dict(containers=[dict(name=GATEWAY,env=[dict(name="OTHER",value="ok")])]))),
                      status=dict(observedGeneration=2, updatedReplicas=2,availableReplicas=2,replicas=2))
        path = write(BASE / "target", target)
        self.fill("Операция", sessions.STEPS[step])
        self.fill("Личный каталог (0700)", self.folder)
        if step == "window":
            self.fill("Срок окна в UTC (ГГГГ-ММ-ДДTчч:мм:ссZ)", until)
        command = ["node", "tools/release/websocket-transition.mjs", "--context", CONTEXT,
                   "--until", until, "--reviewed-plan-sha256"]
        self.reject(command + ["inspect"])
        plan = json.loads(self.cli(command + ["inspect"]))
        self.assertEqual(plan["retirement"], step == "retire")
        self.assertEqual(plan["uid"], uid(4))
        approved = command + [plan["planSHA256"], "--confirm", "WS_TICKET_TRANSITION"]
        self.assertEqual(json.loads(self.cli(approved))["status"], "PASS")
        after, effect = path.read_bytes(), MUTATION.read_bytes()
        MUTATION.unlink()
        write(path, target)
        self.assertIn(plan["planSHA256"], self.invoke("review"))
        self.invoke("apply", False)
        self.assertFalse(MUTATION.exists())
        self.assertIn("готовность всех реплик", self.invoke("apply", True))
        self.assertEqual(path.read_bytes(), after)
        self.assertEqual(MUTATION.read_bytes(), effect)
        review, = self.folder.glob("*.review.json")
        self.fill("Файл проверки для сверки", review)
        self.assertIn("готовность всех реплик", self.invoke("readback"))
        write(path, target)
        self.assertIn("Проверьте права", self.invoke("readback"))


if __name__ == "__main__":
    case = AccessEquivalence()
    case.prepare()
    if sys.argv[1] == "api":
        case.open("Доступ к API…", "Вход и сеть", api, case.policy)
    else:
        case.open("Сеансы и вход…", "Выпуск", sessions, case.tickets)
    print("PASS")
