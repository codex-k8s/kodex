"""Планы доверия и удержания заданий допуска в закрытом контуре без кластера."""

from datetime import datetime, timedelta, timezone
import base64
import json
import os
from pathlib import Path
import sys
import unittest
from unittest.mock import patch

import portable_runner_delivery as runner
import portable_trust_delivery as trust
import test_portable_issuer_fixture as material
from portable_operation import digest
from test_portable_gui import descendants
from test_portable_trust_fixture import BASE, CLIENT, CONFIG, CONTEXT, DesktopPair
from test_portable_trust_equivalence import (DATA, SOURCE, ISSUER, issuer, metadata, migrator, namespace,
                                             stage_public_source, status, uid, write)

GATEWAY = "control-api-gateway"
HOLD = "image-admission-controller"
CONSOLE = BASE / "console"
EFFECT = BASE / "patch"
WATCH = "authority-freshness-fixture"
SIDECAR = "internal-rpc-authority-issuer"

STUB = CLIENT + material.CLIENT + r'''
if a == ["config","current-context"]:
    emit("k3d-kodex")
if a == ["get","namespace","kube-system","-o","json"]:
    emit(fixture["cluster"])
if a == ["get","namespace",ns,"-n",ns,"-o","json"]:
    emit(fixture["namespace"])
if a == ["-n",ns,"get","configmap","kodex-installation-profile","-o","json"]:
    permission()
    emit(fixture["installer"])
if (len(a)==8 and a[:4]==["-n",ns,"get","secret"] and a[5:7]==["--ignore-not-found=true","-o"]
        and a[7].startswith("go-template={{.metadata.uid}}")):
    if a[4] in ("artifact-retention-platform-worker-grant-signer","internal-rpc-authority-artifact-retention-issuer-postgresql"):
        emit("")
    if a[4]=="control-plane-application-grants":
        if mode=="drift":
            (root/"drift").touch()
        flag="true" if mode=="drift" else "false"
        emit(fixture["trust"]+"\n7\nkodex\n"+flag+"\n\nno\nexisting.public.jwk\n")
controller="image-admission-controller"
patch=root/"patch"
d=fixture["deployment"]
if "watch" in fixture:
    job = fixture["watch"]["metadata"]["name"]
    if a == ["get","job",job,"-n",ns,"-o","json"]:
        emit(fixture["watch"])
    if a == ["logs","job/"+job,"-n",ns,"-c","migrate"]:
        from datetime import datetime, timezone
        emit(dict(version=1,observedAt=datetime.now(timezone.utc).isoformat()))
    if a[:-1] == ["patch","deployment",d["metadata"]["name"],"-n",ns,"--type=json","--patch-file"]:
        permission()
        path=Path(a[-1])
        if (path.stat().st_mode & 0o777 != 0o600 or path.stat().st_nlink != 1
                or path.parent.stat().st_mode & 0o777 != 0o700):
            fail()
        if patch.exists() or json.loads(path.read_bytes()) != [
            dict(op="test",path="/metadata/uid",value=d["metadata"]["uid"]),
            dict(op="test",path="/metadata/resourceVersion",value=d["metadata"]["resourceVersion"]),
            dict(op="test",path="/spec",value=d["spec"]),
            dict(op="replace",path="/spec",value=fixture["after"]),
        ]:
            fail()
        (root/"temporary").write_text(str(path.parent))
        patch.write_bytes(path.read_bytes())
        if mode == "lost":
            print("private-diagnostic", file=sys.stderr)
            sys.exit(7)
        emit("patched")
    if patch.exists():
        d["spec"]=json.loads(patch.read_bytes())[3]["value"]
        d["metadata"].update(generation=2,resourceVersion="8")
        if mode!="warming":
            d["status"]["observedGeneration"]=2
        pod=fixture["pod"]
        if mode=="foreign-image":
            image="registry.invalid/authority@sha256:"+"f"*64
            pod["spec"]["initContainers"][0]["image"]=image
            pod["status"]["initContainerStatuses"][0]["imageID"]=image
        if a==["get","deployments,replicasets,pods","-n",ns,"-o","json"]:
            if mode=="replaced-spec":
                d["spec"]["paused"]=True
            emit(dict(items=[d,fixture["replicaset"],pod]))
        if a==["exec",pod["metadata"]["name"],"-n",ns,"-c","internal-rpc-authority-issuer","--",
               "/usr/local/bin/internal-rpc-authority-executable-proof","--role","issuer"]:
            (root/"executable").touch()
            emit(dict(version=1,role="issuer",pid=1,startTicks="1500",
                      binarySHA256=("a" if mode=="wrong-binary" else "d")*64))
        if a==["get","pod",pod["metadata"]["name"],"-n",ns,"-o","json"]:
            emit(pod)
if a==["get","deployment",d["metadata"]["name"],"-n",ns,"-o","json"]:
    permission()
    if mode=="drift":
        (root/"drift").touch()
        d["status"]["availableReplicas"]=0
    if patch.exists() and mode=="lost":
        (root/"disconnected").touch()
        sys.exit(8)
    if patch.exists() and "watch" not in fixture:
        d["spec"]["template"]["spec"]["containers"][0]["env"]=json.loads(patch.read_bytes())[3]["value"]
    emit(d)
if a==["get","jobs","-n",ns,"-l","kodex.dev/image-admission-orchestrated=true","-o","json"]:
    emit(dict(items=[]))
if a[:-1]==["patch","deployment",controller,"-n",ns,"--type=json","--patch-file"]:
    path=Path(a[-1])
    if path.stat().st_mode & 0o777 != 0o600 or patch.exists():
        fail()
    patch.write_bytes(path.read_bytes())
    emit("patched")
if a==["rollout","status","deployment/"+controller,"-n",ns,"--timeout=180s"] and patch.exists():
    (root/"rolled").touch()
    emit("ready")
fail()
'''

# Пара и пароль живут только внутри временной изоляции. Ни значения, ни
# содержимое файлов не попадают в аргументы, сравнение планов или журнал.
MATERIAL = r'''
import {generateKeyPairSync, randomBytes} from "node:crypto";
import {writeFileSync} from "node:fs";
const store = (name, value) => writeFileSync("/fixture/material/"+name, value, {mode:0o600, flag:"wx"});
const role = "ira_artifact_retention_issuer_g1";
const password = randomBytes(32).toString("hex");
store("postgresql-password",password);
store("postgresql-username",role);
store("postgresql-dsn","postgresql://"+role+":"+password+
    "@internal-rpc-authority-postgresql-rw.kodex-system.svc.cluster.local:5432/internal_rpc_authority"+
    "?sslmode=verify-full&sslrootcert=/var/run/config/kodex/internal-rpc-authority/postgresql/ca.pem");
const {publicKey, privateKey}=generateKeyPairSync("ec",{namedCurve:"prime256v1"});
for (const [file,key,op] of [["private",privateKey,"sign"],["public",publicKey,"verify"]]) {
    store(file+".jwk", JSON.stringify({...key.export({format:"jwk"}), alg:"ES256", use:"sig",
        kid:"artifact-retention-platform-worker-g1", key_ops:[op]}));
}
'''


def deployment(tool):
    name = HOLD if tool == "proof" else GATEWAY
    pod = dict(containers=[dict(name=name, env=[])])
    if tool == "sidecar":
        pod["initContainers"] = [dict(name="internal-rpc-authority-issuer",
            command=["/usr/local/bin/internal-rpc-authority-issuer"], image="registry.invalid/authority@sha256:" + "a"*64)]
    return dict(apiVersion="apps/v1", kind="Deployment",
                metadata=dict(metadata(name, 5), generation=1, resourceVersion="7",
                              labels={"app.kubernetes.io/part-of":"kodex", "kodex.dev/environment":"staging"}),
                status=dict(replicas=1, observedGeneration=1, updatedReplicas=1, availableReplicas=1, readyReplicas=1),
                spec=dict(replicas=1, strategy=dict(type="Recreate"), template=dict(spec=pod)))


@unittest.skipUnless(os.environ.get("DISPLAY"), "Xvfb required")
class DeliveryEquivalence(DesktopPair, unittest.TestCase):
    def test_sidecar(self):
        self.sandbox(__file__, "sidecar", STUB, ["--tmpfs", "/srv", "--ro-bind",
                     trust.wizard.ROOT / DATA / "migration-job.yaml", BASE / "migration-job.yaml"], timeout=100)

    def test_issuer(self):
        material.sandbox(self, __file__, trust.wizard.ROOT, STUB)

    def test_hold(self):
        self.sandbox(__file__, "proof", STUB)

    def choose(self, key, path):
        from tkinter import ttk
        table = next(w for w in descendants(self.frame) if isinstance(w, ttk.Treeview))
        table.selection_set(key)
        table.see(key)
        self.window.update()
        with patch("tkinter.filedialog.askopenfilename", return_value=str(path)):
            self.button("choose").invoke()
        self.assertEqual(table.set(key, "file"), path.name)

    def inputs(self, tool):
        if tool == "proof":
            until = (datetime.now(timezone.utc) + timedelta(minutes=20)).strftime("%Y-%m-%dT%H:%M:%SZ")
            self.fill("Фаза", "enable")
            self.window.update()
            self.fill(runner.TEXT["until"], until)
            return ["--action", "enable", "--until", until]
        if tool == "sidecar":
            revision = self.freshness()
            binaries = dict(issuer="d"*64, verifier="e"*64)
            capability = write(BASE / "capability", dict(version=1, protocol=2, revision=revision,
                               imageVersion=revision, binaries=binaries, imageBinaries=binaries))
            target = dict(name=GATEWAY, profile="image", roles=["issuer"], image=ISSUER)
            manifest = write(BASE / "manifest", dict(version=1, capability=str(capability), targets=[target]))
            self.choose("manifest", manifest)
            return ["--manifest", manifest]
        # Родительские каталоги точек монтирования создаёт bwrap в tmpfs.
        for path in (Path("infra"), Path("infra/public-ingress")):
            path.chmod(0o755)
        material.ROLE_SQL.parent.mkdir(parents=True)
        for path in material.ROLE_SQL.parents:
            path.chmod(0o755)
        material.ROLE_SQL.write_bytes((BASE / "role.sql").read_bytes())
        material.ROLE_SQL.chmod(0o644)
        self.cli(["git", "add", "services"])
        self.cli(["git", "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid",
                  "commit", "-qm", "Проверка роли"])
        self.cli(["git", "remote", "add", "origin", "https://github.com/codex-k8s/kodex.git"])
        directory = BASE / "material"
        directory.mkdir(mode=0o700)
        self.cli(["node", "--input-type=module", "-e", MATERIAL])
        self.private = []
        for name in ("postgresql-password","postgresql-dsn","private.jwk"):
            raw = (directory / name).read_bytes()
            self.private.extend((raw, base64.b64encode(raw)))
        self.fill("Подготовленные ключи (0700)", directory)
        return ["--material", directory, "--cluster-uid", uid(1), "--namespace-uid", uid(2), "--kubeconfig", CONFIG]

    def exercise(self):
        tool = sys.argv[1]
        module = runner if tool == "proof" else trust
        write(BASE / "responses", dict(namespace(), deployment=deployment(tool), trust=uid(6),
              installer=dict(metadata=metadata("kodex-installation-profile", 4), data={})))
        self.actions = dict(module.ACTIONS, choose="Выбрать файл…")
        self.fill("Операция", module.TOOLS[tool][0])
        self.window.update()
        self.fill("Шаг", module.STEPS["plan"])
        self.window.update()
        self.fill("Личный каталог (0700)", self.folder)
        script = ["node", "tools/release/" + module.TOOLS[tool][1] + ".mjs"]
        command = [*script, "plan", "--context", CONTEXT, "--output", CONSOLE, *self.inputs(tool)]
        for mode in ("deny", "drift"):
            self.mode(mode)
            self.cli(command, ok=False)
            marker = BASE / ("denied" if mode == "deny" else "drift")
            self.assertTrue(marker.exists())
            marker.unlink()
            self.assertFalse(CONSOLE.exists())
            self.mode(mode)
            self.assertIn(uid(1), self.invoke("review"))
            self.assertIn("Результат не подтверждён", self.invoke("apply", True))
            self.assertTrue(marker.exists())
            marker.unlink()
            self.assertFalse(list(self.folder.glob("*.json")))
        self.mode("ready")
        result = self.cli(command)
        self.assertIn(uid(1) if tool == "proof" else uid(2), self.invoke("review"))
        self.invoke("apply", False)
        self.assertFalse(list(self.folder.glob("*.json")))
        message = self.invoke("apply", True)
        self.assertIn("SHA-256", message)
        path, = [p for p in self.folder.glob("*.json") if not p.name.endswith(".binding.json")]
        for doc in (path, CONSOLE):
            self.assertEqual(doc.stat().st_mode & 0o777, 0o600)
        expected = json.loads(CONSOLE.read_bytes())
        actual = json.loads(path.read_bytes())
        self.assertIn(module.fingerprint(expected), result)
        self.assertIn(module.fingerprint(actual), message)
        if tool != "material":
            self.assertNotEqual(expected.pop("intent"), actual.pop("intent"))
        self.assertTrue(expected == actual, "Plans differ")
        self.assertFalse(EFFECT.exists())
        if tool == "material":
            self.assertEqual(actual["publicTrustAppend"]["uid"], uid(6))
            for p in (BASE / "material").iterdir():
                self.assertTrue(p.read_bytes() not in path.read_bytes() + message.encode() + result.encode())
            self.verify_issuer(script, path, trust.fingerprint(actual))
            return
        phase = "apply" if tool == "proof" else "observe"
        self.fill("Шаг", module.STEPS[phase])
        self.window.update()
        self.choose("plan", path)
        command = [*script, phase, "--context", CONTEXT, "--plan", CONSOLE]
        if tool == "sidecar":
            before, = json.loads(self.cli(command))["targets"]
            self.assertEqual((before["name"], before["spec"], before["ready"]), (GATEWAY, "BEFORE", True))
            self.assertIn(uid(2), self.invoke("review"))
            self.assertIn("Подтверждена исходная конфигурация", self.invoke("apply", True))
            self.apply_sidecar(script, command, path)
        else:
            self.apply_hold(command, path, actual["target"])

    def safe(self, message):
        super().safe(message)
        self.assertFalse(any(value in message.encode() for value in getattr(self, "private", ())))

    def verify_issuer(self, script, path, sha):
        def direct(step, status, message):
            command = [*script, step, "--context", CONTEXT, "--kubeconfig", CONFIG, "--plan", CONSOLE]
            if step != "preflight":
                command.extend(("--evidence", CONSOLE.with_suffix(".jsonl")))
            if step in ("apply", "activate-login"):
                command.extend(("--material", BASE / "material", "--approved-plan-sha", sha))
            result = self.cli(command, ok=bool(status))
            if status:
                data = json.loads(result)
                self.assertEqual((data["status"],data["planSHA256"]), (status,sha))
            else:
                self.assertIn("ARTIFACT_RETENTION_ISSUER_", result)

        def desktop(step, status, message):
            self.fill("Шаг", trust.STEPS[step])
            self.window.update()
            self.choose("plan", path)
            self.assertIn(sha, self.invoke("review"))
            self.assertIn(message if status else "Результат не подтверждён", self.invoke("apply", True))

        results = []
        for side, run, plan in (("direct", direct, CONSOLE), ("desktop", desktop, path)):
            db = material.Database()
            try:
                db.start(side, sha)
                run("preflight", None, "")
                db.migrate()
                run("preflight", "ISSUER_ROLE_READY", "Роль издателя проверена")
                self.mode("lost")
                run("apply", None, "")
                self.assertEqual(json.loads(material.STATE.read_bytes())["actions"], [material.SIGNER])
                self.mode("ready")
                run("status", "MATERIAL_PENDING", "Часть объектов ожидает доставки")
                run("apply", "MATERIAL_STAGED", "Материал доставлен")
                run("status", "MATERIAL_STAGED", "Материал доставлен")
                db.login(False)
                self.mode("replaced")
                run("status", None, "")
                self.mode("ready")
                run("activate-login", "LOGIN_INITIALIZED", "Вход издателя подтверждён")
                run("status", "LOGIN_INITIALIZED", "Вход издателя подтверждён")
                run("activate-login", "LOGIN_INITIALIZED", "Вход издателя подтверждён")
                run("status", "LOGIN_INITIALIZED", "Вход издателя подтверждён")
                journal = plan.with_suffix(".jsonl")
                entries = [json.loads(row) for row in journal.read_text().splitlines()]
                events = [(row["type"], row["resource"]) for row in entries if "resource" in row]
                self.assertEqual([kind for kind, _ in events], ["INTENT", "UNKNOWN", "ACK"] + 3*["INTENT", "ACK"])
                results.append((db.result(), events))
                db.revoke()
                run("status", None, "")
                self.assertEqual(json.loads(material.STATE.read_bytes())["actions"], results[-1][0])
                for doc in (journal, *self.folder.glob("*")):
                    if doc.is_file():
                        self.assertFalse(any(value in doc.read_bytes() for value in self.private))
                self.assertFalse((BASE / "unexpected").exists())
            finally:
                self.assertTrue(db.doCleanups())
        self.assertEqual(results[0], results[1])

    def freshness(self):
        stage_public_source([(BASE / "migration-job.yaml", DATA / "migration-job.yaml")])
        for args in (["init", "-q"], ["config", "remote.origin.url", "https://github.com/codex-k8s/kodex.git"],
                     ["add", "deploy"], ["-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid",
                                          "commit", "-qm", "Макет миграции"]):
            self.cli(["git", "-C", SOURCE, *args])
        job = migrator()
        job["metadata"]["name"] = WATCH
        job["spec"]["template"]["spec"]["containers"][0]["args"][2] = "freshness-watch"
        fixture = json.loads((BASE / "responses").read_bytes())
        desired = deployment("sidecar")["spec"]
        desired["template"]["spec"]["initContainers"] = [issuer()]
        rs = dict(kind="ReplicaSet", metadata=dict(metadata("gateway-rs", 13),
            ownerReferences=[dict(uid=uid(5), controller=True)]))
        pod = dict(kind="Pod", metadata=dict(metadata("gateway-pod", 14),
            ownerReferences=[dict(uid=uid(13), controller=True)]), spec=desired["template"]["spec"],
            status=dict(phase="Running", conditions=[dict(type="Ready", status="True")],
                        initContainerStatuses=[status(SIDECAR, ISSUER)]))
        write(BASE / "responses", dict(fixture, watch=job, after=desired, replicaset=rs, pod=pod))
        return self.cli(["git", "-C", SOURCE, "rev-parse", "HEAD"]).strip()

    def sidecar_step(self, step):
        self.fill("Шаг", trust.STEPS[step])
        self.window.update()
        self.choose("plan", self.plan)
        if step == "apply":
            self.fill("Имя задания проверки свежести", WATCH)

    def sidecar_journal(self, path, plan):
        self.assertFalse(Path((BASE / "temporary").read_text()).exists())
        self.safe(path.read_text())
        rows = [json.loads(row) for row in path.read_text().splitlines()]
        self.assertEqual([row["status"] for row in rows], ["INTENT", "UNKNOWN"])
        for row in rows:
            self.assertTrue(row.pop("at"))
            self.assertEqual(row.pop("intent"), json.loads(plan.read_bytes())["intent"])
            self.assertEqual((row["target"], row["operation"]), (GATEWAY, "apply"))
        return rows

    def apply_sidecar(self, script, command, path):
        self.plan = path
        evidence = BASE / "cli.jsonl"
        self.mode("lost")
        self.cli([*script, "apply", "--context", CONTEXT, "--plan", CONSOLE, "--status-job", WATCH,
                  "--evidence", evidence, "--confirm", "APPLY-STAGING-AUTHORITY-SIDECARS"], ok=False)
        (BASE / "disconnected").unlink()
        self.patch = json.loads(EFFECT.read_bytes())
        self.journal = self.sidecar_journal(evidence, CONSOLE)
        self.mode("warming")
        self.assertFalse(json.loads(self.cli(command))["targets"][0]["ready"])
        for mode, code in (("wrong-binary", "AUTHORITY_BINARY_READBACK_MISMATCH"),
                           ("replaced-spec", "AUTHORITY_CHANGED_DURING_READBACK"),
                           ("foreign-image", "AUTHORITY_IMAGE_MISMATCH")):
            self.mode(mode)
            self.assertIn(code, self.cli(command, ok=False), mode)
        self.mode("ready")
        (BASE / "executable").unlink()
        observed = json.loads(self.cli(command))
        self.assertEqual(observed["targets"], [dict(name=GATEWAY, spec="AFTER", ready=True)])
        self.assertEqual(observed["intent"], json.loads(CONSOLE.read_bytes())["intent"])
        self.observed = dict(observed, intent=json.loads(path.read_bytes())["intent"])
        (BASE / "executable").unlink()
        EFFECT.unlink()
        self.mode("lost")
        self.sidecar_step("apply")
        self.assertIn(GATEWAY, self.invoke("review"))
        self.invoke("apply", False)
        self.assertFalse(EFFECT.exists())
        self.assertIn("Результат не подтверждён", self.invoke("apply", True))
        (BASE / "disconnected").unlink()
        self.assertEqual(json.loads(EFFECT.read_bytes()), self.patch)
        self.assertEqual(self.sidecar_journal(path.with_suffix(".apply.jsonl"), path), self.journal)

    def resume_sidecar(self):
        self.actions = dict(trust.ACTIONS, choose="Выбрать файл…")
        self.fill("Операция", trust.TOOLS["sidecar"][0])
        self.window.update()
        self.fill("Личный каталог (0700)", self.folder)
        self.sidecar_step("apply")
        self.assertIn("Результат не подтверждён", self.invoke("receipt"))
        self.invoke("review")
        self.assertIn("Результат не подтверждён", self.invoke("apply", True))
        self.sidecar_step("observe")
        for mode in ("warming", "wrong-binary", "replaced-spec", "foreign-image"):
            self.mode(mode)
            self.invoke("review")
            message = self.invoke("apply", True)
            self.assertIn("Переход не завершён" if mode == "warming" else "Результат не подтверждён", message)
            self.assertFalse(list(self.folder.glob("*.resolution.json")))
        (BASE / "executable").unlink()
        self.mode("ready")
        self.invoke("review")
        self.assertIn("Потребители и их исполняемые файлы проверены", self.invoke("apply", True))
        self.assertTrue((BASE / "executable").exists())
        resolution, = self.folder.glob("*.resolution.json")
        proof = trust.wizard.read_json(resolution)
        self.assertEqual((proof["action"], proof["state"], proof["proof"]), ("apply", "VERIFIED", digest(self.observed)))
        self.sidecar_step("apply")
        self.assertIn("Исполнитель подтвердил завершение", self.invoke("receipt"))
        self.invoke("review")
        self.assertIn("Повторный запуск не выполнялся", self.invoke("apply", True))
        self.assertEqual(json.loads(EFFECT.read_bytes()), self.patch)
        self.assertEqual(self.sidecar_journal(self.plan.with_suffix(".apply.jsonl"), self.plan), self.journal)

    def apply_hold(self, command, path, target):
        operations = target["patch"]
        self.assertEqual(operations[-1], dict(op="add", path="/spec/template/spec/containers/0/env", value=[
            dict(name="IMAGE_ADMISSION_CONTROLLER_HOLD_PROOF_JOBS", value="true"),
            dict(name="IMAGE_ADMISSION_CONTROLLER_PROOF_HOLD_UNTIL", value=target["until"])]))
        journal = BASE / "journal"
        rolled = BASE / "rolled"
        output = self.cli([*command, "--confirm", "APPLY_STAGING_IMAGE_PROOF_HOLD", "--evidence", journal])
        self.assertEqual(json.loads(output), dict(status="PASS", action="enable", target=HOLD))
        self.assertTrue(rolled.exists())
        self.assertEqual(json.loads(EFFECT.read_bytes()), operations)
        self.assertEqual([op["value"] for op in operations[:3]], [uid(5), "7", HOLD])
        EFFECT.unlink()
        rolled.unlink()
        self.assertIn(uid(1), self.invoke("review"))
        self.invoke("apply", False)
        self.assertFalse(EFFECT.exists())
        self.assertIn("Штатный исполнитель подтвердил шаг", self.invoke("apply", True))
        self.assertTrue(rolled.exists())
        self.assertEqual(json.loads(EFFECT.read_bytes()), operations)
        for source, plan in ((journal, CONSOLE), (path.with_suffix(".jsonl"), path)):
            entries = [json.loads(row) for row in source.read_text().splitlines()]
            self.assertEqual([row["status"] for row in entries], ["INTENT", "PASS"])
            self.assertEqual(entries[0]["planSHA256"], runner.fingerprint(json.loads(plan.read_bytes())))


if __name__ == "__main__":
    case = DeliveryEquivalence()
    case.prepare()
    if sys.argv[1] == "proof":
        case.open("Исполнители и допуск образов…", "Выпуск", runner, case.exercise)
    else:
        case.open("Доставка доверия и издатель очистки…", "Политика RPC", trust, case.exercise)
        if sys.argv[1] == "sidecar":
            case.open("Доставка доверия и издатель очистки…", "Политика RPC", trust, case.resume_sidecar)
    print("PASS")
