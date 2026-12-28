"""Замена исходников вместе с кэшем, потеря ответа и план обратного перехода."""

import json
import os
import subprocess
import unittest

import portable_change_delivery as panel
from test_portable_change_fixture import ChangePair
from test_portable_trust_fixture import BASE, CLIENT, CONTEXT
from test_portable_trust_equivalence import write

ROOT = BASE / "delivery"
CURRENT = BASE / "deployment"
CHANGES = BASE / "patches"
PREVIEW = BASE / "preview"
CONSOLE = BASE / "console"
CLI = ["node", "tools/release/frontend-dependency-transition.mjs"]
SETUP = r'''
import {fixture} from "./tools/release/fixtures/frontend-dependency-synthetic.mjs";
console.log(JSON.stringify(fixture("/fixture/delivery")));
'''
STUB = CLIENT + r'''
path=root/"deployment"
component="staff-control-center"
d=json.loads(path.read_bytes())
if a==["get","deployment",component,"-n",ns,"-o","json"]:
    permission()
    emit(d)
if a==["get","deployments","-n",ns,"-o","json"]:
    other=dict(metadata=dict(name="control-api-gateway",uid="neighbor"),spec=dict(replicas=2 if mode=="drift" else 1))
    emit(dict(items=[d,other]))
if a[:7]==["patch","deployment",component,"-n",ns,"--type=json","-p"]:
    patch=json.loads(a[7])
    if len(patch)!=5 or [op["op"] for op in patch]!=["test","test","replace","replace","add"]:
        fail()
    for op in patch:
        keys=op["path"][1:].split("/")
        value=d
        for key in keys[:-1]:
            value=value[int(key)] if isinstance(value,list) else value[key]
        if op["op"]=="test":
            if value[keys[-1]]!=op["value"]:
                fail()
        else:
            value[keys[-1]]=op["value"]
    if a[8:]==["--dry-run=server","-o","json"]:
        (root/"preview").write_text(json.dumps(d))
        emit(d)
    if a[8:]==["-o","name"]:
        with (root/"patches").open("a") as out:
            out.write(json.dumps(patch)+"\n")
        d["metadata"]["resourceVersion"]=str(int(d["metadata"]["resourceVersion"])+1)
        path.write_text(json.dumps(d))
        if mode=="lost":
            print("private-diagnostic",file=sys.stderr)
            sys.exit(1)
        emit("deployment.apps/"+component)
if a==["rollout","status","deployment/"+component,"-n",ns,"--timeout=300s"]:
    (root/"rolled").touch()
    emit("ready")
fail()
'''
DOCKER = r'''#!/usr/bin/python3 -IS
from pathlib import Path
import sys
a=sys.argv[1:]
if a==["info","--format","{{json .SecurityOptions}}"]:
    print('["name=rootless"]')
    sys.exit(0)
if a[:11]==["run","--pull=never","--rm","--read-only","--user","0:0","--network","none","--cap-drop","ALL","--security-opt"]:
    if a[-1]=="/identity.sh":
        old="/fixture/delivery/old/services/staff/control-center:/input:ro" in a
        print(("4" if old else "3")*64)
        sys.exit(0)
    if a[-4:-1]==["node","--input-type=module","-e"]:
        sys.exit(0)
Path("/fixture/unexpected").touch()
sys.exit(1)
'''


@unittest.skipUnless(os.environ.get("DISPLAY"), "Xvfb required")
class FrontendEquivalence(ChangePair, unittest.TestCase):
    def test_dependencies(self):
        self.sandbox(__file__, "dependencies", STUB, ("--tmpfs", ROOT),
                     release_files=("fixtures/frontend-dependency-synthetic.mjs",))

    def source(self, name, identity):
        checkout = ROOT / name
        app = checkout / "services/staff/control-center"
        cache = ROOT / "cache/frontend-v1" / (identity * 64) / "node_modules"
        for path in (cache, app / "public/config", app / "node_modules", checkout / "tools/dev"):
            path.mkdir(parents=True)
        for script in ("run-frontend.sh", "frontend-cache-identity.sh"):
            (checkout / "tools/dev" / script).write_text("fixture")
        (app / "Dockerfile").write_text("FROM " + self.image + " AS build\n")
        for file in ("package.json", "package-lock.json"):
            body = json.dumps(dict(name=name))
            (app / file).write_text(body)
            copy = cache.parent / file
            copy.write_text(body)
            copy.chmod(0o444)
        receipt = cache / ".kodex-cache-identity"
        receipt.write_text(identity*64)
        receipt.chmod(0o444)
        cache.chmod(0o555)
        for args in (["init","-q"], ["remote","add","origin","https://github.com/codex-k8s/kodex.git"],
                     ["add","."], ["-c","user.name=Fixture","-c","user.email=fixture@example.invalid","commit","-qm","Макет"]):
            self.cli(["git", "-C", checkout, *args])
        revision = self.cli(["git", "-C", checkout, "rev-parse", "HEAD"]).strip()
        return dict(path=str(checkout), revision=revision), cache

    def normalized(self, path, source, cache):
        value = panel.document(path)
        target = value["target"]
        self.assertEqual(target["source"], source)
        self.assertEqual(target["cache"]["path"], str(cache))
        # У каждого плана свой UUID. Проверяем производные хеши до сравнения.
        self.assertEqual(target.pop("beforeSpecSHA256"), panel.fingerprint(panel.document(CURRENT)["spec"]))
        self.assertEqual(target.pop("afterSpecSHA256"), panel.fingerprint(json.loads(PREVIEW.read_bytes())["spec"]))
        release = target.pop("releaseID")
        self.assertEqual(target["patch"][-1]["value"].pop("kodex.dev/application-release"), release)
        return value

    def exercise(self):
        os.umask(0o022)
        fixture = json.loads(self.cli(["node", "--input-type=module", "-e", SETUP]))
        self.image = fixture["cache"]["image"]
        previous, old = self.source("old", "4")
        source, cache = self.source("next", "3")
        write(CURRENT, fixture["deployment"])
        self.select("plan")
        self.fill("Исходники", source["path"])
        self.fill("SHA коммита", source["revision"])
        self.fill("Кэш зависимостей", cache)
        args = [*CLI, "plan", "--context", CONTEXT, "--source", source["path"], "--revision", source["revision"],
                "--cache", cache, "--output", CONSOLE]
        self.mode("deny")
        self.cli(args, ok=False)
        self.assertTrue((BASE / "denied").exists())
        self.mode("deny")
        self.review()
        self.assertIn("Результат не подтверждён", self.invoke("apply", True))
        self.assertTrue((BASE / "denied").exists())
        self.mode("ready")
        cache.chmod(0o755)
        self.assertIn("FRONTEND_CACHE_NOT_READONLY", self.cli(args, ok=False))
        self.review()
        self.assertIn("Результат не подтверждён", self.invoke("apply", True))
        self.assertFalse(PREVIEW.exists() or CHANGES.exists() or CONSOLE.exists())
        cache.chmod(0o555)
        result = json.loads(self.cli(args))
        self.assertEqual(result["planSHA256"], panel.fingerprint(panel.document(CONSOLE)))
        expected = self.normalized(CONSOLE, source, cache)
        plan = self.review()
        self.assertIn("План подготовлен", self.invoke("apply", True))
        self.assertEqual(self.normalized(plan, source, cache), expected)
        self.assertFalse(CHANGES.exists())
        # Неопределённый ответ после записи. Сверяем источники и кэш по
        # исходному намерению и рассчитываем свежий план возврата.
        self.mode("lost")
        def command(phase, evidence):
            return [*CLI, phase, "--context", CONTEXT, "--plan", CONSOLE, "--evidence", evidence]
        apply = command("apply", BASE / "journal") + ["--confirm", "APPLY-STAGING-FRONTEND-DEPENDENCIES"]
        lost = subprocess.run(apply, capture_output=True, stdin=subprocess.DEVNULL, timeout=16)
        self.safe((lost.stdout + lost.stderr).decode())
        self.assertEqual(lost.returncode, 2)
        self.assertEqual(json.loads(lost.stdout), dict(status="UNKNOWN"))
        self.mode("drift")
        observe = command("observe", BASE / "observed")
        self.assertIn("FRONTEND_PLAN_BOUNDARY_CHANGED", self.cli(observe, ok=False))
        self.mode("ready")
        result = json.loads(self.cli(observe))
        self.assertEqual((result["status"], result["revision"], result["cacheIdentity"]),
                         ("PASS", source["revision"], "3"*64))
        self.assertEqual(len(CHANGES.read_text().splitlines()), 1)
        rollback = BASE / "rollback"
        self.cli([*CLI, "rollback-plan", "--context", CONTEXT, "--plan", CONSOLE, "--output", rollback])
        expected = self.normalized(rollback, previous, old)
        write(CURRENT, fixture["deployment"])
        CHANGES.unlink()
        (BASE / "rolled").unlink()
        self.select("apply", plan=plan)
        self.review(plan)
        self.invoke("apply", False)
        self.assertFalse(CHANGES.exists())
        self.mode("lost")
        self.assertIn("Исход обновления неизвестен", self.invoke("apply", True))
        self.assertEqual(json.loads(CHANGES.read_text()), panel.document(plan)["target"]["patch"])
        self.select("observe", plan=plan)
        self.mode("drift")
        self.review(plan)
        self.assertIn("Результат не подтверждён", self.invoke("apply", True))
        self.assertFalse((BASE / "rolled").exists())
        self.mode("ready")
        self.review(plan)
        self.assertIn("Развёртывание интерфейса и версия кэша подтверждены", self.invoke("apply", True))
        self.assertTrue((BASE / "rolled").exists())
        self.select("rollback-plan", plan=plan)
        rollback = self.review(plan)
        self.assertIn("План подготовлен", self.invoke("apply", True))
        self.assertEqual(self.normalized(rollback, previous, old), expected)
        self.assertEqual(len(CHANGES.read_text().splitlines()), 1)


if __name__ == "__main__":
    case = FrontendEquivalence()
    case.prepare()
    docker = BASE / "docker"
    docker.write_text(DOCKER)
    docker.chmod(0o700)
    case.open_change("frontend")
    print("PASS")
